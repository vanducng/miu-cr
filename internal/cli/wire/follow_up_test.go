package wire

import (
	stdctx "context"
	"path/filepath"
	"testing"

	"github.com/vanducng/miu-cr/internal/cli"
	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine"
	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
	mgithub "github.com/vanducng/miu-cr/internal/github"
	"github.com/vanducng/miu-cr/internal/store"
	"github.com/vanducng/miu-cr/internal/store/sqlite"
)

func TestFollowUpDeltaFallsBackToAFullReview(t *testing.T) {
	ctx, runner := stdctx.Background(), gitcmd.New()
	dir, base, head := setupRepo(t, runner)
	post := cli.PRReviewRequest{Post: true, Mode: "review"}
	whole := map[string]any{"truncation_level": "full"}
	for name, tc := range map[string]struct {
		req    cli.PRReviewRequest
		stats  map[string]any
		change func(*mgithub.PRInfo)
		narrow bool
	}{
		"follow-up":              {req: post, stats: whole, narrow: true},
		"forced":                 {req: cli.PRReviewRequest{Post: true, Force: true}, stats: whole},
		"not posted":             {req: cli.PRReviewRequest{}, stats: whole},
		"checks mode":            {req: cli.PRReviewRequest{Post: true, Mode: "checks"}, stats: whole},
		"no saved review":        {req: post},
		"a subagent failed":      {req: post, stats: map[string]any{"truncation_level": "full", "subagents_failed": float64(1)}},
		"the diff was cut":       {req: post, stats: map[string]any{"truncation_level": "hunks"}},
		"last review was clean":  {req: post, stats: whole, change: func(i *mgithub.PRInfo) { i.PriorLedger = nil }},
		"someone else's summary": {req: post, stats: whole, change: func(i *mgithub.PRInfo) { i.LedgerTrusted = false }},
		"never published":        {req: post, stats: whole, change: func(i *mgithub.PRInfo) { i.PriorPublishedHeadSHA, i.PriorSummaryHeadSHA = "", base }},
		"commit is gone":         {req: post, stats: whole, change: func(i *mgithub.PRInfo) { i.PriorPublishedHeadSHA = "deadbeefdeadbeef" }},
	} {
		t.Run(name, func(t *testing.T) {
			hist, err := sqlite.Open(filepath.Join(t.TempDir(), "s.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer hist.Close()
			if tc.stats != nil {
				if _, err := hist.SaveReview(ctx, store.ReviewRecord{Owner: "acme", Repo: "app", Number: 1, HeadSHA: base, Mode: "pr", Stats: tc.stats}); err != nil {
					t.Fatal(err)
				}
			}
			info := &mgithub.PRInfo{Owner: "acme", Repo: "app", Number: 1, HeadSHA: head, LedgerTrusted: true, PriorPublishedHeadSHA: base,
				PriorLedger: []mgithub.LedgerEntry{{FP: "aa", Path: "other.go", Status: "open"}}}
			if tc.change != nil {
				tc.change(info)
			}
			if got := followUpDelta(ctx, runner, dir, info, hist, tc.req); (got != nil) != tc.narrow {
				t.Fatalf("narrowed = %v, want %v", got != nil, tc.narrow)
			}
		})
	}
}

func TestOpenFindingInAnUnreadFileBlocksApproval(t *testing.T) {
	runner := gitcmd.New()
	dir, base, head := setupRepo(t, runner)
	approve := func(ledger []mgithub.LedgerEntry, stats map[string]any) *cli.PRResult {
		t.Helper()
		info := &mgithub.PRInfo{Owner: "o", Repo: "r", Number: 7, HeadSHA: head, BaseSHA: base, BaseBranch: "main", AuthorAssociation: "MEMBER",
			PriorLedger: ledger, StablePaths: map[string]bool{"other.go": true}}
		pr := &cli.PRResult{SummaryAction: "none"}
		res := engine.ReviewResult{Stats: stats}
		if err := publishReview(stdctx.Background(), &fakeGitHub{headSHA: head}, runner, dir, info, res, pr, cli.PRReviewRequest{Gate: "high", Approval: config.ApprovalPolicy{Mode: "clean"}}, nil, embedWriter{}, nil, nil, ""); err != nil {
			t.Fatal(err)
		}
		return pr
	}
	nothingRead := map[string]any{"files_reviewed": float64(0), engine.StatFilesUnchanged: float64(2)}
	open := []mgithub.LedgerEntry{{FP: "aa", Path: "other.go", Line: 3, Sev: "low", Status: "open", Title: "t"}}
	if pr := approve(open, nothingRead); pr.ApproveAction == "approved" {
		t.Fatal("approved with a finding still open")
	}
	resolved := []mgithub.LedgerEntry{{FP: "aa", Path: "other.go", Line: 3, Sev: "low", Status: "resolved", Title: "t"}}
	if pr := approve(resolved, nothingRead); pr.ApproveAction != "approved" {
		t.Fatalf("every finding resolved, yet %s: %s", pr.ApproveAction, pr.ApproveReason)
	}

	info := prInfo("sha-1")
	info.AuthorAssociation, info.PriorLedger = "MEMBER", open
	if !approvalReuseOK(stdctx.Background(), &fakeGitHub{}, info, store.ReviewRecord{Stats: nothingRead}, true, config.ApprovalPolicy{Mode: "clean"}, "high") {
		t.Fatal("an open finding means no approval is expected, so the review is reused")
	}
}
