package wire

import (
	stdctx "context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine/agent"
	"github.com/vanducng/miu-cr/internal/serve"
)

func TestHostAgentMovesToTheNextAccountWhenOneIsSpent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// A machine-wide endpoint must never receive an account's key.
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1")
	reply := func(status int, body string, seen *[]string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*seen = append(*seen, r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	var spentSeen, goodSeen []string
	spent := reply(400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low"}}`, &spentSeen)
	good := reply(200, `{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"x := 1"}}]}`, &goodSeen)

	var reports []string
	fb := serve.ProviderFallback{
		Route: "config:main",
		Next:  []config.ProviderRoute{{Name: "account:1", Kind: config.KindOpenAI, BaseURL: good.URL, Model: "m", Auth: "api_key", APIKey: "second"}},
		OnProvider: func(route string, err error) {
			if err != nil {
				route += " refused"
			}
			reports = append(reports, route)
		},
	}
	llm, err := newHostAgent(stdctx.Background(), agent.Credentials{Kind: config.KindAnthropic, BaseURL: spent.URL, AuthToken: "first", Model: "m"}, 5*time.Second, "", fb)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got, _, err := llm.RelocateQuote(stdctx.Background(), agent.RelocateRequest{}); err != nil || got != "x := 1" {
			t.Fatalf("reply = %q %v", got, err)
		}
	}
	if !slices.Equal(spentSeen, []string{"Bearer first"}) || !slices.Equal(goodSeen, []string{"Bearer second", "Bearer second"}) {
		t.Fatalf("spent saw %v, good saw %v", spentSeen, goodSeen)
	}
	if !slices.Equal(reports, []string{"config:main refused", "account:1"}) {
		t.Fatalf("reports = %v", reports)
	}
}
