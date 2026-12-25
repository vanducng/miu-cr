package agent

import (
	stdctx "context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/vanducng/miu-cr/internal/config"
)

type stubbornAnthropic struct {
	answerAt int
	sent     []anthropic.MessageNewParams
}

func (f *stubbornAnthropic) newMessage(_ stdctx.Context, params anthropic.MessageNewParams) (*anthropic.Message, error) {
	f.sent = append(f.sent, params)
	body := toolUseMessage(fmt.Sprintf("tu_%d", len(f.sent)), "grep", map[string]any{"pattern": "x"})
	if f.answerAt > 0 && len(f.sent) >= f.answerAt {
		body = textMessage(`{"findings":[{"file":"a.go","existing_code":"x","severity":"high","category":"bug","rationale":"r"}]}`)
	}
	var msg anthropic.Message
	return &msg, json.Unmarshal([]byte(body), &msg)
}

func sentText(params anthropic.MessageNewParams) string {
	raw, _ := json.Marshal(params.Messages)
	return string(raw)
}

func TestLargeReviewFinalizesOnTheWholeDiff(t *testing.T) {
	maxTurns := 3
	diff := strings.Repeat("a changed line\n", 2*flattenedPromptRunes/15) + "LAST_LINE_OF_DIFF"
	fc := &stubbornAnthropic{answerAt: maxTurns + 1}
	a := &anthropicAgent{client: fc, model: "claude-test"}
	out, err := a.Review(stdctx.Background(), Context{Text: diff, RepoDir: t.TempDir(), Tools: config.ReviewTools{MaxTurns: &maxTurns}})
	if err != nil || len(out.Findings) != 1 {
		t.Fatalf("findings = %d, err = %v", len(out.Findings), err)
	}
	for i, params := range fc.sent {
		if !strings.Contains(sentText(params), "LAST_LINE_OF_DIFF") {
			t.Errorf("turn %d lost the end of the diff", i+1)
		}
		if len(params.Tools) == 0 {
			t.Errorf("turn %d withdrew the tools", i+1)
		}
	}
	if last := sentText(fc.sent[len(fc.sent)-1]); strings.Count(last, "Tool budget reached") != 2 || !strings.Contains(last, `"is_error":true`) {
		t.Error("a tool call past the budget must be refused, not run")
	}
}

func TestLargeReviewThatNeverAnswersFails(t *testing.T) {
	maxTurns := 2
	fc := &stubbornAnthropic{}
	a := &anthropicAgent{client: fc, model: "claude-test"}
	_, err := a.Review(stdctx.Background(), Context{Text: strings.Repeat("x", 2*flattenedPromptRunes), RepoDir: t.TempDir(), Tools: config.ReviewTools{MaxTurns: &maxTurns}})
	if err == nil || !strings.Contains(err.Error(), "finalization") || len(fc.sent) != maxTurns+maxRefusedRounds {
		t.Fatalf("calls = %d, err = %v", len(fc.sent), err)
	}
}

func TestLargeReviewOutlastsQueuedToolCalls(t *testing.T) {
	maxTurns := 2
	fc := &stubbornAnthropic{answerAt: maxTurns + 3*maxEmptyRounds}
	a := &anthropicAgent{client: fc, model: "claude-test"}
	out, err := a.Review(stdctx.Background(), Context{Text: strings.Repeat("x", 2*flattenedPromptRunes), RepoDir: t.TempDir(), Tools: config.ReviewTools{MaxTurns: &maxTurns}})
	if err != nil || len(out.Findings) != 1 {
		t.Fatalf("findings = %d after %d calls, err = %v", len(out.Findings), len(fc.sent), err)
	}
}
