package github

import (
	"fmt"
	"strings"

	"github.com/vanducng/miu-cr/internal/engine"
)

const (
	incompleteReviewPrefix = "> **Incomplete review:**"
	approvalHeldMarker     = "<!-- miu-cr-approval-held:incomplete_review -->"
	incompleteResultBadge  = "<sub><sub>![Incomplete](https://img.shields.io/badge/Incomplete-orange?style=flat)</sub></sub> no findings in the files that were reviewed"
	incompleteResultPlain  = "incomplete, no findings in the files that were reviewed"
	contextLevelPartial    = "partial"
)

func incompleteFiles(stats map[string]any) (missed, total int) {
	items, _ := stats["subagents"].([]any)
	for _, item := range items {
		sub, _ := item.(map[string]any)
		n := statIntVal(sub, "files_reviewed")
		total += n
		if sub["status"] == "failed" {
			missed += n
		}
	}
	return missed, total
}

func contextLevel(stats map[string]any) string {
	if missed, _ := incompleteFiles(stats); missed > 0 {
		return contextLevelPartial
	}
	return truncationLevel(stats)
}

func incompleteReviewText(missed, total int) string {
	return fmt.Sprintf("%d of %d file%s did not get a complete review because a review pass failed.", missed, total, plural(total))
}

func renderIncompleteReview(b *strings.Builder, stats map[string]any, approvalReason string) {
	missed, total := incompleteFiles(stats)
	if missed == 0 {
		return
	}
	if engine.SubagentsDegraded(stats) {
		b.WriteString(approvalHeldMarker + "\n")
	}
	b.WriteString(incompleteReviewPrefix + " " + incompleteReviewText(missed, total))
	if engine.SubagentsDegraded(stats) && approvalReason == approveReasonGateFailed {
		b.WriteString(" This run did not approve for that reason.")
	}
	b.WriteString("\n\n")
}

func hasOpenLedgerEntry(entries []LedgerEntry) bool {
	for _, e := range entries {
		if ledgerBlocksApproval(e.Status) {
			return true
		}
	}
	return false
}
