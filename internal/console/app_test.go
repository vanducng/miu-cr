package console

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

var testApp = fstest.MapFS{
	"index.html":           {Data: []byte(`<!doctype html><script type="module" src="/console/assets/index-abc.js"></script>`)},
	"assets/index-abc.js":  {Data: []byte("console.log(1)")},
	"assets/index-abc.css": {Data: []byte("body{}")},
}

func TestEveryPageRouteServesTheApp(t *testing.T) {
	c, _, _ := testConsole(t, func(o *Options) { o.App = testApp })
	cl := newClient(t, c)
	for _, path := range []string{"/console", "/console/", "/console/sign-in", "/console/settings/audit-log"} {
		w := cl.get(path)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "index-abc.js") || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Errorf("%s = %d %q", path, w.Code, w.Header().Get("Content-Type"))
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: index cached: %q", path, w.Header().Get("Cache-Control"))
		}
	}
}

func TestAssetsAreServedWithTheirTypeAndCachedForGood(t *testing.T) {
	c, _, _ := testConsole(t, func(o *Options) { o.App = testApp })
	cl := newClient(t, c)
	for path, ctype := range map[string]string{"/console/assets/index-abc.js": "text/javascript", "/console/assets/index-abc.css": "text/css"} {
		w := cl.get(path)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), ctype) || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s = %d %q %q", path, w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
		}
	}
	for _, path := range []string{"/console/assets/missing.js", "/console/assets/../index.html", "/console/assets/%2e%2e/index.html"} {
		if w := cl.get(path); w.Code != http.StatusNotFound && w.Code != http.StatusMovedPermanently {
			t.Errorf("%s = %d", path, w.Code)
		}
	}
}

func TestABuildWithoutTheAppSaysSo(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	cl := newClient(t, c)
	if w := cl.get("/console"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "embedui") {
		t.Fatalf("no app = %d %s", w.Code, w.Body)
	}
	if w := cl.get("/console/assets/index-abc.js"); w.Code != http.StatusNotFound {
		t.Fatalf("an asset with no app = %d", w.Code)
	}
	if w := cl.get("/console/api/sign-in-options"); w.Code != 200 {
		t.Fatalf("the API without the app = %d", w.Code)
	}
}

func TestOnlyTheAPITakesOtherMethods(t *testing.T) {
	c, _, _ := testConsole(t, func(o *Options) { o.App = testApp })
	cl := newClient(t, c)
	if w := cl.api("POST", "/console/settings", "", nil); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" {
		t.Fatalf("POST to a page = %d, Allow %q", w.Code, w.Header().Get("Allow"))
	}
	for _, m := range []string{"GET", "POST", "DELETE"} {
		if w := cl.api(m, "/console/api/nothing", "", nil); w.Code != http.StatusNotFound || errorCode(t, w) != "not_found" {
			t.Errorf("%s an unknown API = %d %s", m, w.Code, w.Body)
		}
	}
}

func TestEachIndexCarriesAFreshStyleNonceTheCSPNames(t *testing.T) {
	app := fstest.MapFS{"index.html": {Data: []byte(`<meta name="csp-nonce" content="__CSP_NONCE__">`)}}
	c, _, _ := testConsole(t, func(o *Options) { o.App = app })
	cl := newClient(t, c)
	seen := map[string]bool{}
	for range 2 {
		w := cl.get("/console")
		body := w.Body.String()
		_, rest, _ := strings.Cut(body, `content="`)
		nonce, _, _ := strings.Cut(rest, `"`)
		if nonce == "" || nonce == "__CSP_NONCE__" || seen[nonce] {
			t.Fatalf("nonce %q in %s", nonce, body)
		}
		seen[nonce] = true
		got := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(got, "style-src 'self' 'nonce-"+nonce+"';") || !strings.Contains(got, "script-src 'self';") {
			t.Fatalf("CSP %q does not name nonce %q for styles only", got, nonce)
		}
		for _, d := range []string{"form-action 'none'", "frame-ancestors 'none'"} {
			if !strings.Contains(got, d) {
				t.Fatalf("CSP %q lacks %s", got, d)
			}
		}
	}
	if got := cl.get("/console/api/sign-in-options").Header().Get("Content-Security-Policy"); strings.Contains(got, "nonce") {
		t.Fatalf("an API response carries a nonce: %q", got)
	}
}
