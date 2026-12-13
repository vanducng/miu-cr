package github

import (
	stdctx "context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	gh "github.com/google/go-github/v84/github"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine"
)

func TestParseThreadReply(t *testing.T) {
	cases := []struct {
		body   string
		intent ReplyIntent
		sha    string
	}{
		{"Fixed in abcdef1: tightened the bound", ReplyFix, "abcdef1"},
		{"fixed in ABCDEF1234567 - done", ReplyFix, "abcdef1234567"},
		{"Deferred: tracked in #42 because the change is safe to ship", ReplyDefer, ""},
		{"NA: this helper is not on the request path for this pull request", ReplyNotApplicable, ""},
		{"Not applicable: the function is unused by this pull request's callers", ReplyNotApplicable, ""},
		{"thanks, looking", "", ""},
		{"<!-- miu-cr-bot -->\nFixed in abcdef1: no", "", ""},
		{"Fixed in abcdef1: done\n> <!-- miu-cr-bot -->", ReplyFix, "abcdef1"},
	}
	for _, tc := range cases {
		got := ParseThreadReply(tc.body)
		if got.Intent != tc.intent || got.SHA != tc.sha {
			t.Errorf("%q: got %+v, want intent %q sha %q", tc.body, got, tc.intent, tc.sha)
		}
	}
}

func TestIsBotBodyOnlyAtPrefix(t *testing.T) {
	if IsBotBody("Fixed in abcdef1: done\n<!-- miu-cr-bot -->") {
		t.Fatal("a quoted marker later in the body must still be a human reply")
	}
	if !IsBotBody("<!-- miu-cr-reply:9 -->\nresolved") {
		t.Fatal("reply marker prefix must be treated as the bot")
	}
}

type replyClient struct {
	recordClient
	mu       sync.Mutex
	shas     []string
	patches  map[string]string
	previous map[string]string
	statuses map[string]string
	replies  []string
	resolved []string
	threads  []ReviewThread
	judgeN   int
}

func (c *replyClient) PullRequestCommitSHAs(stdctx.Context, string, string, int) ([]string, error) {
	return c.shas, nil
}

func (c *replyClient) CommitFiles(stdctx.Context, string, string, string) ([]fixCommitFile, error) {
	paths := make([]string, 0, len(c.patches))
	for path := range c.patches {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	out := make([]fixCommitFile, 0, len(paths))
	for _, path := range paths {
		out = append(out, fixCommitFile{Path: path, Previous: c.previous[path], Status: c.statuses[path], Patch: c.patches[path]})
	}
	return out, nil
}

func (c *replyClient) ReplyToReviewComment(_ stdctx.Context, _, _ string, _ int, inReplyTo int64, body string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replies = append(c.replies, body)
	if len(c.reviewComments) == 0 {
		c.reviewComments = [][]*gh.PullRequestComment{{}}
	}
	c.reviewComments[0] = append(c.reviewComments[0], &gh.PullRequestComment{
		ID: gh.Ptr(int64(1000 + len(c.replies))), InReplyTo: gh.Ptr(inReplyTo),
		Body: gh.Ptr(body), User: &gh.User{Login: gh.Ptr("reviewer")},
	})
	return "https://github.com/acme/app/pull/1#discussion_r99", nil
}

func (c *replyClient) ListReviewComments(ctx stdctx.Context, owner, repo string, number int, opts *gh.PullRequestListCommentsOptions) ([]*gh.PullRequestComment, *gh.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recordClient.ListReviewComments(ctx, owner, repo, number, opts)
}

func (c *replyClient) ResolveReviewThread(_ stdctx.Context, threadID string) error {
	c.resolved = append(c.resolved, threadID)
	return nil
}

func (c *replyClient) ReviewThreads(stdctx.Context, string, string, int) ([]ReviewThread, error) {
	return c.threads, nil
}

func (c *replyClient) EditReviewComment(stdctx.Context, string, string, int64, string) error {
	return nil
}

type fakeJudge struct {
	n       int
	accept  bool
	explain string
	err     error
}

func (j *fakeJudge) JudgeThreadReply(stdctx.Context, ThreadReplyJudgeInput) (ThreadReplyVerdict, error) {
	j.n++
	if j.err != nil {
		return ThreadReplyVerdict{}, j.err
	}
	return ThreadReplyVerdict{Accept: j.accept, Explanation: j.explain}, nil
}

func resetReplyPosts() {
	replyPostMu.Lock()
	replyPosted = map[string]time.Time{}
	replyPostMu.Unlock()
}

func expireReplyPost(key string) {
	replyPostMu.Lock()
	defer replyPostMu.Unlock()
	if _, ok := replyPosted[key]; ok {
		replyPosted[key] = time.Now().Add(-time.Second)
	}
}

func replyFixture(t *testing.T, head string) (*PRInfo, engine.Finding, string, *replyClient) {
	t.Helper()
	resetReplyPosts()
	t.Cleanup(resetReplyPosts)
	now := time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC)
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1, HeadSHA: head, HTMLBase: "https://github.com/acme/app", ReviewCount: 1, AuthorAssociation: "MEMBER", AuthorLogin: "dev"}
	f := engine.Finding{File: "a.go", Line: 5, Severity: "low", Category: "bug", Title: "bounds", QuotedCode: "i <= n"}
	fp := Fingerprint(f)
	body := RenderSummaryFull(info, []engine.Finding{f}, nil, 0, nil, nil, SummaryOptions{
		Ledger:    MergeLedger(nil, []engine.Finding{f}, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", map[string]bool{"a.go": true}, now),
		Published: true,
	})
	root := &gh.PullRequestComment{
		ID: gh.Ptr(int64(10)), User: &gh.User{Login: gh.Ptr("reviewer")},
		Body: gh.Ptr("finding\n\n" + threadReplyHint + "\n\n" + fpMarker(fp) + "\n" + botMarker),
	}
	client := &replyClient{
		recordClient: recordClient{
			login:   "reviewer",
			headSHA: head,
			issueStore: []*gh.IssueComment{{
				ID: gh.Ptr(int64(7)), User: &gh.User{Login: gh.Ptr("reviewer")}, Body: gh.Ptr(body),
			}},
			reviewComments: [][]*gh.PullRequestComment{{root}},
		},
		shas: []string{"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		patches: map[string]string{
			"a.go": "@@ -1,6 +1,6 @@\n ctx\n ctx\n ctx\n ctx\n-old\n+new\n",
		},
		threads: []ReviewThread{{ID: "THR_1", Comments: []ReviewThreadComment{{ID: 10, Body: root.GetBody()}}}},
	}
	return info, f, fp, client
}

