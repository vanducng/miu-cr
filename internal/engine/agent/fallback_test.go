package agent

import (
	stdctx "context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/engine"
)

type stubAgent struct {
	Agent
	mu    sync.Mutex
	err   error
	calls int
}

func (s *stubAgent) Review(stdctx.Context, Context) (engine.ReviewOutput, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return engine.ReviewOutput{}, s.err
}

func routesOf(agents ...*stubAgent) []Route {
	var out []Route
	for i, a := range agents {
		out = append(out, Route{Name: string(rune('a' + i)), New: func() (Agent, error) { return a, nil }})
	}
	return out
}

func TestFallbackMovesOnceAndStaysOnTheNextRoute(t *testing.T) {
	spent := &stubAgent{err: &clierr.CLIError{Code: codeRateLimited}}
	good := &stubAgent{}
	var mu sync.Mutex
	var reports []string
	f := NewFallback(routesOf(spent, good), func(r string, err error) {
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			r += " refused"
		}
		reports = append(reports, r)
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := f.Review(stdctx.Background(), Context{}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	before := spent.calls
	if _, err := f.Review(stdctx.Background(), Context{}); err != nil || spent.calls != before {
		t.Fatalf("a later pass went back to the spent route: %v", err)
	}
	slices.Sort(reports)
	if !slices.Equal(reports, []string{"a refused", "b"}) {
		t.Fatalf("reports = %v", reports)
	}
}

func TestFallbackKeepsErrorsAnotherAccountCannotFix(t *testing.T) {
	big := &stubAgent{err: &clierr.CLIError{Code: codeRequestTooLarge}}
	next := &stubAgent{}
	if _, err := NewFallback(routesOf(big, next), nil).Review(stdctx.Background(), Context{}); err == nil || next.calls != 0 {
		t.Fatalf("err = %v, next called %d times", err, next.calls)
	}
	bad := &stubAgent{err: &clierr.CLIError{Code: codeAuthFailed}}
	last := &clierr.CLIError{Code: codeRateLimited}
	if _, err := NewFallback(routesOf(bad, &stubAgent{err: last}), nil).Review(stdctx.Background(), Context{}); !errors.Is(err, last) {
		t.Fatalf("every route refused: %v", err)
	}
}
