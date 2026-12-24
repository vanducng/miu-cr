package github

import (
	stdctx "context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	gh "github.com/google/go-github/v84/github"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine"
	"github.com/vanducng/miu-cr/internal/engine/diff"
	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
)

// ReviewMarker is the hidden HTML marker on the first line of the summary issue
// comment; its presence identifies the single miucr-authored summary comment so a
// re-run finds and EDITS it in place (UpsertSummaryComment) instead of stacking.
const ReviewMarker = "<!-- miu-cr-review -->"

const fpPrefix = "miucr:fp="

// maxInlineComments caps inline comments in a single review. GitHub 422s the whole
// review when it carries too many inline comments (~50); we post the top-N by
// severity and note any omitted count in the summary body.
const maxInlineComments = 40

var fpMarkerRe = regexp.MustCompile(`<!-- miucr:fp=([0-9a-f]{16}) -->`)

// runsCountRe extracts the storeless "Nth review" counter the upsert embeds in
// the summary comment; the value is a trusted int we wrote, never model text.
var runsCountRe = regexp.MustCompile(`<!-- miu-cr-runs:(\d+) -->`)
var publishedRe = regexp.MustCompile(`<!-- miu-cr-published:([0-9a-fA-F]{7,40})(?::([0-9a-f]{16,64}))? -->`)

// runsCountToken renders the hidden runs counter line for the summary comment.
func runsCountToken(n int) string { return fmt.Sprintf("<!-- miu-cr-runs:%d -->", n) }
func publishedToken(sha, key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	if key != "" {
		return fmt.Sprintf("<!-- miu-cr-published:%s:%s -->", strings.ToLower(strings.TrimSpace(sha)), key)
	}
	return fmt.Sprintf("<!-- miu-cr-published:%s -->", strings.ToLower(strings.TrimSpace(sha)))
}

// parseRunsCount returns the first runs counter in body, or 0 when absent/garbled.
func parseRunsCount(body string) int {
	m := runsCountRe.FindStringSubmatch(body)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}

