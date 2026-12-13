package console

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"time"
)

// SessionTTL is how long a console sign-in lasts.
const SessionTTL = 8 * time.Hour

const (
	secureCookieName = "__Host-miucr_console"
	plainCookieName  = "miucr_console"
)

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("console: crypto/rand failed: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// sign returns token.mac, so a cookie the service did not issue is refused
// before any database read.
func (c *Console) sign(token string) string {
	m := hmac.New(sha256.New, c.key)
	m.Write([]byte(token))
	return token + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (c *Console) verify(value string) (string, bool) {
	token, mac, ok := strings.Cut(value, ".")
	if !ok || token == "" {
		return "", false
	}
	want := c.sign(token)
	return token, hmac.Equal([]byte(want), []byte(token+"."+mac))
}

func (c *Console) cookieName() string {
	if c.secure {
		return secureCookieName
	}
	return plainCookieName
}

func (c *Console) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: c.cookieName(), Value: c.sign(token), Path: "/", Expires: expires, MaxAge: int(SessionTTL.Seconds()),
		HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode,
	})
}

func (c *Console) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: c.cookieName(), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode,
	})
}
