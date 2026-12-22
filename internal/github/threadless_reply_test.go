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

const threadlessHead = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

var (
	cleanupFinding  = engine.Finding{File: "tools/deploy.py", Line: 265, Severity: "medium", Category: "bug", Title: "Cleanup failure skips staged file restoration", QuotedCode: "remove(staged)"}
	durationFinding = engine.Finding{File: "tools/render.py", Line: 484, Severity: "medium", Category: "reliability", Title: "Migration duration exceeds the requester timeout", QuotedCode: "minutes = deadline"}
)

func threadlessFixture(t *testing.T, patches map[string]string) (*PRInfo, *replyClient, string, string) {
	t.Helper()
	resetReplyPosts()
	t.Cleanup(resetReplyPosts)
	now := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1, BaseBranch: "main", HeadSHA: threadlessHead, HTMLBase: "https://github.com/acme/app", ReviewCount: 1, AuthorAssociation: "MEMBER", AuthorLogin: "dev"}
	findings := []engine.Finding{cleanupFinding, durationFinding}
	body := RenderSummaryFull(info, findings, nil, 0, nil, nil, SummaryOptions{
		Ledger:    MergeLedger(nil, findings, threadlessHead, map[string]bool{cleanupFinding.File: true, durationFinding.File: true}, now),
		Published: true,
	})
	client := &replyClient{
		recordClient: recordClient{
			login:      "reviewer",
			headSHA:    threadlessHead,
			issueStore: []*gh.IssueComment{{ID: gh.Ptr(int64(7)), User: &gh.User{Login: gh.Ptr("reviewer")}, Body: gh.Ptr(body)}},
		},
		shas:    []string{"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		patches: patches,
	}
	return info, client, Fingerprint(cleanupFinding), Fingerprint(durationFinding)
}

var threadlessAnswerID int64 = 20

func threadlessAnswer(t *testing.T, info *PRInfo, client *replyClient, body string, judge ThreadReplyJudge) ThreadReplyResult {
	t.Helper()
	threadlessAnswerID++
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: threadlessAnswerID, Body: body, UserLogin: "dev", AuthorAssociation: "MEMBER", Kind: "issue_comment",
	}, judge, config.ApprovalPolicy{Mode: "clean"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func ledgerEntry(t *testing.T, ledger []LedgerEntry, fp string) LedgerEntry {
	t.Helper()
	for _, e := range ledger {
		if e.FP == fp {
			return e
		}
	}
	t.Fatalf("missing %s", fp)
	return LedgerEntry{}
}

func TestAPastedTitleStillNamesTheFinding(t *testing.T) {
	title := "Ask @someone about the cleanup failure"
	entry := LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: "tools/deploy.py", Line: 4, Title: title, Status: statusOpen}
	pasted := mdInline(title)
	if !strings.Contains(pasted, "@\u200b") {
		t.Fatalf("rendered title has no mention mark: %q", pasted)
	}
	if !replyNamesFinding(pasted, entry, true) {
		t.Fatal("a copy of the rendered title did not name the finding")
	}
}

func TestClarificationSaysAPullRequestCommentNamesFindings(t *testing.T) {
	info, client, _, _ := threadlessFixture(t, nil)
	res := threadlessAnswer(t, info, client, "Fixed in bbbbbbb: typo", nil)
	if res.Reason != "clarification" {
		t.Fatalf("result = %+v", res)
	}
	var posted string
	for _, c := range client.issueStore {
		if strings.Contains(c.GetBody(), "miu-cr-reply:") {
			posted = c.GetBody()
		}
	}
	if !strings.Contains(posted, "A pull request comment answers the findings it names.") {
		t.Fatalf("clarify = %s", posted)
	}
	if strings.Contains(posted, "only when one finding is still open") {
		t.Fatalf("stale clarify = %s", posted)
	}
}