func TestInspectFixCommitIncludesMovedCheck(t *testing.T) {
	sha := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	client := &replyClient{
		shas: []string{sha},
		patches: map[string]string{
			"tests/check.py":    "@@ -1,4 +0,0 @@\n-def test_guard():\n-    assert flag\n",
			"tests/ci_suite.py": "@@ -10,2 +10,6 @@\n+def test_guard():\n+    assert flag\n",
			"docs/notes.md":     strings.Repeat("x", 8000),
		},
		statuses: map[string]string{"tests/check.py": "removed"},
	}
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1}
	check, explain, err := inspectFixCommit(stdctx.Background(), client, info, "bbbbbbb", "moved into tests/ci_suite.py", LedgerEntry{Path: "tests/check.py", Line: 2})
	if err != nil || explain != "" || check.reason != "" {
		t.Fatalf("check=%+v explain=%q err=%v", check, explain, err)
	}
	if !strings.Contains(check.patch, "=== tests/check.py (removed) ===") {
		t.Fatalf("finding file missing:\n%s", check.patch)
	}
	if !strings.Contains(check.patch, "=== tests/ci_suite.py (modified) ===") || !strings.Contains(check.patch, "+def test_guard():") {
		t.Fatalf("moved check missing:\n%s", check.patch)
	}
	if notes := strings.Index(check.patch, "docs/notes.md"); notes >= 0 && notes < strings.Index(check.patch, "tests/ci_suite.py") {
		t.Fatalf("unnamed file sorted ahead of the moved check:\n%s", check.patch)
	}
	if len(check.patch) > fixPatchCap {
		t.Fatalf("patch len = %d, cap %d", len(check.patch), fixPatchCap)
	}
	if check.lineInPatch {
		t.Fatal("a removed file has no new line")
	}
}

func TestInspectFixCommitAcceptsRename(t *testing.T) {
	sha := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	client := &replyClient{
		shas:     []string{sha},
		patches:  map[string]string{"tests/ci_suite.py": "@@ -1,2 +1,4 @@\n+def test_guard():\n"},
		previous: map[string]string{"tests/ci_suite.py": "tests/check.py"},
		statuses: map[string]string{"tests/ci_suite.py": "renamed"},
	}
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1}
	check, explain, err := inspectFixCommit(stdctx.Background(), client, info, "bbbbbbb", "renamed", LedgerEntry{Path: "tests/check.py", Line: 2})
	if err != nil || explain != "" || check.reason != "" {
		t.Fatalf("check=%+v explain=%q err=%v", check, explain, err)
	}
	if !strings.Contains(check.patch, "=== tests/ci_suite.py (renamed from tests/check.py) ===") {
		t.Fatalf("renamed file missing:\n%s", check.patch)
	}
}

func TestRenderFixPatchSkipsLongHeaderAndKeepsLaterFile(t *testing.T) {
	longPath := strings.Repeat("p", fixPatchCap) + ".py"
	patch := renderFixPatch(fixCommitFile{Path: "tests/check.py", Status: "removed", Patch: "@@ -1 +0,0 @@\n-old\n"}, []fixCommitFile{
		{Path: longPath, Patch: "+skipped\n"},
		{Path: "tests/ci_suite.py", Patch: "+def test_guard():\n"},
	}, "")
	if !strings.Contains(patch, "=== tests/ci_suite.py (modified) ===") || !strings.Contains(patch, "+def test_guard():") {
		t.Fatalf("later file dropped after a header that did not fit:\n%s", patch)
	}
	if !strings.Contains(patch, "... other files omitted") {
		t.Fatalf("omission note missing:\n%s", patch)
	}
	if len(patch) > fixPatchCap {
		t.Fatalf("patch len = %d, cap %d", len(patch), fixPatchCap)
	}
}

func TestRenderFixPatchKeepsOmissionNoteWhenFull(t *testing.T) {
	patch := renderFixPatch(fixCommitFile{Path: "tests/check.py", Status: "removed", Patch: "-old\n"}, []fixCommitFile{
		{Path: "docs/notes.md", Patch: strings.Repeat("x", fixPatchCap)},
		{Path: "tests/ci_suite.py", Patch: "+def test_guard():\n"},
		{Path: "z-extra.py", Patch: "+more\n"},
	}, "moved into tests/ci_suite.py")
	const note = "... other files omitted\n"
	idx := strings.LastIndex(patch, note)
	if idx < 0 {
		t.Fatalf("full patch dropped the omission note:\n%s", patch[len(patch)-80:])
	}
	if idx > 0 && patch[idx-1] != '\n' {
		t.Fatalf("omission note continues a cut line: %q", patch[max(0, idx-24):])
	}
	if len(patch) > fixPatchCap {
		t.Fatalf("patch len = %d, cap %d", len(patch), fixPatchCap)
	}
	if !strings.Contains(patch, "tests/ci_suite.py") {
		t.Fatalf("named file missing:\n%s", patch)
	}
}

