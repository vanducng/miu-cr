package serve

import (
	"errors"
	"fmt"
	"testing"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
)

func TestHostReviewRetriesStopsForAnOversizedRequest(t *testing.T) {
	tooLarge := &clierr.CLIError{Code: "provider.request_too_large"}
	if hostReviewRetries(tooLarge) || hostReviewRetries(fmt.Errorf("review: %w", tooLarge)) {
		t.Fatal("an oversized request must not be retried")
	}
	if !hostReviewRetries(&clierr.CLIError{Code: "agent.unavailable", Retry: true}) {
		t.Fatal("a provider outage must still be retried")
	}
	if !hostReviewRetries(errors.New("boom")) {
		t.Fatal("an untyped error keeps the retry")
	}
}