func TestAPullRequestCommentNamesAThreadlessFindingByTitleOrNoticeLabel(t *testing.T) {
	cleanup := LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: cleanupFinding.File, Line: 265, Title: cleanupFinding.Title, Status: statusOpen}
	duration := LedgerEntry{FP: "bbbbbbbbbbbbbbbb", Path: durationFinding.File, Line: 484, Title: durationFinding.Title, Status: statusOpen}
	ledger := []LedgerEntry{cleanup, duration}
	for body, want := range map[string]string{
		"Fixed in bbbbbbb: Cleanup failure skips staged file restoration":           cleanup.Path,
		"Fixed in bbbbbbb: cleanup FAILURE skips staged file restoration, put back": cleanup.Path,
		"Fixed in bbbbbbb: deploy.py:265 puts back first":                           cleanup.Path,
		"Not applicable: render.py:484, the requester adds the migration wait":      duration.Path,
	} {
		targets, clarify := selectIssueReplyTargets(body, nil, nil, ledger)
		if clarify || len(targets) != 1 || targets[0].Entry.Path != want {
			t.Errorf("%q: targets=%+v clarify=%v", body, targets, clarify)
		}
	}
	both := "Fixed in bbbbbbb: Cleanup failure skips staged file restoration, and Migration duration exceeds the requester timeout"
	if targets, _ := selectIssueReplyTargets(both, nil, nil, ledger); len(targets) != 2 {
		t.Errorf("one comment answers both findings it names: %+v", targets)
	}
}

func TestACommentNamingAHandledFindingDoesNotFallBackToTheLoneOpenOne(t *testing.T) {
	ledger := []LedgerEntry{
		{FP: "aaaaaaaaaaaaaaaa", Path: "tools/releases.py", Line: 678, Title: "Clear recovered migration failures between polls", Status: statusResolved},
		{FP: "bbbbbbbbbbbbbbbb", Path: "tools/deploy.yml", Line: 72, Title: "Job timeout truncates supported migration waits", Status: statusOpen},
	}
	targets, clarify := selectIssueReplyTargets("Deferred: Clear recovered migration failures between polls, error text only", nil, nil, ledger)
	if clarify || len(targets) != 1 || targets[0].Entry.Path != "tools/releases.py" {
		t.Fatalf("the comment answers the finding it names, already handled: targets=%+v clarify=%v", targets, clarify)
	}
	if targets, _ := selectIssueReplyTargets("Deferred: tracked in #42", nil, nil, ledger); len(targets) != 1 || targets[0].Entry.Path != "tools/deploy.yml" {
		t.Fatalf("a comment naming no finding still answers the lone open one: %+v", targets)
	}
	handledNested := []LedgerEntry{
		{FP: "aaaaaaaaaaaaaaaa", Path: "a/deploy.py", Line: 9, Title: "Resolved nested finding", Status: statusResolved},
		{FP: "bbbbbbbbbbbbbbbb", Path: "b/other.py", Line: 3, Title: "Open finding elsewhere", Status: statusOpen},
	}
	if targets, _ := selectIssueReplyTargets("Fixed in bbbbbbb: deploy.py:9", nil, nil, handledNested); len(targets) != 1 || targets[0].Entry.Path != "a/deploy.py" {
		t.Fatalf("the notice label the author read names the handled finding: %+v", targets)
	}
	handledRoot := []LedgerEntry{
		{FP: "aaaaaaaaaaaaaaaa", Path: "README.md", Line: 9, Title: "Resolved root finding", Status: statusDeferred},
		{FP: "bbbbbbbbbbbbbbbb", Path: "b/other.py", Line: 3, Title: "Open finding elsewhere", Status: statusOpen},
	}
	if targets, _ := selectIssueReplyTargets("Fixed in bbbbbbb: README.md:9", nil, nil, handledRoot); len(targets) != 1 || targets[0].Entry.Path != "README.md" {
		t.Fatalf("a handled root file is named by its path: %+v", targets)
	}
	shared := []LedgerEntry{
		{FP: "aaaaaaaaaaaaaaaa", Path: "a/deploy.py", Line: 9, Title: "Resolved nested finding", Status: statusResolved},
		{FP: "bbbbbbbbbbbbbbbb", Path: "b/deploy.py", Line: 9, Title: "Open nested finding", Status: statusOpen},
	}
	if targets, clarify := selectIssueReplyTargets("Fixed in bbbbbbb: deploy.py:9", nil, nil, shared); !clarify || len(targets) != 0 {
		t.Fatalf("a label shared by a handled and an open finding names neither and asks: targets=%+v clarify=%v", targets, clarify)
	}
	if targets, _ := selectIssueReplyTargets("Fixed in bbbbbbb: b/deploy.py:9", nil, nil, shared); len(targets) != 1 || targets[0].Entry.Path != "b/deploy.py" {
		t.Fatalf("the nested full path still names its finding: %+v", targets)
	}
	allHandled := []LedgerEntry{
		{FP: "aaaaaaaaaaaaaaaa", Path: "a/deploy.py", Line: 9, Title: "First resolved finding", Status: statusResolved},
		{FP: "bbbbbbbbbbbbbbbb", Path: "b/deploy.py", Line: 9, Title: "Second resolved finding", Status: statusResolved},
	}
	if targets, clarify := selectIssueReplyTargets("Fixed in bbbbbbb: deploy.py:9", nil, nil, allHandled); clarify || len(targets) != 2 {
		t.Fatalf("with nothing open a shared label asks nothing; every finding is already handled: targets=%+v clarify=%v", targets, clarify)
	}
}

