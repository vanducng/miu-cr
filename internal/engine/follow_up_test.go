package engine_test

import (
	stdctx "context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vanducng/miu-cr/internal/engine"
	"github.com/vanducng/miu-cr/internal/engine/diff"
	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
)

func TestFollowUpReviewSendsOnlyTouchedFiles(t *testing.T) {
	ctx, runner, dir := stdctx.Background(), gitcmd.New(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := runner.Output(ctx, dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(files map[string]string) string {
		t.Helper()
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		git("add", ".")
		git("-c", "user.name=t", "-c", "user.email=t@t.test", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "c")
		return git("rev-parse", "HEAD")
	}
	git("init", "-q")
	base := commit(map[string]string{"a.go": "package p\n", "b.go": "package p\n"})
	first := commit(map[string]string{"a.go": "package p\n\nfunc FirstA() {}\n", "b.go": "package p\n\nfunc FirstB() {}\n"})
	head := commit(map[string]string{"a.go": "package p\n\nfunc FirstA() {}\n\nfunc SecondA() {}\n"})

	review := func(delta []diff.Diff) (*fakeAgent, engine.ReviewResult) {
		t.Helper()
		fa := &fakeAgent{}
		res, err := engine.New(fa, runner).Review(ctx, engine.Request{Mode: diff.ModeRange, From: base, To: head, RepoDir: dir, Gate: "high", ChangedSince: delta})
		if err != nil {
			t.Fatal(err)
		}
		return fa, res
	}
	delta, err := diff.Between(ctx, dir, first, head, runner)
	if err != nil {
		t.Fatal(err)
	}
	fa, res := review(delta)
	if !strings.Contains(fa.gotText, "FirstA") || !strings.Contains(fa.gotText, "SecondA") || strings.Contains(fa.gotText, "FirstB") {
		t.Fatalf("the touched file must come whole and alone:\n%s", fa.gotText)
	}
	if res.Stats[engine.StatFilesUnchanged] != float64(1) || !strings.Contains(fa.gotInstruction, "1 other files") {
		t.Fatalf("stats %v, instruction %q", res.Stats[engine.StatFilesUnchanged], fa.gotInstruction)
	}

	if fa, res := review([]diff.Diff{}); fa.reviewCalls != 0 || res.Stats[engine.StatFilesUnchanged] != float64(2) {
		t.Fatalf("nothing touched still called the model %d times: %v", fa.reviewCalls, res.Stats)
	}
	if fa, res := review(nil); !strings.Contains(fa.gotText, "FirstB") || fa.gotInstruction != "" || res.Stats[engine.StatFilesUnchanged] != nil {
		t.Fatalf("a full review was narrowed: %v", res.Stats)
	}
}
