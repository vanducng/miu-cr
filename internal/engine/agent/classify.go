package agent

import (
	"strings"
	"time"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/config"
)

// Stable typed-error codes shared across all backends so a consuming agent
// branches on the code regardless of provider. ctx timeout/cancel are typed at
// the review layer (the timeout owner), not here.
const (
	codeAuthExpired     = "agent.auth_expired"
	codeAuthFailed      = "agent.auth_failed"
	codeRateLimited     = "provider.rate_limited"
	codeUnavailable     = "agent.unavailable"
	codeRequestTooLarge = "provider.request_too_large"
	hintLoginAnthropic  = "run `miucr login --provider anthropic` (or set a valid --api-key/ANTHROPIC_API_KEY)"
	hintLoginOpenAI     = "run `miucr login --provider openai`"
)

// classifyStatus maps a proven HTTP status from a backend into the stable typed
// taxonomy, or nil when the status is not one we classify (caller keeps its
// bare %w error so the ctx chain and unknown-error default stay intact). msg is
// redacted defensively; loginHint names the provider-specific login. authCode is
// the 401/403 code: auth_failed for a bad api key, auth_expired for an OAuth token.
func classifyStatus(status int, msg, loginHint, authCode string) *clierr.CLIError {
	switch {
	case status == 429 || ((status == 400 || status == 402 || status == 403) && usedUpMsg(msg)):
		ce := &clierr.CLIError{
			Code:    codeRateLimited,
			Message: config.RedactString(msg),
			Hint:    "rate limited — wait for the reset window and retry",
			Exit:    1,
			Retry:   true,
		}
		if usedUpMsg(msg) {
			ce.Hint = "the account's usage is spent — wait for its reset, add credit, or use another provider account"
			ce.Details = map[string]any{"used_up": true}
			if d := resetFromMsg(msg, time.Now()); d > 0 {
				ce.Details["resets_in_seconds"] = int(d.Seconds())
			}
		}
		return ce
	case status == 401 || status == 403:
		return &clierr.CLIError{
			Code:    authCode,
			Message: config.RedactString(msg),
			Hint:    loginHint,
			Exit:    1,
		}
	// 413 is a gateway rejecting the body. Its page does not carry the provider phrase, and the same body fails again.
	case status == 413 || (status == 400 && requestTooLargeMsg(msg)):
		return &clierr.CLIError{
			Code:    codeRequestTooLarge,
			Message: config.RedactString(msg),
			Hint:    "the request to the model was over the provider's size limit; a tool result or the review context was too large",
			Exit:    1,
		}
	case status == 400 && (modelCatalogNotReadyMsg(msg) || providerRunFailedMsg(msg)):
		// A 400 here is an upstream run that failed before it produced a review:
		// the model list was not registered yet, or the agent run died with an
		// opaque internal error. Both clear on retry. A real invalid request does not.
		return &clierr.CLIError{
			Code:    codeUnavailable,
			Message: config.RedactString(msg),
			Hint:    "provider run failed; retry shortly",
			Exit:    1,
			Retry:   true,
		}
	case status >= 500 && status <= 599:
		return &clierr.CLIError{
			Code:    codeUnavailable,
			Message: config.RedactString(msg),
			Hint:    "provider unavailable — retry shortly",
			Exit:    1,
			Retry:   true,
		}
	default:
		return nil
	}
}

func modelCatalogNotReady(err error) bool {
	if err == nil {
		return false
	}
	return modelCatalogNotReadyMsg(err.Error())
}

func modelCatalogNotReadyMsg(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "unknown provider for model")
}

func providerRunFailed(err error) bool {
	if err == nil {
		return false
	}
	return providerRunFailedMsg(err.Error())
}

func requestTooLargeMsg(msg string) bool {
	s := strings.ToLower(msg)
	for _, phrase := range []string{
		"string_above_max_length",
		"context_length_exceeded",
		"prompt is too long",
		"exceeds the context window",
		"maximum context length",
		"conversation too long",
		"no longer fits in the model's context window",
	} {
		if strings.Contains(s, phrase) {
			return true
		}
	}
	return false
}

func providerRunFailedMsg(msg string) bool {
	s := strings.ToLower(msg)
	return strings.Contains(s, "[internal] error") || strings.Contains(s, "run_failed")
}