func TestAShortLabelTwoFindingsShareOrAShortTitleDoesNotNameAFinding(t *testing.T) {
	twins := []LedgerEntry{
		{FP: "aaaaaaaaaaaaaaaa", Path: "a/deploy.py", Line: 9, Title: "First of two", Status: statusOpen},
		{FP: "bbbbbbbbbbbbbbbb", Path: "b/deploy.py", Line: 9, Title: "Second of two", Status: statusOpen},
	}
	if targets, clarify := selectIssueReplyTargets("Fixed in bbbbbbb: deploy.py:9", nil, nil, twins); !clarify || len(targets) != 0 {
		t.Fatalf("an ambiguous file:line must ask which finding: targets=%+v clarify=%v", targets, clarify)
	}
	rootAndNested := []LedgerEntry{
		{FP: "aaaaaaaaaaaaaaaa", Path: "README.md", Line: 9, Title: "Root readme finding", Status: statusOpen},
		{FP: "bbbbbbbbbbbbbbbb", Path: "docs/README.md", Line: 9, Title: "Docs readme finding", Status: statusOpen},
	}
	if targets, clarify := selectIssueReplyTargets("Fixed in bbbbbbb: README.md:9", nil, nil, rootAndNested); !clarify || len(targets) != 0 {
		t.Fatalf("a root file's label shared with a nested one must ask which finding: targets=%+v clarify=%v", targets, clarify)
	}
	if targets, _ := selectIssueReplyTargets("Fixed in bbbbbbb: docs/README.md:9", nil, nil, rootAndNested); len(targets) != 1 || targets[0].Entry.Path != "docs/README.md" {
		t.Fatalf("the full nested path still names its finding: %+v", targets)
	}
	if targets, _ := selectIssueReplyTargets("Fixed in bbbbbbb: aaaaaaaaaaaaaaaa", nil, nil, rootAndNested); len(targets) != 1 || targets[0].Entry.Path != "README.md" {
		t.Fatalf("the fingerprint still names the root finding: %+v", targets)
	}
	short := []LedgerEntry{
		{FP: "aaaaaaaaaaaaaaaa", Path: "a.go", Line: 1, Title: "Typo", Status: statusOpen},
		{FP: "bbbbbbbbbbbbbbbb", Path: "b.go", Line: 2, Title: "Unused import", Status: statusOpen},
	}
	if _, clarify := selectIssueReplyTargets("Fixed in bbbbbbb: typo", nil, nil, short); !clarify {
		t.Fatal("a title shorter than the match minimum must not name a finding")
	}
}

func TestAThreadlessFindingAnsweredAtPullRequestLevelIsAcceptedWhenTheCommitFixesIt(t *testing.T) {
	info, client, cleanupFP, durationFP := threadlessFixture(t, map[string]string{
		cleanupFinding.File: "@@ -260,8 +260,8 @@\n-remove(staged)\n+put_back()\n",
	})
	judge := &recordingJudge{fakeJudge: fakeJudge{accept: true}}
	res := threadlessAnswer(t, info, client, "Fixed in bbbbbbb: Cleanup failure skips staged file restoration", judge)
	if res.Accepted != 1 || res.Rejected != 0 || len(judge.inputs) != 1 || !judge.inputs[0].FileInCommit {
		t.Fatalf("result=%+v judge=%+v", res, judge.inputs)
	}
	ledger := ParseLedger(client.editedBody)
	if ledgerEntry(t, ledger, cleanupFP).Status != statusResolved || ledgerEntry(t, ledger, durationFP).Status != statusOpen {
		t.Fatalf("only the named finding resolves: %+v", ledger)
	}
}

