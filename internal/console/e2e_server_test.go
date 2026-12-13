//go:build consolee2e

package console

import (
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
)

// TestServeForE2E serves the built console app over an in-memory store for
// Playwright, at CONSOLE_E2E_ADDR with the password CONSOLE_PASSWORD, until
// the test's -timeout. CI starts it in the background; it is never a unit test.
func TestServeForE2E(t *testing.T) {
	addr, password := os.Getenv("CONSOLE_E2E_ADDR"), os.Getenv("CONSOLE_PASSWORD")
	if addr == "" || password == "" {
		t.Skip("set CONSOLE_E2E_ADDR and CONSOLE_PASSWORD")
	}
	c, _, _ := testConsole(t, func(o *Options) {
		o.Config = config.HostConsole{Enabled: on(), Environment: "local", PublicURL: "http://" + addr, Password: on()}
		o.Password = []byte(password)
		o.Now = time.Now
		o.App = os.DirFS("ui/dist")
	})
	srv := &http.Server{Addr: addr, Handler: c.Handler(), ReadHeaderTimeout: 5 * time.Second}
	if deadline, ok := t.Deadline(); ok {
		time.AfterFunc(time.Until(deadline)-time.Second, func() { _ = srv.Close() })
	}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}