func TestApplyThreadReplyRejectsMissingCommitWithoutJudge(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	judge := &fakeJudge{accept: true, explain: "should not run"}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Fixed in deadbee: changed the bound", UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, judge, config.ApprovalPolicy{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if judge.n != 0 {
		t.Fatalf("judge calls = %d, want 0", judge.n)
	}
	if res.Accepted != 0 || res.Rejected != 1 {
		t.Fatalf("result = %+v", res)
	}
	if len(client.replies) != 1 || !strings.Contains(client.replies[0], "Fix is not correct") || !strings.Contains(client.replies[0], "a.go:5") {
		t.Fatalf("reply = %v", client.replies)
	}
	if strings.Contains(client.replies[0], "Still open") {
		t.Fatalf("reply still uses the old label: %s", client.replies[0])
	}
}

func TestApplyThreadReplyAcceptsFixAndResolves(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, fp, client := replyFixture(t, head)
	client.shas = []string{"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	judge := &fakeJudge{accept: true, explain: "the bound is fixed"}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Fixed in bbbbbbb: tightened the loop", UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, judge, config.ApprovalPolicy{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if judge.n != 1 || res.Accepted != 1 || res.Rejected != 0 {
		t.Fatalf("judge=%d result=%+v", judge.n, res)
	}
	ledger := ParseLedger(client.editedBody)
	if len(ledger) != 1 || ledger[0].Status != statusResolved || ledger[0].FP != fp || ledger[0].ResSHA != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("ledger = %+v", ledger)
	}
	if len(client.resolved) != 1 || client.resolved[0] != "THR_1" {
		t.Fatalf("resolved = %v", client.resolved)
	}
	if !strings.Contains(client.replies[0], "<!-- miu-cr-reply:11 -->") || !strings.Contains(client.replies[0], "Fix is correct") {
		t.Fatalf("reply missing idempotency marker: %s", client.replies[0])
	}
}

func TestApplyThreadReplyAcceptsDeferralAndApproves(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{Mode: "clean"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Approved || res.Accepted != 1 {
		t.Fatalf("result = %+v", res)
	}
	ledger := ParseLedger(client.editedBody)
	if len(ledger) != 1 || ledger[0].Status != statusDeferred || ledger[0].ResKind != resolutionDeferral {
		t.Fatalf("ledger = %+v", ledger)
	}
	if !strings.Contains(client.editedBody, "**⏸️ Deferred (1)**") {
		t.Fatalf("summary missing deferred table:\n%s", client.editedBody)
	}
	if client.createReviewN != 1 || client.gotReview.GetEvent() != "APPROVE" {
		t.Fatalf("approve n=%d event=%q", client.createReviewN, client.gotReview.GetEvent())
	}
}

func TestApplyThreadReplyIgnoresBotAndDuplicate(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	bot, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 12, Body: "<!-- miu-cr-bot -->\nnoted", UserLogin: "reviewer", Kind: "review_comment",
	}, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil || bot.Reason != "bot_comment" {
		t.Fatalf("bot = %+v err=%v", bot, err)
	}
	client.reviewComments[0] = append(client.reviewComments[0], &gh.PullRequestComment{
		ID: gh.Ptr(int64(13)), Body: gh.Ptr("<!-- miu-cr-reply:11 -->\nok"), User: &gh.User{Login: gh.Ptr("reviewer")},
	})
	dup, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Deferred: tracked in #42 because this is already answered", UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil || dup.Reason != "duplicate" {
		t.Fatalf("dup = %+v err=%v", dup, err)
	}
	if len(client.replies) != 0 {
		t.Fatalf("posted %d replies", len(client.replies))
	}
}

