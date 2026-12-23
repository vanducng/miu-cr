package console

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
)

const (
	csrfHeader      = "X-CSRF-Token"
	maxAPIBodyBytes = 4 << 10
)

type apiRoute struct {
	method, path string
	h            http.HandlerFunc
	// codes is every status the route answers with; openapi.yaml lists the same.
	codes []int
}

// apiRoutes is the JSON API the console app reads; openapi.yaml describes
// exactly these routes.
func (c *Console) apiRoutes() []apiRoute {
	member, admin := config.ConsoleRoleMember, config.ConsoleRoleAdmin
	return []apiRoute{
		{http.MethodGet, "/console/api/sign-in-options", c.apiSignInOptions, []int{200}},
		{http.MethodPost, "/console/api/sign-in/password", c.apiPasswordSignIn, []int{204, 400, 401, 403, 404, 429, 500}},
		{http.MethodGet, "/console/api/session", c.apiSignedIn(member, c.apiSession), []int{200, 401}},
		{http.MethodPost, "/console/api/sign-out", c.apiSignedIn(member, c.apiSignOut), []int{204, 401, 403, 500}},
		{http.MethodGet, "/console/api/overview", c.apiSignedIn(member, c.apiOverview), []int{200, 401}},
		{http.MethodGet, "/console/api/audit", c.apiSignedIn(member, c.apiAudit), []int{200, 401, 500}},
		{http.MethodGet, "/console/api/providers", c.apiSignedIn(member, c.apiProviders), []int{200, 401, 500}},
		{http.MethodPost, "/console/api/providers", c.apiSignedIn(admin, c.providerWrite(c.apiProviderAdd)), []int{200, 400, 401, 403, 409, 500, 503}},
		{http.MethodPost, "/console/api/providers/{id}", c.apiSignedIn(admin, c.providerWrite(c.apiProviderUpdate)), []int{204, 400, 401, 403, 404, 409, 500, 503}},
		{http.MethodPost, "/console/api/providers/{id}/remove", c.apiSignedIn(admin, c.providerWrite(c.apiProviderRemove)), []int{204, 401, 403, 404, 500, 503}},
		{http.MethodPost, "/console/api/providers/{id}/test", c.apiSignedIn(admin, c.providerWrite(c.apiProviderTest)), []int{200, 401, 403, 404, 500, 503}},
	}
}

func (c *Console) routeAPI(mux *http.ServeMux) {
	for _, rt := range c.apiRoutes() {
		mux.HandleFunc(rt.method+" "+rt.path, rt.h)
	}
}

type apiError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiError{Error: code, Message: message})
}

// apiSignedIn runs h for a session of at least role. It never redirects: a
// missing session is 401, a lower role 403, and a POST must carry the
// session's form token in X-CSRF-Token.
func (c *Console) apiSignedIn(role string, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := c.viewer(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "signed_out", "Sign in first.")
			return
		}
		if !v.can(role) {
			writeError(w, http.StatusForbidden, "forbidden", "Your role does not include this.")
			return
		}
		if r.Method == http.MethodPost && subtle.ConstantTimeCompare([]byte(r.Header.Get(csrfHeader)), []byte(v.session.CSRF)) != 1 {
			writeError(w, http.StatusForbidden, "csrf", "The form token is missing or stale; reload the page.")
			return
		}
		h(w, r, v)
	}
}

type signInOptions struct {
	Environment string `json:"environment"`
	Password    bool   `json:"password"`
	GitHub      bool   `json:"github"`
}

func (c *Console) apiSignInOptions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, signInOptions{Environment: c.cfg.Environment, Password: c.pwOn, GitHub: c.gh != nil})
}

type passwordForm struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (c *Console) apiPasswordSignIn(w http.ResponseWriter, r *http.Request) {
	if !c.pwOn {
		writeError(w, http.StatusNotFound, "not_found", "The password sign-in is off on this server.")
		return
	}
	var form passwordForm
	if err := decodeJSON(r, &form); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Send a JSON body with username and password.")
		return
	}
	switch c.tryPassword(r.Context(), w, c.source(r), form.Username, form.Password) {
	case passwordLimited:
		writeError(w, http.StatusTooManyRequests, "locked", "Too many failed attempts. Try again in a few minutes.")
	case passwordRefused:
		writeError(w, http.StatusUnauthorized, "refused", "That username and password did not match.")
	case passwordFailed:
		writeError(w, http.StatusInternalServerError, "failed", "Something went wrong; try again.")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeJSON reads one small JSON object; a body that is not
// application/json, too large, or has unknown fields is refused.
func decodeJSON(r *http.Request, v any) error {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return errors.New("not json")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxAPIBodyBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxAPIBodyBytes {
		return errors.New("body too large")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

type sessionView struct {
	Login     string    `json:"login"`
	Role      string    `json:"role"`
	Method    string    `json:"method"`
	CSRF      string    `json:"csrf"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (c *Console) apiSession(w http.ResponseWriter, r *http.Request, v viewer) {
	s := v.session
	writeJSON(w, http.StatusOK, sessionView{Login: s.Login, Role: s.Role, Method: s.Method, CSRF: s.CSRF, ExpiresAt: s.ExpiresAt.UTC()})
}

func (c *Console) apiSignOut(w http.ResponseWriter, r *http.Request, v viewer) {
	if err := c.endSession(r.Context(), w, v); err != nil {
		c.log.Error("console: sign-out failed", "error", config.RedactString(err.Error()))
		writeError(w, http.StatusInternalServerError, "failed", "Something went wrong; try again.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type overviewView struct {
	Environment  string    `json:"environment"`
	RunningSince time.Time `json:"running_since"`
}

func (c *Console) apiOverview(w http.ResponseWriter, r *http.Request, v viewer) {
	writeJSON(w, http.StatusOK, overviewView{Environment: c.cfg.Environment, RunningSince: c.started.UTC()})
}

type auditView struct {
	Action    string    `json:"action"`
	Login     string    `json:"login"`
	Method    string    `json:"method"`
	Result    string    `json:"result"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

func (c *Console) apiAudit(w http.ResponseWriter, r *http.Request, v viewer) {
	entries, err := c.store.ListConsoleAudit(r.Context(), auditPageSize)
	if err != nil {
		c.log.Error("console: audit read failed", "error", config.RedactString(err.Error()))
		writeError(w, http.StatusInternalServerError, "failed", "Something went wrong; try again.")
		return
	}
	out := struct {
		Entries []auditView `json:"entries"`
	}{Entries: make([]auditView, 0, len(entries))}
	for _, e := range entries {
		out.Entries = append(out.Entries, auditView{Action: e.Action, Login: e.Login, Method: e.Method, Result: e.Result, Detail: e.Detail, CreatedAt: e.CreatedAt.UTC()})
	}
	writeJSON(w, http.StatusOK, out)
}