const (
	notApplicableAnswer = "Not applicable: Cleanup failure skips staged file restoration. The caller removes the staged files after the deploy, so skipping the restore here is intended."
	deferredAnswer      = "Deferred: Migration duration exceeds the requester timeout, tracked in #42 as its own small change after this one."
)

func TestOneCommentAnswersEachFindingWithTheKeywordWrittenForIt(t *testing.T) {
	info, client, cleanupFP, durationFP := threadlessFixture(t, nil)
	judge := &recordingJudge{fakeJudge: fakeJudge{accept: true}}
	body := notApplicableAnswer + "\n\n" + deferredAnswer
	res := threadlessAnswer(t, info, client, body, judge)
	ledger := ParseLedger(client.editedBody)
	cleanup, duration := ledgerEntry(t, ledger, cleanupFP), ledgerEntry(t, ledger, durationFP)
	if cleanup.Status != statusResolved || cleanup.ResKind != resolutionNotApplicable {
		t.Fatalf("the not applicable answer was recorded as %+v", cleanup)
	}
	if duration.Status != statusDeferred || duration.ResKind != resolutionDeferral || !strings.Contains(duration.Note, "#42") {
		t.Fatalf("the deferral was recorded as %+v", duration)
	}
	if res.Accepted != 2 || len(judge.inputs) != 2 {
		t.Fatalf("result=%+v judge inputs=%d", res, len(judge.inputs))
	}
	intents := map[string]ReplyIntent{}
	for _, in := range judge.inputs {
		intents[in.Title] = in.Intent
	}
	if intents[cleanupFinding.Title] != ReplyNotApplicable || intents[durationFinding.Title] != ReplyDefer {
		t.Fatalf("the judge was asked the wrong question: %v", intents)
	}
	var posted []string
	for _, c := range client.issueStore {
		if strings.Contains(c.GetBody(), "miu-cr-reply:") {
			posted = append(posted, c.GetBody())
		}
	}
	if len(posted) != 1 || !strings.Contains(posted[0], "Not applicable for") || !strings.Contains(posted[0], "Deferral accepted for") {
		t.Fatalf("the reply must say what each answer was: %q", posted)
	}
}

func TestParsedForTargetsLeavesASingleAnswerAlone(t *testing.T) {
	cleanup := LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: cleanupFinding.File, Line: 265, Title: cleanupFinding.Title, Status: statusOpen}
	duration := LedgerEntry{FP: "bbbbbbbbbbbbbbbb", Path: durationFinding.File, Line: 484, Title: durationFinding.Title, Status: statusOpen}
	ledger := []LedgerEntry{cleanup, duration}
	targets := []replyTarget{{Index: 0, Entry: cleanup}, {Index: 1, Entry: duration}}
	body := "Deferred: Cleanup failure skips staged file restoration and Migration duration exceeds the requester timeout, tracked in #42 as its own change"
	whole := ParseThreadReply(body)
	for i, got := range parsedForTargets(body, whole, targets, ledger) {
		if got != whole {
			t.Errorf("target %d: %+v, want the whole answer %+v", i, got, whole)
		}
	}
	for _, got := range parsedForTargets("anything\nDeferred: tracked in #42", ParsedReply{}, targets, ledger) {
		if got.Intent != "" {
			t.Errorf("an unreadable reply was split: %+v", got)
		}
	}
}