func TestApplyThreadReplyPostsOnceWhenTwoJudgmentsPassTheFirstList(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	req := ThreadReplyRequest{
		CommentID: 11,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}
	var arrived sync.WaitGroup
	arrived.Add(2)
	var write sync.Mutex
	req.AroundWrite = func(fn func() error) error {
		arrived.Done()
		arrived.Wait()
		write.Lock()
		defer write.Unlock()
		return fn()
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func() {
			defer wg.Done()
			_, errs[i] = ApplyThreadReply(stdctx.Background(), client, info, req, nil, config.ApprovalPolicy{}, time.Now())
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if len(client.replies) != 1 || strings.Contains(client.replies[0], "already handled") || !strings.Contains(client.replies[0], "Deferral accepted") {
		t.Fatalf("replies=%v", client.replies)
	}
}

func TestApplyThreadReplySecondCallSeesStoredMarker(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	req := ThreadReplyRequest{
		CommentID: 11,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}
	first, err := ApplyThreadReply(stdctx.Background(), client, info, req, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil || first.Reason != "replied" || len(client.replies) != 1 {
		t.Fatalf("first=%+v err=%v replies=%d", first, err, len(client.replies))
	}
	resetReplyPosts()
	second, err := ApplyThreadReply(stdctx.Background(), client, info, req, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil || second.Reason != "duplicate" || len(client.replies) != 1 {
		t.Fatalf("second=%+v err=%v replies=%d", second, err, len(client.replies))
	}
}

type staleReplyList struct {
	*replyClient
}

func (c *staleReplyList) ListReviewComments(ctx stdctx.Context, owner, repo string, number int, opts *gh.PullRequestListCommentsOptions) ([]*gh.PullRequestComment, *gh.Response, error) {
	comments, resp, err := c.replyClient.ListReviewComments(ctx, owner, repo, number, opts)
	if err != nil {
		return nil, resp, err
	}
	kept := make([]*gh.PullRequestComment, 0, len(comments))
	for _, com := range comments {
		if strings.Contains(com.GetBody(), "miu-cr-reply:") {
			continue
		}
		kept = append(kept, com)
	}
	return kept, resp, nil
}

type failOnceReply struct {
	*replyClient
	fail bool
}

func (c *failOnceReply) ReplyToReviewComment(ctx stdctx.Context, owner, repo string, number int, inReplyTo int64, body string) (string, error) {
	if c.fail {
		c.fail = false
		return "", errors.New("post failed")
	}
	return c.replyClient.ReplyToReviewComment(ctx, owner, repo, number, inReplyTo, body)
}

func TestPostThreadReplyUnclaimsFailedPost(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, base := replyFixture(t, head)
	client := &failOnceReply{replyClient: base, fail: true}
	body := botMarker + "\n" + replyToMarker(11) + "\n\nDeferral accepted.\n"
	req := ThreadReplyRequest{CommentID: 11, Kind: "review_comment"}
	if err := PostThreadReply(stdctx.Background(), client, info, req, body); err == nil {
		t.Fatal("expected post error")
	}
	if err := PostThreadReply(stdctx.Background(), client, info, req, body); err != nil {
		t.Fatal(err)
	}
	if len(base.replies) != 1 {
		t.Fatalf("replies=%d", len(base.replies))
	}
}

func TestPostThreadReplyExpiredClaimAllowsRepost(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, base := replyFixture(t, head)
	client := &staleReplyList{replyClient: base}
	body := botMarker + "\n" + replyToMarker(11) + "\n\nDeferral accepted.\n"
	req := ThreadReplyRequest{CommentID: 11, Kind: "review_comment"}
	if err := PostThreadReply(stdctx.Background(), client, info, req, body); err != nil {
		t.Fatal(err)
	}
	expireReplyPost(fmt.Sprintf("%s/%s#%d:%d", info.Owner, info.Repo, info.Number, req.CommentID))
	if err := PostThreadReply(stdctx.Background(), client, info, req, body); err != nil {
		t.Fatal(err)
	}
	if len(base.replies) != 2 {
		t.Fatalf("replies=%d", len(base.replies))
	}
}

func TestPostThreadReplyIssueCommentOnce(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	body := botMarker + "\n" + replyToMarker(21) + "\n\nDeferral accepted.\n"
	req := ThreadReplyRequest{CommentID: 21, Kind: "issue_comment"}
	if err := PostThreadReply(stdctx.Background(), client, info, req, body); err != nil {
		t.Fatal(err)
	}
	if err := PostThreadReply(stdctx.Background(), client, info, req, body); err != nil {
		t.Fatal(err)
	}
	if client.createIssueN != 1 {
		t.Fatalf("issue comments = %d", client.createIssueN)
	}
}

func TestPostThreadReplyClaimBlocksStaleList(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, base := replyFixture(t, head)
	client := &staleReplyList{replyClient: base}
	body := botMarker + "\n" + replyToMarker(11) + "\n\nDeferral accepted.\n"
	req := ThreadReplyRequest{CommentID: 11, Kind: "review_comment"}
	if err := PostThreadReply(stdctx.Background(), client, info, req, body); err != nil {
		t.Fatal(err)
	}
	if err := PostThreadReply(stdctx.Background(), client, info, req, body); err != nil {
		t.Fatal(err)
	}
	if len(base.replies) != 1 {
		t.Fatalf("replies=%d", len(base.replies))
	}
}

func TestListActionableRepliesFiltersAndCaps(t *testing.T) {
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1, AuthorLogin: "dev"}
	root := &gh.PullRequestComment{
		ID: gh.Ptr(int64(1)), User: &gh.User{Login: gh.Ptr("reviewer")},
		Body: gh.Ptr("<!-- miucr:fp=aaaaaaaaaaaaaaaa -->\n" + botMarker),
	}
	comments := []*gh.PullRequestComment{root}
	comments = append(comments, &gh.PullRequestComment{
		ID: gh.Ptr(int64(2)), InReplyTo: gh.Ptr(int64(1)), User: &gh.User{Login: gh.Ptr("reviewer")},
		Body: gh.Ptr("Deferred: tracked in #42 because this helper is unused and safe to ship later"),
	})
	comments = append(comments, &gh.PullRequestComment{
		ID: gh.Ptr(int64(3)), InReplyTo: gh.Ptr(int64(1)), User: &gh.User{Login: gh.Ptr("stranger")}, AuthorAssociation: gh.Ptr("NONE"),
		Body: gh.Ptr("Deferred: tracked in #42 because this helper is unused and safe to ship later"),
	})
	comments = append(comments, &gh.PullRequestComment{
		ID: gh.Ptr(int64(4)), InReplyTo: gh.Ptr(int64(1)), User: &gh.User{Login: gh.Ptr("dev")},
		Body: gh.Ptr("thanks"),
	})
	for i := int64(5); i <= 13; i++ {
		comments = append(comments, &gh.PullRequestComment{
			ID: gh.Ptr(i), InReplyTo: gh.Ptr(int64(1)), User: &gh.User{Login: gh.Ptr("dev")},
			Body: gh.Ptr("Deferred: tracked in #42 because this helper is unused and safe to ship later"),
		})
	}
	comments = append(comments, &gh.PullRequestComment{
		ID: gh.Ptr(int64(99)), User: &gh.User{Login: gh.Ptr("reviewer")},
		Body: gh.Ptr("<!-- miu-cr-reply:5 -->\nok"),
	})
	client := &replyClient{recordClient: recordClient{login: "reviewer", reviewComments: [][]*gh.PullRequestComment{comments}}}
	got, err := ListActionableReplies(stdctx.Background(), client, info, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 8 {
		t.Fatalf("got %d replies, want 8: %+v", len(got), got)
	}
	if got[0].CommentID == 2 || got[0].CommentID == 3 || got[0].CommentID == 4 || got[0].CommentID == 5 {
		t.Fatalf("first queued comment = %d", got[0].CommentID)
	}
}

func TestApplyThreadReplyMarksUnparseableVerdict(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	judge := &fakeJudge{err: stdctx.DeadlineExceeded}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Deferred: tracked in #42 because this helper is unused and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, judge, config.ApprovalPolicy{}, time.Now())
	if err == nil || res.Reason != "judge_failed" || len(client.replies) != 0 {
		t.Fatalf("transient judge error = %+v err=%v replies=%d", res, err, len(client.replies))
	}
	judge.err = ErrUnparseableVerdict
	res, err = ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Deferred: tracked in #42 because this helper is unused and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, judge, config.ApprovalPolicy{}, time.Now())
	if err != nil || res.Reason != "judge_unparseable" || len(client.replies) != 1 || !strings.Contains(client.replies[0], "<!-- miu-cr-reply:11 -->") {
		t.Fatalf("unparseable = %+v err=%v replies=%v", res, err, client.replies)
	}

	info, _, _, client = replyFixture(t, head)
	judge = &fakeJudge{err: fmt.Errorf("wrapped: %w", ErrUnparseableVerdict)}
	res, err = ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Deferred: tracked in #42 because this helper is unused and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, judge, config.ApprovalPolicy{}, time.Now())
	if err != nil || res.Reason != "judge_unparseable" || len(client.replies) != 1 {
		t.Fatalf("braced verdict failure = %+v err=%v replies=%v", res, err, client.replies)
	}
}

func TestApplyThreadReplyMarksAlreadyHandled(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	first, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil || first.Accepted != 1 {
		t.Fatalf("first = %+v err=%v", first, err)
	}
	second, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 12,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if second.Reason != "already_handled" || len(client.replies) != 2 || !strings.Contains(client.replies[1], "<!-- miu-cr-reply:12 -->") || !strings.Contains(client.replies[1], "already handled") {
		t.Fatalf("second=%+v replies=%v", second, client.replies)
	}
}

func TestApplyThreadReplyAlreadyHandledApprovesClearHead(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	first, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil || first.Accepted != 1 || first.Approved {
		t.Fatalf("first = %+v err=%v", first, err)
	}
	second, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 12,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{Mode: "clean"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if second.Reason != "already_handled" || !second.Approved || second.ApproveReason != approveReasonApproved {
		t.Fatalf("second=%+v", second)
	}
	if client.createReviewN != 1 || client.gotReview.GetEvent() != "APPROVE" || client.gotReview.GetCommitID() != head {
		t.Fatalf("approve n=%d event=%q commit=%q", client.createReviewN, client.gotReview.GetEvent(), client.gotReview.GetCommitID())
	}
}

func TestApplyThreadReplyAlreadyHandledSkipsMovedHead(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	first, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{Mode: "clean"}, time.Now())
	if err != nil || !first.Approved {
		t.Fatalf("first = %+v err=%v", first, err)
	}
	info.HeadSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	second, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 12,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{Mode: "clean"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if second.Reason != "already_handled" || second.Approved || second.ApproveReason != "" || client.createReviewN != 1 {
		t.Fatalf("second=%+v reviews=%d", second, client.createReviewN)
	}
}

func TestApplyThreadReplyStampsChecksWaitForLaterPoll(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	client.existingCheckRuns = []*gh.CheckRun{{
		Name: gh.Ptr("build"), Status: gh.Ptr("completed"), Conclusion: gh.Ptr("failure"),
	}}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11,
		Body:      "Deferred: tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{Mode: "clean"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if res.Approved || res.ApproveReason != approveReasonChecksNotGreen || client.createReviewN != 0 {
		t.Fatalf("result=%+v reviews=%d", res, client.createReviewN)
	}
	if !strings.Contains(client.editedBody, approvalReasonToken(approveReasonChecksNotGreen)) || !strings.Contains(client.editedBody, approvalChecksPrefix) {
		t.Fatalf("summary missing checks wait:\n%s", client.editedBody)
	}
	client.existingCheckRuns = nil
	retry, err := RetryDeferredApproval(stdctx.Background(), client, info, config.ApprovalPolicy{Mode: "clean"})
	if err != nil {
		t.Fatal(err)
	}
	if !retry.Approved || !retry.Cleared || client.createReviewN != 1 {
		t.Fatalf("retry=%+v reviews=%d", retry, client.createReviewN)
	}
}

func TestApplyThreadReplyIgnoresUntrustedCommenter(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, _, _, client := replyFixture(t, head)
	judge := &fakeJudge{accept: true, explain: "should not run"}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Deferred: tracked in #42 because this helper is unused and safe to ship later",
		UserLogin: "stranger", AuthorAssociation: "NONE", InReplyTo: 10, Kind: "review_comment",
	}, judge, config.ApprovalPolicy{Mode: "clean"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != "untrusted_comment" || judge.n != 0 || len(client.replies) != 0 || res.Approved {
		t.Fatalf("result=%+v judge=%d replies=%d", res, judge.n, len(client.replies))
	}
}

func TestApplyThreadReplyKeepsSharedThreadOpen(t *testing.T) {
	resetReplyPosts()
	t.Cleanup(resetReplyPosts)
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	now := time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC)
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1, HeadSHA: head, HTMLBase: "https://github.com/acme/app", ReviewCount: 1, AuthorAssociation: "MEMBER", AuthorLogin: "dev"}
	first := engine.Finding{File: "a.go", Line: 5, Severity: "low", Category: "bug", Title: "bounds", QuotedCode: "i <= n"}
	second := engine.Finding{File: "b.go", Line: 9, Severity: "low", Category: "bug", Title: "other", QuotedCode: "return x"}
	findings := []engine.Finding{first, second}
	body := RenderSummaryFull(info, findings, nil, 0, nil, nil, SummaryOptions{
		Ledger:    MergeLedger(nil, findings, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", map[string]bool{"a.go": true, "b.go": true}, now),
		Published: true,
	})
	rootBody := "shared\n\n" + fpMarker(Fingerprint(first)) + "\n" + fpMarker(Fingerprint(second)) + "\n" + botMarker
	root := &gh.PullRequestComment{ID: gh.Ptr(int64(10)), User: &gh.User{Login: gh.Ptr("reviewer")}, Body: gh.Ptr(rootBody)}
	client := &replyClient{
		recordClient: recordClient{
			login:   "reviewer",
			headSHA: head,
			issueStore: []*gh.IssueComment{{
				ID: gh.Ptr(int64(7)), User: &gh.User{Login: gh.Ptr("reviewer")}, Body: gh.Ptr(body),
			}},
			reviewComments: [][]*gh.PullRequestComment{{root}},
		},
		threads: []ReviewThread{{ID: "THR_SHARED", Comments: []ReviewThreadComment{{ID: 10, Body: rootBody}}}},
	}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11,
		Body:      "Deferred: a.go:5 tracked in #42 because this helper is unused on the request path and safe to ship later",
		UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{Mode: "clean"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 1 || res.Approved || len(client.resolved) != 0 {
		t.Fatalf("result=%+v resolved=%v", res, client.resolved)
	}
	ledger := ParseLedger(client.editedBody)
	open := 0
	for _, e := range ledger {
		if e.Status == statusOpen {
			open++
		}
	}
	if open != 1 {
		t.Fatalf("want one finding still open, ledger=%+v", ledger)
	}
}

func TestSyncLedgerConversationResolvedKeepsDeferred(t *testing.T) {
	now := time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC)
	entries := []LedgerEntry{{
		FP: fpStr(1), Path: "a.go", Status: statusDeferred, Sev: "low", FirstSev: "low",
		OpenSHA: "aaaaaa1", ResKind: resolutionDeferral, Note: "tracked in #42",
	}}
	got, delta := SyncLedgerConversationResolved(entries, map[string]bool{fpStr(1): true}, now)
	if delta.Resolved != 0 || got[0].Status != statusDeferred || got[0].ResKind != resolutionDeferral {
		t.Fatalf("deferred row changed: delta=%+v entry=%+v", delta, got[0])
	}
}

func TestMergeLedgerKeepsDeferredWhenReportedAgain(t *testing.T) {
	now := time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC)
	f := engine.Finding{File: "a.go", Line: 5, Severity: "low", Category: "bug", Title: "bounds", QuotedCode: "i <= n"}
	prior := MergeLedger(nil, []engine.Finding{f}, "aaaaaa1", map[string]bool{"a.go": true}, now)
	prior[0].Status = statusDeferred
	prior[0].ResKind = resolutionDeferral
	got := MergeLedger(prior, []engine.Finding{f}, "bbbbbb2", map[string]bool{"a.go": true}, now.Add(time.Hour))
	if got[0].Status != statusDeferred {
		t.Fatalf("status = %s, want deferred", got[0].Status)
	}
}

func TestLedgerClearForApprovalAllowsDeferrals(t *testing.T) {
	entries := []LedgerEntry{{Status: statusDeferred}, {Status: statusIrrelevant}, {Status: statusResolved}}
	if !LedgerClearForApproval(entries) {
		t.Fatal("accepted deferrals and irrelevant rows should not block")
	}
	if LedgerClearForApproval([]LedgerEntry{{Status: statusOpen}}) {
		t.Fatal("open finding must block")
	}
}

func TestReloadPriorLedgerRecordsTrust(t *testing.T) {
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1}
	client := &recordClient{login: "reviewer", issueStore: []*gh.IssueComment{}}
	if err := ReloadPriorLedger(stdctx.Background(), client, info); err != nil {
		t.Fatal(err)
	}
	if !info.LedgerTrusted {
		t.Fatal("an authenticated reload must mark the ledger trusted")
	}
}

func TestReloadPriorLedgerDoesNotKeepStaleOnError(t *testing.T) {
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1, PriorLedger: []LedgerEntry{{Status: statusDeferred, FP: "abc"}}}
	client := &recordClient{login: "reviewer", listIssueErr: errors.New("github 500")}
	if err := ReloadPriorLedger(stdctx.Background(), client, info); err == nil {
		t.Fatal("a failed summary read must not look successful")
	}
	if info.PriorLedger[0].Status != statusDeferred {
		t.Fatalf("stale ledger changed: %+v", info.PriorLedger)
	}
}

