package agent

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
)

// usedUpMsg reports a plan, quota or balance that is spent. Unlike a burst limit, trying again shortly cannot help.
func usedUpMsg(msg string) bool {
	s := strings.ToLower(msg)
	for _, phrase := range []string{
		"limit exhausted",
		"usage limit reached",
		"usage_limit_reached",
		"insufficient_quota",
		"insufficient balance",
		"credit balance is too low",
	} {
		if strings.Contains(s, phrase) {
			return true
		}
	}
	return false
}

// Z.ai names its reset in Beijing time without a zone.
var (
	zaiResetAt = regexp.MustCompile(`limit will reset at (\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})`)
	zaiZone    = time.FixedZone("UTC+8", 8*60*60)
)

func resetFromMsg(msg string, now time.Time) time.Duration {
	m := zaiResetAt.FindStringSubmatch(msg)
	if m == nil {
		return 0
	}
	at, err := time.ParseInLocation(time.DateTime, m[1], zaiZone)
	if err != nil {
		return 0
	}
	return at.Sub(now)
}

// withRetryAfter records the Retry-After seconds on a rate limit that names no reset of its own.
func withRetryAfter(ce *clierr.CLIError, resp *http.Response) {
	if ce.Code != codeRateLimited || ce.Details["resets_in_seconds"] != nil || resp == nil {
		return
	}
	if n, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && n > 0 {
		if ce.Details == nil {
			ce.Details = map[string]any{}
		}
		ce.Details["retry_after_seconds"] = n
	}
}
