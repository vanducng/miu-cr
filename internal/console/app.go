package console

import (
	"bytes"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// noncePlaceholder is where index.html takes the per-response CSP nonce.
const noncePlaceholder = "__CSP_NONCE__"

const noAppText = "This build has no console app. Run pnpm build in web/console, then build with -tags embedui.\n"

func apiPath(p string) bool { return strings.HasPrefix(p, "/console/api/") }

// index serves the app's index.html for every page under /console; the app
// routes on the client and asks the API who is signed in.
func (c *Console) index(w http.ResponseWriter, r *http.Request) {
	if apiPath(r.URL.Path) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such console API.")
		return
	}
	if c.app == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(noAppText))
		return
	}
	b, err := fs.ReadFile(c.app, "index.html")
	if err != nil {
		c.log.Error("console: the app has no index.html", "error", err.Error())
		http.Error(w, "the console app is incomplete", http.StatusInternalServerError)
		return
	}
	nonce := randomToken()
	b = bytes.ReplaceAll(b, []byte(noncePlaceholder), []byte(nonce))
	w.Header().Set("Content-Security-Policy", csp(nonce))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

// asset serves one built file under /console/assets/. Their names carry a
// content hash, so they may be cached for good.
func (c *Console) asset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/console/")
	if c.app == nil {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(c.app, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctype := mime.TypeByExtension(path.Ext(name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(b)
}

// other answers a method no route takes: JSON under the API, else 405.
func (c *Console) other(w http.ResponseWriter, r *http.Request) {
	if apiPath(r.URL.Path) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such console API.")
		return
	}
	w.Header().Set("Allow", "GET")
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}