func TestWithReadRetryDoesNotHammerRateLimit(t *testing.T) {
	calls := 0
	err := withReadRetry(stdctx.Background(), func() error {
		calls++
		return &gh.RateLimitError{}
	})
	if err == nil || calls != 1 {
		t.Fatalf("rate limit calls=%d err=%v", calls, err)
	}
}

func TestRemapDecisionsDoesNotTreatReopenedFindingAsHandled(t *testing.T) {
	got := remapDecisions([]replyDecision{{
		skip:    true,
		target:  replyTarget{Entry: LedgerEntry{FP: "fp", Status: statusIrrelevant}},
		verdict: ThreadReplyVerdict{Accept: true, Explanation: "already handled"},
	}}, []LedgerEntry{{FP: "fp", Status: statusOpen}})
	if len(got) != 1 || got[0].skip || got[0].verdict.Accept {
		t.Fatalf("%+v", got)
	}
}

func TestIssueReplySaysHandledWhenNothingIsOpen(t *testing.T) {
	entry := LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: "a.go", Line: 4, Status: statusResolved}
	targets, clarify := selectIssueReplyTargets("Deferred: tracked in #9 because this is safe to ship later", nil, nil, []LedgerEntry{entry})
	if clarify || len(targets) != 1 {
		t.Fatalf("targets=%d clarify=%v", len(targets), clarify)
	}
}