func TestAPartThatOnlyMentionsAFindingDoesNotTakeItFromThePartAboutIt(t *testing.T) {
	cleanup := LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: cleanupFinding.File, Line: 265, Title: cleanupFinding.Title, Status: statusOpen}
	duration := LedgerEntry{FP: "bbbbbbbbbbbbbbbb", Path: durationFinding.File, Line: 484, Title: durationFinding.Title, Status: statusOpen}
	ledger := []LedgerEntry{cleanup, duration}
	targets := []replyTarget{{Index: 0, Entry: cleanup}, {Index: 1, Entry: duration}}
	mention := "Deferred: " + durationFinding.Title + ", tracked in #42; same cause as " + cleanupFinding.Title + "."
	own := "Not applicable: " + cleanupFinding.Title + ". The caller removes the staged files after the deploy, so skipping the restore here is intended."
	for name, body := range map[string]string{"mention first": mention + "\n" + own, "mention last": own + "\n" + mention} {
		got := parsedForTargets(body, ParseThreadReply(body), targets, ledger)
		if got[0].Intent != ReplyNotApplicable || got[1].Intent != ReplyDefer {
			t.Errorf("%s: cleanup=%+v duration=%+v", name, got[0], got[1])
		}
	}
}

func TestWhenEachAnswerMentionsTheOtherFindingTheOneItOpensWithWins(t *testing.T) {
	cleanup := LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: cleanupFinding.File, Line: 265, Title: cleanupFinding.Title, Status: statusOpen}
	duration := LedgerEntry{FP: "bbbbbbbbbbbbbbbb", Path: durationFinding.File, Line: 484, Title: durationFinding.Title, Status: statusOpen}
	ledger := []LedgerEntry{cleanup, duration}
	targets := []replyTarget{{Index: 0, Entry: cleanup}, {Index: 1, Entry: duration}}
	own := "Not applicable: " + cleanupFinding.Title + ", like " + durationFinding.Title + ". The caller removes the staged files after the deploy, so skipping the restore here is intended."
	deferred := "Deferred: " + durationFinding.Title + ", tracked in #42, like " + cleanupFinding.Title + "."
	for name, body := range map[string]string{"not applicable first": own + "\n" + deferred, "deferred first": deferred + "\n" + own} {
		got := parsedForTargets(body, ParseThreadReply(body), targets, ledger)
		if got[0].Intent != ReplyNotApplicable || got[1].Intent != ReplyDefer {
			t.Errorf("%s: cleanup=%+v duration=%+v", name, got[0], got[1])
		}
	}
}

func TestAnAnswerThatNamesOnlyThisFindingBeatsOneThatOpensWithIt(t *testing.T) {
	cleanup := LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: cleanupFinding.File, Line: 265, Title: cleanupFinding.Title, Status: statusOpen}
	duration := LedgerEntry{FP: "bbbbbbbbbbbbbbbb", Path: durationFinding.File, Line: 484, Title: durationFinding.Title, Status: statusOpen}
	ledger := []LedgerEntry{cleanup, duration}
	targets := []replyTarget{{Index: 0, Entry: cleanup}, {Index: 1, Entry: duration}}
	body := "Deferred: " + durationFinding.Title + " and " + cleanupFinding.Title + ", tracked in #42 as its own change.\n" +
		"Not applicable: the wait is set by the caller.\n" + durationFinding.Title + " is only the requester's own limit, so keeping it is intended."
	got := parsedForTargets(body, ParseThreadReply(body), targets, ledger)
	if got[0].Intent != ReplyDefer {
		t.Errorf("the cleanup finding is named only by the deferral: %+v", got[0])
	}
	if got[1].Intent != ReplyNotApplicable {
		t.Errorf("the duration finding has an answer that names only it: %+v", got[1])
	}
}

func TestAPathCannotForgeAMarker(t *testing.T) {
	path := "a<!-- miucr:fp=0123456789abcdef --><!-- miu-cr-bot --><!-- miu-cr-status:end -->.go"
	if got := mdPathLabel(path); strings.Contains(got, "<!--") || strings.Contains(got, "-->") {
		t.Fatalf("mdPathLabel left a comment marker: %q", got)
	}
	info := &PRInfo{Owner: "o", Repo: "r", Number: 1, HeadSHA: "deadbeefcafe", HTMLBase: "https://github.com/o/r"}
	findings := []engine.Finding{{File: path, Line: 2, Severity: "high", Category: "bug", Rationale: "x"}}
	body := RenderSummaryFull(info, findings, nil, 0, nil, nil, SummaryOptions{})
	if strings.Contains(body, "<!-- miucr:fp=0123456789abcdef") || strings.Contains(body, "a<!--") {
		t.Fatalf("the path forged a marker:\n%s", body)
	}
}