func parsePublishedCommit(body string) string {
	m := publishedRe.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

func parsePublishedKey(body string) string {
	m := publishedRe.FindStringSubmatch(body)
	if m == nil || len(m) < 3 {
		return ""
	}
	return strings.ToLower(m[2])
}

// DiffsForPR re-derives the PR diff by re-running the engine's own diff.GetDiff
// over the temp clone with the SAME ModeRange/From/To the engine anchored
// against, so inline filtering and anchoring share one deterministic hunk set
// without threading diffs out of internal/engine.
func DiffsForPR(ctx stdctx.Context, runner *gitcmd.Runner, tempDir, baseSHA, headSHA string) ([]diff.Diff, error) {
	return diff.GetDiff(ctx, diff.ModeRange, tempDir, baseSHA, headSHA, "", runner)
}

// FilterMode controls which findings are eligible for inline posting, mirroring
// reviewdog's diff knob. DiffContext (default) keeps findings on any RIGHT-side
// (added or context) diff line; Added keeps only findings on added lines; File
// keeps findings on any file present in the diff; NoFilter keeps everything.
// Findings outside the diff (File/NoFilter) are routed to summary/SARIF/local by
// the caller, never inline (GitHub 422s an off-diff inline comment).
type FilterMode string

const (
	FilterAdded       FilterMode = "added"
	FilterDiffContext FilterMode = "diff_context"
	FilterFile        FilterMode = "file"
	FilterNoFilter    FilterMode = "nofilter"
)

// ValidFilterMode reports whether s is a recognized --filter-mode value.
func ValidFilterMode(s string) bool {
	switch FilterMode(s) {
	case FilterAdded, FilterDiffContext, FilterFile, FilterNoFilter:
		return true
	}
	return false
}

// ValidMinSeverity reports whether s is a recognized --min-severity value
// (none disables the floor; the rest are the standard severities).
func ValidMinSeverity(s string) bool {
	switch s {
	case "none", "info", "low", "medium", "high", "critical":
		return true
	}
	return false
}

// MinSeverityFloor keeps only findings whose severity reaches min (a high→low
// rank). An empty/"none" min is a no-op (current behavior). An unknown-severity
// finding (rank past the table) is dropped only when a real floor is set, so a
// floor never silently posts an ungraded finding inline.
func MinSeverityFloor(findings []engine.Finding, min string) []engine.Finding {
	if min == "" || min == "none" {
		return findings
	}
	floor := severityRank(min)
	kept := make([]engine.Finding, 0, len(findings))
	for _, f := range findings {
		if severityRank(f.Severity) <= floor {
			kept = append(kept, f)
		}
	}
	return kept
}

// filterToDiffHunks keeps only findings inline-eligible under DiffContext: an
// anchored Line on a RIGHT-side (added or context) line inside one of the PR's
// diff hunks. It is filterFindings(FilterDiffContext), kept as a named helper
// because it is the inline default and is referenced widely.
func filterToDiffHunks(findings []engine.Finding, diffs []diff.Diff) []engine.Finding {
	return filterFindings(findings, diffs, FilterDiffContext)
}

// filterFindings selects findings per mode. For Added/DiffContext a finding must
// anchor on the corresponding RIGHT-side line; for File the finding's file must be
// in the diff; for NoFilter all findings pass. Line==0 (drift) findings are kept
// only by File/NoFilter: they can never be inlined but must still reach SARIF/local.
func filterFindings(findings []engine.Finding, diffs []diff.Diff, mode FilterMode) []engine.Finding {
	if mode == FilterNoFilter {
		out := make([]engine.Finding, len(findings))
		copy(out, findings)
		return out
	}

	// File mode keys only on file presence; skip the per-line hunk maps entirely.
	if mode == FilterFile {
		filesInDiff := make(map[string]bool, len(diffs))
		for i := range diffs {
			path := diffs[i].NewPath
			if path == "" || path == "/dev/null" {
				continue
			}
			filesInDiff[path] = true
		}
		kept := make([]engine.Finding, 0, len(findings))
		for _, f := range findings {
			if filesInDiff[f.File] {
				kept = append(kept, f)
			}
		}
		return kept
	}

	addedLines := make(map[string]map[int]bool, len(diffs))
	contextLines := make(map[string]map[int]bool, len(diffs))
	ensure := func(m map[string]map[int]bool, p string) map[int]bool {
		if m[p] == nil {
			m[p] = map[int]bool{}
		}
		return m[p]
	}
	for i := range diffs {
		d := &diffs[i]
		path := d.NewPath
		if path == "" || path == "/dev/null" {
			continue
		}
		for _, h := range diff.ParseHunks(d.Diff) {
			newLine := h.NewStart
			for _, l := range h.Lines {
				switch l.Type {
				case diff.HunkContext:
					ensure(contextLines, path)[newLine] = true
					newLine++
				case diff.HunkAdded:
					ensure(addedLines, path)[newLine] = true
					newLine++
				case diff.HunkDeleted:
				}
			}
		}
	}

	kept := make([]engine.Finding, 0, len(findings))
	for _, f := range findings {
		switch mode {
		case FilterAdded:
			if f.Line != 0 && addedLines[f.File][f.Line] {
				kept = append(kept, f)
			}
		default: // FilterDiffContext
			if f.Line != 0 && (addedLines[f.File][f.Line] || contextLines[f.File][f.Line]) {
				kept = append(kept, f)
			}
		}
	}
	return kept
}

// inlineEligible selects findings postable as inline comments under mode. Added
// restricts to added lines; every other mode (including file/nofilter) is clamped
// to diff_context: a finding off a RIGHT-side diff line can never be inlined
// (GitHub 422), so file/nofilter only ever WIDEN the summary/SARIF/local set, never
// the inline set.
func inlineEligible(findings []engine.Finding, diffs []diff.Diff, mode FilterMode) []engine.Finding {
	if mode == FilterAdded {
		return filterFindings(findings, diffs, FilterAdded)
	}
	return filterFindings(findings, diffs, FilterDiffContext)
}

// hunkRightSets returns, per new-path, the RIGHT-side (added+context) line set of
// EACH hunk separately, so a multi-line range can be proven contiguous WITHIN one
// hunk (GitHub 422s a range spanning two hunks or off the diff).
func hunkRightSets(diffs []diff.Diff) map[string][]map[int]bool {
	out := make(map[string][]map[int]bool, len(diffs))
	for i := range diffs {
		d := &diffs[i]
		path := d.NewPath
		if path == "" || path == "/dev/null" {
			continue
		}
		for _, h := range diff.ParseHunks(d.Diff) {
			set := map[int]bool{}
			newLine := h.NewStart
			for _, l := range h.Lines {
				switch l.Type {
				case diff.HunkContext, diff.HunkAdded:
					set[newLine] = true
					newLine++
				case diff.HunkDeleted:
				}
			}
			if len(set) > 0 {
				out[path] = append(out[path], set)
			}
		}
	}
	return out
}

// rangeInOneHunk reports whether [start,end] is a contiguous RIGHT-side range fully
// contained in ONE hunk of path (every line start..end present in the same hunk
// set). It is the GitHub 422 guard for multi-line range comments.
func rangeInOneHunk(sets map[string][]map[int]bool, path string, start, end int) bool {
	if start <= 0 || end <= start {
		return false
	}
	for _, set := range sets[path] {
		all := true
		for ln := start; ln <= end; ln++ {
			if !set[ln] {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// normalizeForFingerprint produces the line-free content key fed into
// fingerprint. It is deliberately LESS lossy than the anchor's splitAndNormalize:
// per line it strips a single leading diff +/- marker and trailing whitespace and
// normalizes CRLF→LF, but PRESERVES leading indentation and blank lines so that
// findings differing only by indentation or blank-line structure keep distinct
// fingerprints (no over-dedup). It is NOT the anchor's matching normalize.
func normalizeForFingerprint(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	// Strip the leading diff column ONLY when the whole quote is a diff hunk:
	// every non-blank line starts with '+', '-', or ' ' AND at least one is a real
	// '+'/'-' change line. The marker requirement avoids treating ordinary
	// space-indented code (all lines start with ' ') as a diff and shaving its
	// indentation; the all-lines check avoids corrupting genuine code like "-1".
	isDiff, hasMarker := true, false
	for _, line := range lines {
		t := strings.TrimRight(line, " \t")
		if t == "" {
			continue
		}
		switch t[0] {
		case '+', '-':
			hasMarker = true
		case ' ':
		default:
			isDiff = false
		}
		if !isDiff {
			break
		}
	}
	for i, line := range lines {
		line = strings.TrimRight(line, " \t")
		if isDiff && hasMarker && len(line) > 0 {
			line = line[1:] // drop the +/-/space diff column
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// fingerprint is a stable, line-INDEPENDENT short hash over
// path|category|sha256(normalizeForFingerprint(QuotedCode)). Dropping Line makes a
// re-anchored finding map to the SAME hash, so the existing <!-- miucr:fp=hash -->
// markers dedupe across pushes with no DB. Dropping Rationale (LLM free-text)
// keeps the key from fragmenting. Best-effort: a re-quoted span for the same bug
// yields a different fp (under-dedup); semantic matching is M7.
func fingerprint(f engine.Finding) string {
	norm := normalizeForFingerprint(f.QuotedCode)
	var code [32]byte
	if norm == "" {
		// An empty normalized quote (empty or lone-marker QuotedCode) hashes to a
		// constant, collapsing every empty-quote finding on the same file+category
		// to one fp (silent over-dedup). Disambiguate with Line+Rationale so distinct
		// empty-quote findings keep distinct fingerprints; the non-empty path below is
		// byte-identical to before.
		code = sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s", f.Line, f.Rationale)))
	} else {
		code = sha256.Sum256([]byte(norm))
	}
	key := fmt.Sprintf("%s|%s|%x", f.File, f.Category, code[:])
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// Fingerprint exposes the content-stable, line-independent finding fingerprint to
// the wire layer so the PR-thread store keys rows on the SAME hash carried by the
// inline-comment markers (byte-identical to the marker contract).
func Fingerprint(f engine.Finding) string { return fingerprint(f) }

func fpMarker(fp string) string { return fmt.Sprintf("<!-- %s%s -->", fpPrefix, fp) }

// ExistingFingerprints scans posted inline review comments for our hidden fp
// markers and returns fp -> the comment's HTML URL (the #discussion_r… thread
// anchor). The KEYS are the dedup set (PostReview skips findings already
// commented in a prior run); the VALUES let the summary's Location column link
// straight to the inline thread. First (root) comment wins per fp.
func ExistingFingerprints(ctx stdctx.Context, client Client, info *PRInfo) (map[string]string, error) {
	fps := map[string]string{}
	opts := &gh.PullRequestListCommentsOptions{ListOptions: gh.ListOptions{PerPage: 100}}
	for {
		comments, resp, err := client.ListReviewComments(ctx, info.Owner, info.Repo, info.Number, opts)
		if err != nil {
			return nil, mapWriteError("github.list_review_comments_failed", "listing review comments", err)
		}
		for _, c := range comments {
			for _, m := range fpMarkerRe.FindAllStringSubmatch(c.GetBody(), -1) {
				if _, seen := fps[m[1]]; !seen {
					fps[m[1]] = c.GetHTMLURL()
				}
			}
		}
		if resp == nil || resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	return fps, nil
}

// PostReviewOptions carries the opt-in write-action toggles for PostReview. Both
// actions default OFF; with the zero value PostReview posts inline comments only
// (no suggestions, no approve).
type PostReviewOptions struct {
	Suggest       bool // emit native single-line suggested-changes when proven clean
	Approval      config.ApprovalPolicy
	Gate          string     // gate severity used by the caller to compute GateClean
	GateClean     bool       // caller-computed !engine.GateFailed(findings, Gate)
	ReviewedFiles int        // count of files actually reviewed; APPROVE requires >0
	FilterMode    FilterMode // inline-eligibility filter; empty = diff_context (default)
	// OpenFindings are every finding still open on the pull request, also those
	// this run did not repeat. Approval is decided on them.
	OpenFindings []engine.Finding
	// MinSeverity is the inline-posting floor: none|info|low|medium|high|critical.
	// Empty/"none" posts everything (current behavior); a real floor drops
	// below-threshold findings from INLINE only; they still reach the summary/SARIF.
	MinSeverity string
	// CategoryURLs maps a lowercased finding Category to a validated docs URL
	// (TRUSTED config only, never repo rules). When a finding's category matches,
	// commentBody renders it as a Markdown link; an empty/nil map = plain category.
	CategoryURLs map[string]string
	// RuleCitations maps a wire-validated rule stem to its citation (linkable repo
	// rule vs cite-only user/built-in). Built from the LOADED, fork-dropped rule set
	// in the wire layer; a finding citing a stem absent here is not grounded.
	RuleCitations map[string]RuleCitation
	// Format selects the presentation preset (see modes.go); empty = "full".
	// "minimal" drops the per-finding priority badge from the inline comment.
	Format string
	// SummaryURL points at the upserted summary issue comment. Approval bodies use
	// it for a short handoff link instead of duplicating the summary content.
	SummaryURL string
	// ActionsOut is where the fork-PR 403 fallback writes ::error:: workflow commands.
	// GitHub Actions parses workflow commands ONLY from the step's stdout, so this must
	// resolve to the same stream as the miucr.cli/v1 envelope (the command's stdout
	// writer, cmd.OutOrStdout()), not os.Stderr, where the commands would be ignored.
	// The fallback writes these commands DURING the run and the envelope is emitted
	// LAST, so on the rare fork-fallback path stdout carries the ::error:: lines
	// followed by the single-line JSON envelope; `tail -1 | jq` still parses it. nil
	// falls back to os.Stdout; only used under Actions.
	ActionsOut io.Writer
}

// PostReviewResult reports what PostReview did: inline comments posted, comments
// omitted by the cap, and the resolved review Event and reason.
type PostReviewResult struct {
	Posted      int
	Omitted     int
	Ranges      int // multi-line range comments emitted this run (subset of Posted)
	Suggestions int // native one-click suggestions emitted this run (subset of Posted)
	Event       string
	Reason      string
	// OmittedFindings are the capped (over-limit) findings NOT posted inline, in
	// the same severity order they were dropped, surfaced into the summary overflow
	// block so nothing is silently lost.
	OmittedFindings []engine.Finding
	// PostedFindings carries (fingerprint, path) for the inline comments in the
	// ACTUALLY-submitted review only; set after a successful submit, never on the
	// empty-guard / pre-submit path. The store records exactly these as posted.
	PostedFindings []PostedFinding
	// Fallback is the count of ::error:: workflow annotations emitted to stdout when
	// CreateReview 403'd under GitHub Actions (a fork PR without comment-write scope);
	// 0 on the normal path. When >0 the review did NOT hard-fail.
	Fallback int
}

// PostedFinding is the minimal (fingerprint, path) pair the store needs to track a
// posted finding; finding text never leaves the local process.
type PostedFinding struct {
	Fingerprint string
	Path        string
}

// PostReview filters findings to the diff hunks, skips any whose fingerprint is
// already posted, caps the result at maxInlineComments (highest severity first so a
// 422-triggering oversized review can't happen), then submits ONE review anchored to
// the head SHA with comfort-fade inline comments (Side=RIGHT/Line only, never
// Position). The Event is COMMENT unless opts.Approval and all approval
// predicates hold, in which case it is APPROVE.
// A failed APPROVE degrades to COMMENT on expected approval-only rejection:
// self_approve_forbidden, approve_rejected, or approve_forbidden.
// Other API failures surface as errors and never report a phantom approval.
// summaryFn is an optional review-body hook given the inline-omitted set. Production
// passes nil because the summary is the upserted issue comment; approval notes are
// added separately.
func PostReview(ctx stdctx.Context, client Client, info *PRInfo, findings []engine.Finding, diffs []diff.Diff, summaryFn func(omitted int, omittedFindings []engine.Finding) string, existingFPs map[string]bool, opts PostReviewOptions) (PostReviewResult, error) {
	newFileContent := make(map[string]string, len(diffs))
	for i := range diffs {
		if diffs[i].NewPath != "" {
			newFileContent[diffs[i].NewPath] = diffs[i].NewFileContent
		}
	}

	inHunk := MinSeverityFloor(inlineEligible(findings, diffs, opts.FilterMode), opts.MinSeverity)

	toPost := make([]engine.Finding, 0, len(inHunk))
	for _, f := range inHunk {
		if existingFPs[fingerprint(f)] {
			continue
		}
		toPost = append(toPost, f)
	}

	omitted := 0
	var omittedFindings []engine.Finding
	if len(toPost) > maxInlineComments {
		sort.SliceStable(toPost, func(i, j int) bool {
			return severityRank(toPost[i].Severity) < severityRank(toPost[j].Severity)
		})
		omitted = len(toPost) - maxInlineComments
		omittedFindings = append(omittedFindings, toPost[maxInlineComments:]...)
		toPost = toPost[:maxInlineComments]
	}

	summary := ""
	if summaryFn != nil {
		summary = summaryFn(omitted, omittedFindings)
	}

	hunkSets := hunkRightSets(diffs)
	comments := make([]*gh.DraftReviewComment, 0, len(toPost))
	submitted := make([]PostedFinding, 0, len(toPost))
	suggestions, ranges := 0, 0
	for _, f := range toPost {
		// Multi-line range ONLY when the anchored EndLine is past Line AND the whole
		// span is contiguous within one RIGHT-side hunk; otherwise single-line (the
		// GitHub 422 guard: start<line, same side, both in one hunk). This same proof
		// gates the native multi-line suggestion below: a multi-line ```suggestion may
		// be one-clicked only on a verified contiguous-one-hunk RIGHT range, else it
		// degrades to a plain fenced hint (a single-anchored multi-line suggestion
		// inserts instead of replaces: a broken patch the spec forbids).
		isRange := f.EndLine > f.Line && rangeInOneHunk(hunkSets, f.File, f.Line, f.EndLine)
		rendered, native := commentBody(info, f, newFileContent[f.File], opts, isRange)
		if native {
			suggestions++
		}
		fp := fingerprint(f)
		body := rendered + "\n\n" + threadReplyHint + "\n\n" + fpMarker(fp) + "\n" + botMarker
		c := &gh.DraftReviewComment{
			Path: gh.Ptr(f.File),
			Body: gh.Ptr(body),
			Side: gh.Ptr("RIGHT"),
			Line: gh.Ptr(f.Line),
		}
		if isRange {
			c.StartLine = gh.Ptr(f.Line)
			c.StartSide = gh.Ptr("RIGHT")
			c.Line = gh.Ptr(f.EndLine)
			ranges++
		}
		comments = append(comments, c)
		submitted = append(submitted, PostedFinding{Fingerprint: fp, Path: f.File})
	}

	event, reason, priorApproval := resolveApproveEvent(ctx, client, info, opts, append(slices.Clip(findings), opts.OpenFindings...))
	result := PostReviewResult{Posted: len(comments), Omitted: omitted, OmittedFindings: omittedFindings, Ranges: ranges, Suggestions: suggestions, Event: event, Reason: reason}
	if event == "APPROVE" && priorApproval && len(findings) == 0 {
		summary = ""
	}
	commentSummary := summary
	if note := approvalBody(opts.Approval, findings, opts.SummaryURL, priorApproval, info.HeadSHA); event == "APPROVE" && strings.TrimSpace(note) != "" {
		if strings.TrimSpace(summary) == "" {
			summary = note
		} else {
			summary += "\n\n" + note
		}
	}

	// Nothing to say AND not approving: don't create an empty review.
	if len(comments) == 0 && strings.TrimSpace(summary) == "" && event != "APPROVE" {
		result.Posted = 0
		return result, nil
	}

	req := &gh.PullRequestReviewRequest{
		CommitID: gh.Ptr(info.HeadSHA),
		Event:    gh.Ptr(event),
		Comments: comments,
	}
	if strings.TrimSpace(summary) != "" {
		req.Body = gh.Ptr(summary)
	}

	if _, err := client.CreateReview(ctx, info.Owner, info.Repo, info.Number, req); err != nil {
		// Fork-PR fallback: a 403 under GitHub Actions means the token lacks
		// comment-write scope (typical for fork PRs). Emit per-finding ::error::
		// workflow annotations to stdout instead of hard-failing.
		if is403(err) && inGitHubActions() {
			out := opts.ActionsOut
			if out == nil {
				out = os.Stdout
			}
			result.Fallback = emitWorkflowAnnotations(out, toPost)
			if event == "APPROVE" {
				result.Reason = approveReasonForbidden
				slog.Warn("approval rejected; degrading to comment", "reason", result.Reason)
			}
			result.Posted, result.Event, result.PostedFindings = 0, "COMMENT", nil
			return result, nil
		}
		if event != "APPROVE" {
			return PostReviewResult{Omitted: omitted, Event: "COMMENT"}, mapWriteError("github.create_review_failed", "creating review", err)
		}
		// APPROVE failed. Expected approval-only rejection degrades to COMMENT,
		// never a run failure. A non-expected error surfaces and never claims a
		// phantom approval (returned Event stays COMMENT).
		switch {
		case isSelfApprove422(err):
			result.Event, result.Reason = "COMMENT", approveReasonSelfForbidden
		case is422(err):
			result.Event, result.Reason = "COMMENT", approveReasonRejected
		case is403(err) || is401(err):
			result.Event, result.Reason = "COMMENT", approveReasonForbidden
		default:
			return PostReviewResult{Omitted: omitted, Event: "COMMENT"}, mapWriteError("github.create_review_failed", "creating review", err)
		}
		slog.Warn("approval rejected; degrading to comment", "reason", result.Reason)
		summary = commentSummary
		// Re-apply the empty-review guard once the event is COMMENT: don't submit a
		// review with no inline comments and no body: GitHub 422s an empty COMMENT.
		if len(comments) == 0 && strings.TrimSpace(summary) == "" {
			result.Posted = 0
			return result, nil
		}
		req.Event = gh.Ptr("COMMENT")
		if strings.TrimSpace(summary) == "" {
			req.Body = nil
		} else {
			req.Body = gh.Ptr(summary)
		}
		if _, rerr := client.CreateReview(ctx, info.Owner, info.Repo, info.Number, req); rerr != nil {
			return PostReviewResult{Omitted: omitted, Event: "COMMENT"}, mapWriteError("github.create_review_failed", "creating review", rerr)
		}
		result.PostedFindings = submitted
		return result, nil
	}
	result.PostedFindings = submitted
	return result, nil
}

// resolveApproveEvent runs the approval idempotency + head-race guards, then
// resolveEvent. It performs no writes; it returns the Event/reason PostReview
// submits. Any read error degrades to COMMENT (never an error) so a precondition
// check can't fail a run; the self-approve 422 is handled reactively in PostReview.
func resolveApproveEvent(ctx stdctx.Context, client Client, info *PRInfo, opts PostReviewOptions, findings []engine.Finding) (event, reason string, priorApproval bool) {
	if normalizeApprovalPolicy(opts.Approval).Mode == "" {
		return "COMMENT", approveReasonNotRequested, false
	}

	// Idempotency guard. If the dedupe read itself fails we can't confirm there
	// isn't already an APPROVE: degrade rather than risk a duplicate APPROVE.
	approvalState, err := approvalReviews(ctx, client, info)
	if err != nil {
		return "COMMENT", approveReasonIdempotencyUnverified, false
	}
	if approvalState.current {
		return "COMMENT", approveReasonAlreadyDone, false
	}

	event, reason = resolveEvent(opts, *info, opts.GateClean, findings, opts.ReviewedFiles, true)
	if event != "APPROVE" {
		return event, reason, approvalState.prior
	}
	if reason = approvalReadiness(ctx, client, info); reason != approveReasonApproved {
		return "COMMENT", reason, approvalState.prior
	}
	return event, reason, approvalState.prior
}

// isSelfApprove422 reports whether err is a GitHub 422 specifically from approving
// one's own PR (the bot PAT identity == the PR author). Matched reactively at the
// CreateReview call; there is no proactive bot-identity lookup. It inspects the
// error message (top-level and nested errors[]) so unrelated 422s (stale head,
// branch protection, invalid line) are NOT misclassified as self-approve.
func isSelfApprove422(err error) bool {
	var er *gh.ErrorResponse
	if !errors.As(err, &er) || er.Response == nil || er.Response.StatusCode != 422 {
		return false
	}
	msg := strings.ToLower(er.Message)
	for _, e := range er.Errors {
		msg += " " + strings.ToLower(e.Message)
	}
	return strings.Contains(msg, "own pull request")
}

// is422 reports whether err is any GitHub 422 (Unprocessable Entity).
func is422(err error) bool {
	var er *gh.ErrorResponse
	return errors.As(err, &er) && er.Response != nil && er.Response.StatusCode == 422
}

// is403 reports whether err is a GitHub 403 (Forbidden): typically a fork PR
// whose Actions token lacks the write scope to post review comments.
func is403(err error) bool {
	var er *gh.ErrorResponse
	return errors.As(err, &er) && er.Response != nil && er.Response.StatusCode == 403
}

func is401(err error) bool {
	var er *gh.ErrorResponse
	return errors.As(err, &er) && er.Response != nil && er.Response.StatusCode == 401
}

// inGitHubActions reports whether we're running inside a GitHub Actions runner.
func inGitHubActions() bool { return os.Getenv("GITHUB_ACTIONS") == "true" }

// maxWorkflowAnnotations caps the ::error:: workflow commands emitted on the fork
// fallback so a large finding set can't flood the Actions log.
const maxWorkflowAnnotations = 50

// emitWorkflowAnnotations writes per-finding `::error file=...,line=...,endLine=...::message`
// workflow commands to w (stdout under Actions; the runner only parses commands
// from stdout, never stderr), capped, so a fork PR that 403s on comment writes still
// surfaces findings as Actions annotations instead of hard-failing. The file path is
// property-escaped and the message is data-escaped (finding text only, never a
// token), so a path or rationale carrying ':'/','/newline can't break the command
// boundary or inject a fake annotation. A finding with Line<=0 (file-level/drift,
// not line-anchorable) emits a file-level annotation (no line/endLine), which the
// workflow-command grammar allows. Returns the count emitted.
func emitWorkflowAnnotations(w io.Writer, findings []engine.Finding) int {
	n := 0
	for _, f := range findings {
		if n >= maxWorkflowAnnotations {
			break
		}
		file := escapeWorkflowProperty(f.File)
		msg := escapeWorkflowMessage(f.Rationale)
		if f.Line <= 0 {
			fmt.Fprintf(w, "::error file=%s::%s\n", file, msg)
			n++
			continue
		}
		end := f.EndLine
		if end < f.Line {
			end = f.Line
		}
		fmt.Fprintf(w, "::error file=%s,line=%d,endLine=%d::%s\n", file, f.Line, end, msg)
		n++
	}
	return n
}

// escapeWorkflowMessage escapes the chars GitHub uses to delimit a workflow command's
// message/data segment (mirrors @actions/core escapeData): a multi-line rationale
// can't break the ::error:: command.
func escapeWorkflowMessage(s string) string {
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	return r.Replace(strings.TrimSpace(s))
}

// escapeWorkflowProperty escapes a workflow command property value (mirrors
// @actions/core escapeProperty): the data escapes PLUS ':' and ',', which delimit
// properties, so a file path containing a colon/comma/newline can't terminate the
// `file=` property early or inject another `::error::` annotation.
func escapeWorkflowProperty(s string) string {
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
	return r.Replace(s)
}

// commentBody renders one inline comment and reports whether it emitted a native
// one-click ```suggestion fence. The fence is emitted ONLY when opts.Suggest AND
// isCleanReplacement proves a safe replacement (a verbatim single-line replacement,
// or a multi-line wrap/guard on a QuotedCode-proven single-line anchor) of the raw
// new-file line AND the severity meets the floor; otherwise (and whenever there's a patch
// but the gate isn't met) the patch is shown as a plain fenced hint, never a
// one-click suggestion. This is also the fix for the latent M2 bug where a
// ```suggestion fence was emitted unconditionally, one-click-applying an
// unverified, possibly multi-line patch. Returning the native flag lets PostReview
// count suggestions from this single render pass (no second isCleanReplacement /
// file split per finding).
//
// isRange MUST be the caller's rangeInOneHunk(Line,EndLine) proof: a native
// multi-line suggestion (EndLine>Line) is emitted ONLY when isRange is true, so a
// span that fell back to a single-line comment never carries a one-click multi-line
// fence (which GitHub would INSERT, not replace: a broken unverified patch). A
// single-line finding (EndLine<=Line) ignores isRange.
func commentBody(info *PRInfo, f engine.Finding, newFileContent string, opts PostReviewOptions, isRange bool) (string, bool) {
	var b strings.Builder
	cite := ruleCitation(info, f.Rule, opts.RuleCitations)
	cat := ""
	if f.Category != "" {
		cat = categoryMarkdown(f.Category, opts.CategoryURLs)
	}
	switch {
	case presentationFor(opts.Format).PriorityBadge:
		badge := priorityBadge(f.Severity)
		if cat != "" {
			fmt.Fprintf(&b, "%s · %s%s\n\n", badge, cat, cite)
		} else {
			fmt.Fprintf(&b, "%s%s\n\n", badge, cite)
		}
	case cat != "":
		fmt.Fprintf(&b, "%s%s\n\n", cat, cite)
	case strings.TrimSpace(cite) != "":
		fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(cite))
	}
	if t := mdInline(f.Title); t != "" {
		fmt.Fprintf(&b, "**%s**\n\n", t)
	}
	b.WriteString(linkifyRepoPaths(info, mdProse(f.Rationale), f.File))

	patch := cleanSuggestedPatch(f.SuggestedPatch)
	if strings.TrimSpace(patch) == "" {
		return b.String(), false
	}

	// A multi-line replacement is one-clickable only on a proven on-diff range; a
	// single-anchored multi-line suggestion would insert lines, not replace the span.
	multiLine := f.EndLine > f.Line
	if opts.Suggest && meetsSuggestionFloor(f.Severity) && (!multiLine || isRange) {
		if sug, ok := isCleanReplacement(f, newFileContent); ok {
			fmt.Fprintf(&b, "\n\n%ssuggestion\n%s\n%s", fenceFor(sug), sug, fenceFor(sug))
			return b.String(), true
		}
	}

	fmt.Fprintf(&b, "\n\n%s\n%s\n%s", fenceFor(patch), patch, fenceFor(patch))
	return b.String(), false
}

// repoPathSpan matches one backtick span. linkifyRepoPaths only rewrites spans
// that are a repo-relative file path.
var repoPathSpan = regexp.MustCompile("`([^`\n]+)`")

// linkifyRepoPaths turns a backtick-wrapped path into a short blob link when
// that path is a file on this pull request. Other spans stay as code.
func linkifyRepoPaths(info *PRInfo, prose, findingFile string) string {
	if info == nil || info.HTMLBase == "" || info.HeadSHA == "" || prose == "" {
		return prose
	}
	matches := repoPathSpan.FindAllStringIndex(prose, -1)
	if len(matches) == 0 {
		return prose
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		if (start > 0 && prose[start-1] == '`') || (end < len(prose) && prose[end] == '`') {
			continue
		}
		path, line, ok := repoPathFromSpan(prose[start+1 : end-1])
		repl := prose[start:end]
		if ok && knownRepoFile(info, findingFile, path) {
			if u := blobURL(info, path, line, 0); u != "" {
				repl = fmt.Sprintf("[`%s`](<%s>)", shortPathLabel(path, line), u)
			}
		}
		b.WriteString(prose[last:start])
		b.WriteString(repl)
		last = end
	}
	b.WriteString(prose[last:])
	return b.String()
}

func knownRepoFile(info *PRInfo, findingFile, path string) bool {
	if path == "" || strings.Contains(path, "~") {
		return false
	}
	if info != nil && info.LinkFiles != nil {
		for _, f := range info.LinkFiles {
			if f == path {
				return true
			}
		}
		return false
	}
	if findingFile != "" && path == findingFile {
		return true
	}
	if info == nil {
		return false
	}
	for _, f := range info.Files {
		if f == path {
			return true
		}
	}
	return false
}

func repoPathFromSpan(inner string) (string, int, bool) {
	inner = strings.TrimSpace(inner)
	if inner == "" || strings.ContainsAny(inner, " \t()[]<>~") || strings.Contains(inner, "://") || strings.Contains(inner, "..") {
		return "", 0, false
	}
	path := inner
	line := 0
	if i := strings.LastIndex(path, ":"); i > 0 {
		n, err := strconv.Atoi(path[i+1:])
		if err == nil && n > 0 {
			path = path[:i]
			line = n
		}
	}
	if !strings.Contains(path, "/") || strings.HasPrefix(path, "/") || strings.Contains(path, ":") {
		return "", 0, false
	}
	base := pathBase(path)
	if base == "" || !strings.Contains(base, ".") {
		return "", 0, false
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", 0, false
		}
	}
	return path, line, true
}

// fenceFor grows a code fence past any backtick run in s so an embedded ``` can't
// terminate the block early.
func fenceFor(s string) string {
	fence := "```"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	return fence
}

// UpsertAction reports what UpsertSummaryComment did to the single summary issue
// comment: created a new one, edited the existing one in place, degraded on a fork
// 403, or did nothing (empty body guard).
type UpsertAction string

const (
	UpsertNone         UpsertAction = "none"
	UpsertCreated      UpsertAction = "created"
	UpsertEdited       UpsertAction = "edited"
	UpsertForkFallback UpsertAction = "fork_fallback"
)

// ReactEyes acknowledges a PR review request on the PR's issue timeline.
func ReactEyes(ctx stdctx.Context, client Client, info *PRInfo) error {
	if info == nil || info.Number <= 0 {
		return nil
	}
	if _, err := client.CreateIssueReaction(ctx, info.Owner, info.Repo, info.Number, "eyes"); err != nil {
		return mapWriteError("github.react_failed", "reacting to PR", err)
	}
	return nil
}

// UpsertSummaryComment posts the rendered summary as ONE issue comment, upserted
// across re-runs: list issue comments, find the lowest-id body carrying
// ReviewMarker written by the authenticated user, EditIssueComment it in place;
// else CreateIssueComment. A copied marker from anyone else is ignored, matching
// the deferred-approval retry. Editing the lowest-id owned comment is deterministic
// and dedupes accidental race-created duplicates (later duplicates are ignored, so
// the system reconverges to one). On a
// fork-PR 403 under Actions (token lacks comment-write scope) it degrades to
// fork_fallback (no hard fail), mirroring PostReview's inline 403 path. An empty
// body is a no-op (UpsertNone). The marker lives on the ISSUE COMMENT here, distinct
// from review bodies (ListReviews), so there is no cross-match with any historical
// review bodies.
func UpsertSummaryComment(ctx stdctx.Context, client Client, info *PRInfo, body string) (UpsertAction, string, error) {
	if strings.TrimSpace(body) == "" {
		return UpsertNone, "", nil
	}

	targetID, targetURL, _, err := findSummaryCommentBody(ctx, client, info)
	if err != nil {
		return UpsertNone, "", err
	}
	if targetID != 0 {
		edited, err := client.EditIssueComment(ctx, info.Owner, info.Repo, targetID, &gh.IssueComment{Body: gh.Ptr(body)})
		if err != nil {
			if is403(err) && inGitHubActions() {
				return UpsertForkFallback, "", nil
			}
			return UpsertNone, "", mapWriteError("github.upsert_summary_failed", "editing summary comment", err)
		}
		if edited.GetHTMLURL() != "" {
			targetURL = edited.GetHTMLURL()
		}
		return UpsertEdited, summaryCommentURL(info, targetID, targetURL), nil
	}
	return createSummaryComment(ctx, client, info, body)
}

func UpsertSummaryStatus(ctx stdctx.Context, client Client, info *PRInfo, status, fallbackBody string) (UpsertAction, string, error) {
	if strings.TrimSpace(status) == "" {
		return UpsertNone, "", nil
	}
	targetID, targetURL, current, err := findSummaryCommentBody(ctx, client, info)
	if err != nil {
		return UpsertNone, "", err
	}
	if targetID == 0 {
		return createSummaryComment(ctx, client, info, fallbackBody)
	}
	body := withSummaryStatus(current, status)
	if body == current {
		return UpsertNone, summaryCommentURL(info, targetID, targetURL), nil
	}
	edited, err := client.EditIssueComment(ctx, info.Owner, info.Repo, targetID, &gh.IssueComment{Body: gh.Ptr(body)})
	if err != nil {
		if is403(err) && inGitHubActions() {
			return UpsertForkFallback, "", nil
		}
		return UpsertNone, "", mapWriteError("github.upsert_summary_failed", "editing summary status", err)
	}
	if edited.GetHTMLURL() != "" {
		targetURL = edited.GetHTMLURL()
	}
	return UpsertEdited, summaryCommentURL(info, targetID, targetURL), nil
}

// ExistingSummaryBody is the current summary comment body, or "" when none exists.
func ExistingSummaryBody(ctx stdctx.Context, client Client, info *PRInfo) (string, error) {
	_, _, body, err := findSummaryCommentBody(ctx, client, info)
	return body, err
}

func findSummaryCommentBody(ctx stdctx.Context, client Client, info *PRInfo) (int64, string, string, error) {
	login, err := currentLogin(ctx, client)
	if err != nil {
		return 0, "", "", mapWriteError("github.upsert_summary_failed", "resolving comment author", err)
	}
	id, url, body, err := lowestMarkedComment(ctx, client, info, login)
	if err != nil {
		return 0, "", "", mapWriteError("github.upsert_summary_failed", "listing issue comments", err)
	}
	return id, url, body, nil
}

func createSummaryComment(ctx stdctx.Context, client Client, info *PRInfo, body string) (UpsertAction, string, error) {
	created, err := client.CreateIssueComment(ctx, info.Owner, info.Repo, info.Number, &gh.IssueComment{Body: gh.Ptr(body)})
	if err != nil {
		if is403(err) && inGitHubActions() {
			return UpsertForkFallback, "", nil
		}
		return UpsertNone, "", mapWriteError("github.upsert_summary_failed", "creating summary comment", err)
	}
	return UpsertCreated, summaryCommentURL(info, created.GetID(), created.GetHTMLURL()), nil
}

func summaryCommentURL(info *PRInfo, id int64, got string) string {
	if strings.TrimSpace(got) != "" {
		return got
	}
	if info == nil || info.HTMLBase == "" || id <= 0 {
		return ""
	}
	return fmt.Sprintf("%s/pull/%d#issuecomment-%d", strings.TrimRight(info.HTMLBase, "/"), info.Number, id)
}

// mapWriteError classifies a GitHub write-path failure with the same ghAPIError
// rules as FetchPR (rate-limit / 5xx / net / unexpected EOF).
func mapWriteError(code, stage string, err error) error {
	return ghAPIError(code, stage, err)
}