func TestIssueReplyCanNameAnUnpostedFinding(t *testing.T) {
	posted := LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: "a.go", Line: 4, Status: statusOpen}
	unposted := LedgerEntry{FP: "bbbbbbbbbbbbbbbb", Path: "b.go", Line: 9, Status: statusOpen}
	comments := []*gh.PullRequestComment{{Body: gh.Ptr("<!-- miucr:fp=aaaaaaaaaaaaaaaa -->")}}
	targets, clarify := selectIssueReplyTargets(
		"Deferred: b.go:9 is tracked in #9 and safe to ship",
		comments, nil, []LedgerEntry{posted, unposted},
	)
	if clarify || len(targets) != 1 || targets[0].Entry.Path != "b.go" {
		t.Fatalf("targets=%+v clarify=%v", targets, clarify)
	}
}

func TestReplyNamesTargetRequiresBoundary(t *testing.T) {
	if replyNamesTarget("please check a.go:51", "", "a.go", 5) {
		t.Fatal("a.go:51 must not match a.go:5")
	}
	if !replyNamesTarget("please check a.go:51", "", "a.go", 51) {
		t.Fatal("a.go:51 should match")
	}
	if !replyNamesTarget("fixed a.go:5.", "", "a.go", 5) {
		t.Fatal("a.go:5 at a boundary should match")
	}
	if replyNamesTarget("see pkg/a.go:5", "", "a.go", 5) {
		t.Fatal("pkg/a.go:5 must not match a.go:5")
	}
}

