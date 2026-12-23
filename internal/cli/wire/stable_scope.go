package wire

import (
	stdctx "context"
	"log/slog"
	"strings"

	"github.com/vanducng/miu-cr/internal/cli"
	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine"
	"github.com/vanducng/miu-cr/internal/engine/diff"
	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
	mgithub "github.com/vanducng/miu-cr/internal/github"
	"github.com/vanducng/miu-cr/internal/store"
)

func priorReviewSHA(info *mgithub.PRInfo) string {
	if info == nil {
		return ""
	}
	if s := strings.TrimSpace(info.PriorPublishedHeadSHA); s != "" {
		return s
	}
	return strings.TrimSpace(info.PriorSummaryHeadSHA)
}

// sameReviewedCommit reports whether prior names head. The summary footer stores
// a short SHA, which never equals the full head.
func sameReviewedCommit(prior, head string) bool {
	prior = strings.TrimSpace(prior)
	head = strings.TrimSpace(head)
	if len(prior) < 7 || head == "" {
		return false
	}
	return strings.HasPrefix(strings.ToLower(head), strings.ToLower(prior))
}

// stableDelta is what changed since the last trusted review, or nil when that is
// unknown or the review left no ledger to carry findings forward.
func stableDelta(ctx stdctx.Context, runner *gitcmd.Runner, dir string, info *mgithub.PRInfo) []diff.Diff {
	if info == nil || !info.LedgerTrusted || len(info.PriorLedger) == 0 {
		return nil
	}
	prior := priorReviewSHA(info)
	if prior == "" || sameReviewedCommit(prior, info.HeadSHA) {
		return nil
	}
	delta, err := diff.Between(ctx, dir, prior, info.HeadSHA, runner)
	if err != nil {
		slog.Warn("review: stable scope unavailable",
			"repo", info.Owner+"/"+info.Repo, "pr", info.Number,
			"head_sha", shortSHA(info.HeadSHA), "prior_sha", shortSHA(prior),
			"reason_code", "delta_unavailable", "error", config.RedactString(err.Error()))
		return nil
	}
	// An empty diff parses as nil. Nil means the scope is unknown, so a clean
	// delta must be an empty slice or omitted findings resolve under the old rule.
	if delta == nil {
		delta = []diff.Diff{}
	}
	return delta
}

// followUpDelta is the delta a follow-up review can be narrowed to, or nil for a
// full review. applyStableScope already drops new findings outside it and the
// ledger carries the open ones, so unchanged files cost tokens and add nothing.
func followUpDelta(ctx stdctx.Context, runner *gitcmd.Runner, dir string, info *mgithub.PRInfo, hist store.Store, req cli.PRReviewRequest) []diff.Diff {
	if req.Force || !req.Post || req.Mode == "checks" || info == nil || strings.TrimSpace(info.PriorPublishedHeadSHA) == "" {
		return nil
	}
	if !priorReviewComplete(ctx, hist, info) {
		return nil
	}
	delta := stableDelta(ctx, runner, dir, info)
	if delta != nil {
		slog.Info("review: follow-up scope",
			"repo", info.Owner+"/"+info.Repo, "pr", info.Number,
			"head_sha", shortSHA(info.HeadSHA), "prior_sha", shortSHA(info.PriorPublishedHeadSHA),
			"reason_code", "follow_up_scope", "files_touched", len(delta))
	}
	return delta
}

// priorReviewComplete reports whether the last saved review covered every file it
// was given. A follow-up with nothing to read saves no record, so its head may be newer.
func priorReviewComplete(ctx stdctx.Context, hist store.Store, info *mgithub.PRInfo) bool {
	if hist == nil {
		return false
	}
	last, ok, err := hist.LatestReviewForPR(ctx, store.PRKey{Owner: info.Owner, Repo: info.Repo, Number: info.Number})
	if err != nil || !ok {
		return false
	}
	rec, ok := loadPriorReview(ctx, hist, last.ID)
	if !ok {
		return false
	}
	failed, _ := rec.Stats["subagents_failed"].(float64)
	return failed == 0 && rec.Stats["truncation_level"] == "full"
}

// applyStableScope drops findings whose quoted code the commits since the last
// trusted review did not add or delete, and records which prior lines stayed in place.
// An untrusted ledger or a missing delta keeps the findings and leaves the stable maps nil.
func applyStableScope(ctx stdctx.Context, runner *gitcmd.Runner, dir string, info *mgithub.PRInfo, findings []engine.Finding, stats *map[string]any) ([]engine.Finding, map[string]bool) {
	delta := stableDelta(ctx, runner, dir, info)
	if delta == nil {
		return findings, nil
	}
	prior := priorReviewSHA(info)
	info.StableFPs = mgithub.UntouchedAnchors(info.PriorLedger, delta)
	info.StableLines = mgithub.ShiftedLines(info.PriorLedger, delta)
	kept, dropped := mgithub.SelectStableFindings(findings, info.PriorLedger, delta)
	if stats != nil {
		if *stats == nil {
			*stats = map[string]any{}
		}
		(*stats)["stable_scope_dropped"] = dropped
	}
	slog.Info("review: stable scope",
		"repo", info.Owner+"/"+info.Repo, "pr", info.Number,
		"head_sha", shortSHA(info.HeadSHA), "prior_sha", shortSHA(prior),
		"reason_code", "stable_scope", "dropped", dropped, "kept", len(kept))
	return kept, mgithub.StablePaths(info.Files, info.PriorLedger, delta)
}

// ledgerDiffNeeded is true when a trusted prior ledger still has to see the
// pull request diff. Without it a dry run cannot resolve rows the post path would.
func ledgerDiffNeeded(info *mgithub.PRInfo, captured bool) bool {
	return info != nil && info.LedgerTrusted && len(info.PriorLedger) > 0 && !captured
}

// syncFilteredReview writes the post-filter findings over the engine's pre-filter save.
// A store error is logged and does not fail the review.
func syncFilteredReview(ctx stdctx.Context, hist store.Store, id string, findings []engine.Finding, stats map[string]any) {
	if hist == nil || id == "" {
		return
	}
	rec, err := hist.GetReview(ctx, id)
	if err != nil {
		slog.Warn("review: stable scope history sync failed",
			"review_id", id, "reason_code", "history_sync_failed", "error", config.RedactString(err.Error()))
		return
	}
	rec.Findings = findings
	rec.Stats = stats
	if _, err := hist.UpsertReview(ctx, rec); err != nil {
		slog.Warn("review: stable scope history sync failed",
			"review_id", id, "reason_code", "history_sync_failed", "error", config.RedactString(err.Error()))
	}
}
