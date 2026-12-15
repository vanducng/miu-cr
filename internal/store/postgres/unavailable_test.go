package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
)

func TestUnavailableKeepsCancellation(t *testing.T) {
	err := unavailable("save review", context.Canceled)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("a cancelled store call must still be a cancellation")
	}
	var ce *clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != "store.unavailable" {
		t.Fatalf("%v", err)
	}
	if errors.Is(unavailable("save review", errors.New("connection refused")), context.Canceled) {
		t.Fatal("a connection error is not a cancellation")
	}
}
