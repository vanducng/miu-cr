package agent

import (
	stdctx "context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/config"
)

func TestUsedUpProviderIsNotRetriedAndNamesItsReset(t *testing.T) {
	reset := time.Now().Add(72 * time.Hour).In(zaiZone).Format(time.DateTime)
	for name, tc := range map[string]struct {
		status int
		body   string
		reset  bool
	}{
		"weekly limit":  {429, `{"type":"error","error":{"type":"rate_limit_error","message":"[1310][Weekly/Monthly Limit Exhausted. Your limit will reset at ` + reset + `]"}}`, true},
		"no credit":     {400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`, false},
		"spent project": {429, `{"error":{"type":"insufficient_quota","message":"You exceeded your current quota"}}`, false},
	} {
		for _, kind := range []config.Kind{config.KindAnthropic, config.KindOpenAI} {
			t.Run(name+"/"+string(kind), func(t *testing.T) {
				var calls atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()
				a, err := New(Credentials{Kind: kind, APIKey: "k", BaseURL: srv.URL, Model: "m"}, 5*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				_, _, err = a.RelocateQuote(stdctx.Background(), RelocateRequest{ProviderRetry: config.ProviderRetry{InitialBackoff: "1ms", MaxBackoff: "1ms"}})
				ce, ok := err.(*clierr.CLIError)
				if !ok || ce.Code != codeRateLimited || ce.Details["used_up"] != true {
					t.Fatalf("err = %#v", err)
				}
				sec, _ := ce.Details["resets_in_seconds"].(int)
				if tc.reset != (sec > 71*3600 && sec <= 72*3600) {
					t.Fatalf("reset = %d seconds", sec)
				}
				// The Anthropic SDK retries a 429 itself; our own loop must not add to it.
				if n := calls.Load(); n > 3 {
					t.Fatalf("a spent account was called %d times", n)
				}
			})
		}
	}
}

func TestHostThinkingOverridesTheMachineConfig(t *testing.T) {
	cfg := config.Defaults()
	cfg.Review.Thinking = "high"
	for in, want := range map[string]string{"low": "low", "": "high"} {
		creds, err := resolveWith(cfg, ResolveInput{Provider: "anthropic", APIKey: "k", Thinking: in})
		if err != nil || creds.Thinking != want {
			t.Errorf("thinking %q resolved to %q, want %q (%v)", in, creds.Thinking, want, err)
		}
	}
}
