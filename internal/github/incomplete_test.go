package github

import (
	stdctx "context"
	"strings"
	"testing"
	"time"

	gh "github.com/google/go-github/v84/github"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine"
)

func subagentRunStats(failed bool, requireAll bool) map[string]any {
	status := "done"
	if failed {
		status = "failed"
	}
	return map[string]any{
		"truncation_level":   "full",
		"files_reviewed":     float64(12),
		"subagents_degraded": failed && requireAll,
		"subagents": []any{
			map[string]any{"name": "service", "status": status, "files_reviewed": float64(9)},
			map[string]any{"name": "default", "status": "done", "files_reviewed": float64(3)},
		},
	}
}

func TestSummarySaysReviewIsIncomplete(t *testing.T) {
	const notice = "> **Incomplete review:** 9 of 12 files did not get a complete review because a review pass failed."
	const held = "This run did not approve for that reason."
	openEntry := []LedgerEntry{{FP: "a", Status: statusOpen, Sev: "high"}}
	for _, tt := range []struct {
		name       string
		ledger     []LedgerEntry
		format     string
		failed     bool
		requireAll bool
		reason     string
		want       []string
		notWant    []string
	}{
		{"empty ledger", []LedgerEntry{}, "full", true, true, approveReasonGateFailed, []string{notice, held, "Incomplete-orange", "context-partial"}, []string{"Review passed", "complete diff"}},
		{"no ledger", nil, "full", true, true, approveReasonGateFailed, []string{notice, held, "Incomplete-orange"}, []string{"No_findings", "complete diff"}},
		{"minimal", []LedgerEntry{}, "minimal", true, true, approveReasonGateFailed, []string{notice, held, incompleteResultPlain}, []string{"all clear"}},
		{"open finding keeps its count", openEntry, "full", true, true, approveReasonGateFailed, []string{notice, "P1"}, []string{"Incomplete-orange"}},
		{"optional pass", []LedgerEntry{}, "full", true, false, approveReasonApproved, []string{notice}, []string{held, "Review passed"}},
		{"approval off", []LedgerEntry{}, "full", true, true, approveReasonNotRequested, []string{notice}, []string{held}},
		{"complete", []LedgerEntry{}, "full", false, true, approveReasonApproved, []string{"Review passed", "complete diff"}, []string{"ncomplete"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info, diffs, _ := presentationFixture()
			out := RenderSummaryFull(info, nil, subagentRunStats(tt.failed, tt.requireAll), 0, nil, nil,
				SummaryOptions{Diffs: diffs, Ledger: tt.ledger, Format: tt.format, ApprovalReason: tt.reason})
			for _, s := range tt.want {
				if !strings.Contains(out, s) {
					t.Errorf("missing %q in:\n%s", s, out)
				}
			}
			for _, s := range tt.notWant {
				if strings.Contains(out, s) {
					t.Errorf("unexpected %q in:\n%s", s, out)
				}
			}
		})
	}
}

func TestLedgerSyncKeepsIncompleteResult(t *testing.T) {
	info, diffs, _ := presentationFixture()
	entry := LedgerEntry{FP: "a", Status: statusOpen, Sev: "high"}
	body := RenderSummaryFull(info, nil, subagentRunStats(true, true), 0, nil, nil,
		SummaryOptions{Diffs: diffs, Ledger: []LedgerEntry{entry}, ApprovalReason: approveReasonGateFailed})
	entry.Status = statusResolved
	next, ok := replaceSummaryLedgerBody(body, info, []LedgerEntry{entry}, nil)
	if !ok {
		t.Fatal("summary body not recognized")
	}
	if strings.Contains(next, "Review passed") || !strings.Contains(next, "Incomplete-orange") || !strings.Contains(next, incompleteReviewPrefix) {
		t.Fatalf("resolved findings must not hide the incomplete review:\n%s", next)
	}
}

func TestCheckSummarySaysReviewIsIncomplete(t *testing.T) {
	if out := checkSummary(nil, subagentRunStats(true, true), 0); !strings.Contains(out, "Incomplete review: 9 of 12 files") || !strings.Contains(out, "Context: partial.") {
		t.Fatalf("check summary hides the failed pass: %q", out)
	}
	if out := checkSummary(nil, subagentRunStats(false, true), 0); strings.Contains(out, "Incomplete") {
		t.Fatalf("complete run reported incomplete: %q", out)
	}
}

func TestIncompleteReviewIsNotApprovedLater(t *testing.T) {
	now := time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC)
	const head = "bbbbbb2222222222222222222222222222222222"
	policy := config.ApprovalPolicy{Mode: "clean"}
	for _, tt := range []struct {
		name       string
		failed     bool
		requireAll bool
		wantReview int
	}{
		{"required pass failed", true, true, 0},
		{"optional pass failed", true, false, 1},
		{"complete", false, true, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info := &PRInfo{Owner: "o", Repo: "r", Number: 1, HeadSHA: head, HTMLBase: "https://github.com/o/r", ReviewCount: 1, AuthorAssociation: "MEMBER"}
			f := engine.Finding{File: "a.go", Line: 5, Severity: "low", Category: "bug", Title: "thing", QuotedCode: "x"}
			render := func(ledger []LedgerEntry, reason string) *syncRecordClient {
				body := RenderSummaryFull(info, []engine.Finding{f}, subagentRunStats(tt.failed, tt.requireAll), 0, nil, nil,
					SummaryOptions{Ledger: ledger, Published: true, ApprovalReason: reason})
				return &syncRecordClient{
					recordClient: recordClient{headSHA: head, issueStore: []*gh.IssueComment{{ID: gh.Ptr(int64(7)), User: &gh.User{Login: gh.Ptr("reviewer")}, Body: gh.Ptr(body)}}},
					threads:      []ReviewThread{{Resolved: true, Comments: []ReviewThreadComment{{Body: fpMarker(Fingerprint(f))}}}},
				}
			}

			synced := render(MergeLedger(nil, []engine.Finding{f}, "aaaaaa1", map[string]bool{"a.go": true}, now), approveReasonThresholdFailed)
			res, err := SyncSummaryConversationResolved(stdctx.Background(), synced, info, policy, now.Add(time.Hour))
			if err != nil || synced.createReviewN != tt.wantReview {
				t.Fatalf("sync: reviews=%d want %d, result %+v, err %v", synced.createReviewN, tt.wantReview, res, err)
			}

			retried := render([]LedgerEntry{}, approveReasonChecksNotGreen)
			retry, err := RetryDeferredApproval(stdctx.Background(), retried, info, policy)
			if err != nil || retried.createReviewN != tt.wantReview {
				t.Fatalf("retry: reviews=%d want %d, result %+v, err %v", retried.createReviewN, tt.wantReview, retry, err)
			}
		})
	}
}
