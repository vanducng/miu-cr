package wire

import (
	stdctx "context"
	"errors"
	"fmt"
	"testing"

	"github.com/vanducng/miu-cr/internal/cli"
)

func TestShouldPostReviewErrorSummary(t *testing.T) {
	tests := []struct {
		name   string
		post   bool
		isFork bool
		err    error
		want   bool
	}{
		{"genuine failure posts", true, false, errors.New("provider 500"), true},
		{"canceled (superseded/shutdown) skips", true, false, stdctx.Canceled, false},
		{"wrapped canceled skips", true, false, fmt.Errorf("agent loop: %w", stdctx.Canceled), false},
		{"deadline exceeded still posts", true, false, stdctx.DeadlineExceeded, true},
		{"fork skips", true, true, errors.New("provider 500"), false},
		{"no-post skips", false, false, errors.New("provider 500"), false},
		{"nil error skips", true, false, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldPostReviewErrorSummary(tt.post, tt.isFork, tt.err); got != tt.want {
				t.Fatalf("shouldPostReviewErrorSummary(%v,%v,%v)=%v want %v", tt.post, tt.isFork, tt.err, got, tt.want)
			}
		})
	}
}

func TestReviewErrorNoticeRequestTooLarge(t *testing.T) {
	notice := reviewErrorNotice(&cli.CLIError{
		Code:    "provider.request_too_large",
		Message: "prompt is too long",
		Hint:    "the request to the model was over the provider's size limit",
	})
	if notice.Level != "warning" || notice.Title != "Model request too large" {
		t.Fatalf("an oversized request must not render as an internal error: %+v", notice)
	}
	if notice.Code != "provider.request_too_large" {
		t.Fatalf("code=%q", notice.Code)
	}
}

func TestReviewErrorNoticeGitHubUnavailable(t *testing.T) {
	notice := reviewErrorNotice(&cli.CLIError{
		Code:    "github.unavailable",
		Message: `listing review comments: Get "https://api.github.com/repos/o/r/pulls/1/comments?per_page=100": unexpected EOF`,
		Retry:   true,
	})
	if notice.Level != "warning" || notice.Title != "GitHub unavailable" {
		t.Fatalf("classified GitHub blip must render as warning, got %+v", notice)
	}
	if notice.Code != "github.unavailable" {
		t.Fatalf("code=%q", notice.Code)
	}
}

func TestReviewErrorIsOperational(t *testing.T) {
	tests := []struct {
		name      string
		code      string
		retryable bool
		want      bool
	}{
		{"provider unavailable", "agent.unavailable", false, true},
		{"rate limited", "provider.rate_limited", false, true},
		{"request too large", "provider.request_too_large", false, true},
		{"quota", "quota.exceeded", false, true},
		{"timeout", "review.timeout", false, true},
		{"github unavailable", "github.unavailable", false, true},
		{"store unavailable", "store.unavailable", false, true},
		{"retryable provider family", "provider.busy", true, true},
		{"retryable unknown family", "internal.retryable", true, false},
		{"internal", "internal.error", false, false},
		{"config", "config.invalid", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reviewErrorIsOperational(tt.code, tt.retryable); got != tt.want {
				t.Fatalf("reviewErrorIsOperational(%q, %v)=%v want %v", tt.code, tt.retryable, got, tt.want)
			}
		})
	}
}

func TestReviewErrorTitle(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"agent.auth_failed", "Provider authentication issue"},
		{"agent.unavailable", "Provider unavailable"},
		{"provider.rate_limited", "Provider rate limit"},
		{"provider.request_too_large", "Model request too large"},
		{"quota.exceeded", "Provider quota reached"},
		{"review.timeout", "Review timed out"},
		{"review.stalled", "Review stalled"},
		{"github.rate_limited", "GitHub rate limit"},
		{"github.unavailable", "GitHub unavailable"},
		{"store.unavailable", "Review store unavailable"},
		{"internal.error", "Operational review issue"},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			if got := reviewErrorTitle(tt.code); got != tt.want {
				t.Fatalf("reviewErrorTitle(%q)=%q want %q", tt.code, got, tt.want)
			}
		})
	}
}

func TestReviewErrorTextLooksOperational(t *testing.T) {
	tests := []struct {
		name string
		msg  string
		want bool
	}{
		{"timeout", "context deadline exceeded", true},
		{"rate", "provider rate limit reached", true},
		{"quota", "quota exhausted", true},
		{"overload", "service overloaded", true},
		{"529", "upstream returned 529", true},
		{"network", "network connection reset", true},
		{"unexpected eof", `listing review comments: Get "https://api.github.com/repos/o/r/pulls/1/comments?per_page=100": unexpected EOF`, true},
		{"internal panic", "panic in renderer", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reviewErrorTextLooksOperational(tt.msg); got != tt.want {
				t.Fatalf("reviewErrorTextLooksOperational(%q)=%v want %v", tt.msg, got, tt.want)
			}
		})
	}
}