func TestNoSummaryWaitsInsteadOfLooping(t *testing.T) {
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1, HeadSHA: strings.Repeat("a", 40), AuthorLogin: "dev"}
	client := &replyClient{recordClient: recordClient{login: "reviewer", issueStore: []*gh.IssueComment{}}}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 3, Body: "Deferred: tracked in #9 because this is safe to merge later",
		UserLogin: "dev", AuthorAssociation: "NONE",
	}, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != "no_summary" || res.CoolDown != replyNotReadyWait {
		t.Fatalf("result = %+v", res)
	}
	if len(client.replies) != 0 {
		t.Fatal("a missing summary must not post a marker")
	}
}

func TestRenderThreadReplyLinksFileAndSaysWhetherFixIsCorrect(t *testing.T) {
	info := &PRInfo{
		HTMLBase: "https://github.com/acme/app",
		HeadSHA:  strings.Repeat("a", 40),
	}
	entry := LedgerEntry{Path: "models/prep/report.sql", Line: 217}
	full := strings.Repeat("b", 40)
	parsed := ParsedReply{Intent: ReplyFix, SHA: "bbbbbbb"}
	reject := renderThreadReply(info, 11, parsed, []replyDecision{{
		target:  replyTarget{Entry: entry},
		fullSHA: full,
		verdict: ThreadReplyVerdict{Accept: false, reason: replyFixUnchanged},
	}})
	wantFile := "[`report.sql:217`](<https://github.com/acme/app/blob/" + info.HeadSHA + "/models/prep/report.sql#L217>)"
	wantSHA := "[`bbbbbbb`](<https://github.com/acme/app/commit/" + full + ">)"
	if !strings.Contains(reject, "**Fix is not correct.** "+wantSHA+" does not change "+wantFile+".") {
		t.Fatalf("reject = %s", reject)
	}
	if strings.Contains(reject, "`models/prep/report.sql:") || strings.Contains(reject, "`models/prep/report.sql`") {
		t.Fatalf("visible label still uses the full path: %s", reject)
	}

	accept := renderThreadReply(info, 11, parsed, []replyDecision{{
		target:  replyTarget{Entry: entry},
		fullSHA: full,
		verdict: ThreadReplyVerdict{Accept: true, reason: replyFixChanged, Explanation: "the bound is fixed"},
	}})
	if !strings.Contains(accept, "**Fix is correct.** "+wantFile+" in "+wantSHA+".") || strings.Contains(accept, "the bound is fixed") {
		t.Fatalf("accept = %s", accept)
	}
	reopened := renderThreadReply(info, 11, ParsedReply{Intent: ReplyDefer}, []replyDecision{{
		target:  replyTarget{Entry: entry},
		verdict: ThreadReplyVerdict{Accept: false, reason: replyReopened},
	}})
	if strings.Contains(reopened, "Fix is not correct") || !strings.Contains(reopened, "is open again") {
		t.Fatalf("deferral reopen = %s", reopened)
	}
	kept := renderThreadReply(info, 11, parsed, []replyDecision{{
		target:  replyTarget{Entry: entry},
		fullSHA: full,
		verdict: ThreadReplyVerdict{Accept: false, Explanation: "The fix is not correct: the guard checks the wrong variable"},
	}})
	if !strings.Contains(kept, "**Fix is not correct.**") || !strings.Contains(kept, "the guard checks the wrong variable") {
		t.Fatalf("reason dropped: %s", kept)
	}
	removed := *info
	removed.Files = []string{"models/prep/report.sql", "old/gone.sql"}
	removed.LinkFiles = []string{"models/prep/report.sql"}
	gone := renderThreadReply(&removed, 11, parsed, []replyDecision{{
		target:  replyTarget{Entry: LedgerEntry{Path: "old/gone.sql", Line: 4}},
		fullSHA: full,
		verdict: ThreadReplyVerdict{Accept: false, reason: replyFixUnchanged},
	}})
	if strings.Contains(gone, "old/gone.sql") || !strings.Contains(gone, "`gone.sql:4`") {
		t.Fatalf("removed file should stay a short code span: %s", gone)
	}
}

func TestListActionableRepliesSkipsAnotherReviewer(t *testing.T) {
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1, AuthorLogin: "dev"}
	comments := []*gh.PullRequestComment{
		{ID: gh.Ptr(int64(1)), User: &gh.User{Login: gh.Ptr("other-bot")}, Body: gh.Ptr("<!-- miucr:fp=bbbbbbbbbbbbbbbb -->\n" + botMarker)},
		{ID: gh.Ptr(int64(2)), InReplyTo: gh.Ptr(int64(1)), User: &gh.User{Login: gh.Ptr("dev")}, Body: gh.Ptr("Fixed in abcdef1: tightened the bound")},
	}
	client := &replyClient{recordClient: recordClient{login: "miucr", reviewComments: [][]*gh.PullRequestComment{comments}}}
	got, err := ListActionableReplies(stdctx.Background(), client, info, "miucr")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("queued another reviewer's thread: %+v", got)
	}
}

func TestApplyThreadReplyIgnoresAnotherReviewersFinding(t *testing.T) {
	head := strings.Repeat("a", 40)
	info, _, _, client := replyFixture(t, head)
	client.reviewComments[0][0].User = &gh.User{Login: gh.Ptr("other-bot")}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Fixed in bbbbbbb: tightened the bound", UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != "other_reviewer" || len(client.replies) != 0 {
		t.Fatalf("result=%+v replies=%v", res, client.replies)
	}
}

func TestApplyThreadReplyNotesFindingMissingFromLedger(t *testing.T) {
	head := strings.Repeat("a", 40)
	info, _, _, client := replyFixture(t, head)
	client.reviewComments[0][0].Body = gh.Ptr("<!-- miucr:fp=bbbbbbbbbbbbbbbb -->\n" + botMarker)
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Fixed in bbbbbbb: tightened the bound", UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, nil, config.ApprovalPolicy{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != "not_in_ledger" || len(client.replies) != 1 || !strings.Contains(client.replies[0], "not in the current review summary") {
		t.Fatalf("result=%+v replies=%v", res, client.replies)
	}
}

type recordingJudge struct {
	fakeJudge
	inputs []ThreadReplyJudgeInput
}

func (j *recordingJudge) JudgeThreadReply(ctx stdctx.Context, in ThreadReplyJudgeInput) (ThreadReplyVerdict, error) {
	j.inputs = append(j.inputs, in)
	return j.fakeJudge.JudgeThreadReply(ctx, in)
}

func TestInspectFixCommitSendsAFixInAnotherFileToTheJudge(t *testing.T) {
	sha := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	client := &replyClient{
		shas: []string{sha},
		patches: map[string]string{
			"a_notes.md": strings.Repeat("x", 8000),
			"z_more.md":  "+more\n",
			"rules.yaml": "@@ -19,2 +19,3 @@\n   labels:\n     environment: prod\n+    cluster: prod-01\n",
		},
	}
	info := &PRInfo{Owner: "acme", Repo: "app", Number: 1}
	check, explain, err := inspectFixCommit(stdctx.Background(), client, info, "bbbbbbb", "the label is added in rules.yaml", LedgerEntry{Path: "dashboard.json", Line: 34})
	if err != nil || explain != "" || check.reason != "" {
		t.Fatalf("check=%+v explain=%q err=%v", check, explain, err)
	}
	if check.fileChanged || check.lineInPatch {
		t.Fatalf("the finding's file is not in the commit: %+v", check)
	}
	rules, notes := strings.Index(check.patch, "=== rules.yaml"), strings.Index(check.patch, "=== a_notes.md")
	if rules < 0 || !strings.Contains(check.patch, "+    cluster: prod-01") || (notes >= 0 && notes < rules) {
		t.Fatalf("the file the reply names must come first:\n%s", check.patch)
	}
	if len(check.patch) > fixPatchCap || !strings.HasSuffix(check.patch, "... other files omitted\n") {
		t.Fatalf("patch len %d, cap %d", len(check.patch), fixPatchCap)
	}
	if verdict := deterministicFixVerdict(check, LedgerEntry{Path: "dashboard.json", Line: 34}); verdict.Accept || verdict.reason != replyFixUnchanged {
		t.Fatalf("without a judge a fix outside the file stays rejected: %+v", verdict)
	}
}

func TestAClippedFilePatchEndsOnAWholeLineWithAMarker(t *testing.T) {
	lines := strings.Repeat("+ok line\n", 2000)
	for _, patch := range []string{
		renderOtherFilesPatch([]fixCommitFile{{Path: "big.go", Patch: lines}}, ""),
		renderFixPatch(fixCommitFile{Path: "big.go", Patch: lines}, nil, ""),
	} {
		if len(patch) > fixPatchCap || !strings.HasSuffix(patch, "+ok line\n... clipped\n") {
			t.Fatalf("len %d, tail %q", len(patch), patch[len(patch)-40:])
		}
	}
	var b strings.Builder
	writeFilePatch(&b, fixCommitFile{Path: "big.go", Patch: lines}, len("=== big.go (modified) ===\n")+len("... clipped\n"))
	if b.Len() != 0 {
		t.Fatalf("a file with no room for a line must be left out, got %q", b.String())
	}
}

func TestInspectFixCommitRejectsAnEmptyCommit(t *testing.T) {
	sha := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	client := &replyClient{shas: []string{sha}, patches: map[string]string{}}
	check, _, err := inspectFixCommit(stdctx.Background(), client, &PRInfo{Owner: "acme", Repo: "app", Number: 1}, "bbbbbbb", "", LedgerEntry{Path: "a.go", Line: 5})
	if err != nil || check.reason != replyFixUnchanged {
		t.Fatalf("check=%+v err=%v", check, err)
	}
}

func TestApplyThreadReplyJudgesAFixInAnotherFile(t *testing.T) {
	info, _, _, client := replyFixture(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	client.patches = map[string]string{"b.go": "@@ -1,2 +1,3 @@\n+guard()\n"}
	judge := &recordingJudge{fakeJudge: fakeJudge{accept: true}}
	res, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Fixed in bbbbbbb: the bound is checked in b.go now", UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, judge, config.ApprovalPolicy{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(judge.inputs) != 1 || judge.inputs[0].FileInCommit || !strings.Contains(judge.inputs[0].CommitPatch, "+guard()") {
		t.Fatalf("judge inputs = %+v", judge.inputs)
	}
	if res.Accepted != 1 {
		t.Fatalf("accepted: %+v", res)
	}
}

func TestApplyThreadReplyTellsTheJudgeTheFindingFileIsInTheCommit(t *testing.T) {
	info, _, _, client := replyFixture(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	judge := &recordingJudge{fakeJudge: fakeJudge{accept: true}}
	if _, err := ApplyThreadReply(stdctx.Background(), client, info, ThreadReplyRequest{
		CommentID: 11, Body: "Fixed in bbbbbbb: bound checked", UserLogin: "dev", InReplyTo: 10, Kind: "review_comment",
	}, judge, config.ApprovalPolicy{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(judge.inputs) != 1 || !judge.inputs[0].FileInCommit || !judge.inputs[0].LineInPatch {
		t.Fatalf("judge inputs = %+v", judge.inputs)
	}
}
