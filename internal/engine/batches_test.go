package engine_test

import (
	stdctx "context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/engine"
	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
)

var batchFileRe = regexp.MustCompile(`<file path="([^"]+)"`)

type sizeLimitedFake struct {
	subagentFake
	limit  int
	reject string
	mu     sync.Mutex
	ok     []engine.AgentContext
	tooBig int
}

func (f *sizeLimitedFake) Review(_ stdctx.Context, rc engine.AgentContext) (engine.ReviewOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if (f.limit > 0 && len(rc.Text) > f.limit) || (f.reject != "" && strings.Contains(rc.Text, f.reject)) {
		f.tooBig++
		return engine.ReviewOutput{}, fmt.Errorf("agent: %w", &clierr.CLIError{Code: "provider.request_too_large", Message: "too long"})
	}
	f.ok = append(f.ok, rc)
	var out engine.ReviewOutput
	for _, m := range batchFileRe.FindAllStringSubmatch(rc.Text, -1) {
		out.Findings = append(out.Findings, engine.Finding{File: m[1], Severity: "low", Category: "bug", Rationale: "r " + m[1], QuotedCode: "func Changed() {}"})
	}
	return out, nil
}

func (f *sizeLimitedFake) reviewed() map[string]int {
	seen := map[string]int{}
	for _, rc := range f.ok {
		for _, m := range batchFileRe.FindAllStringSubmatch(rc.Text, -1) {
			seen[m[1]]++
		}
	}
	return seen
}

func batchRepo(t *testing.T, paths ...string) string {
	t.Helper()
	dir := initRepo(t)
	writeFile(t, dir, "README.md", "base\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "base")
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, p, "package app\n\nfunc Changed() {}\n// "+strings.Repeat("x", 1000)+"\n")
	}
	git(t, dir, "add", ".")
	return dir
}

func numberedPaths(n int) []string {
	paths := make([]string, n)
	for i := range paths {
		paths[i] = fmt.Sprintf("f%02d.go", i)
	}
	return paths
}

func runBatchReview(t *testing.T, fa engine.Agent, dir string, cfg engine.SubagentConfig) engine.ReviewResult {
	t.Helper()
	res, err := engine.New(fa, gitcmd.New()).Review(stdctx.Background(), engine.Request{RepoDir: dir, Gate: "high", Subagents: cfg})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	return res
}

func wantEachReviewedOnce(t *testing.T, fa *sizeLimitedFake, paths []string) {
	t.Helper()
	seen := fa.reviewed()
	for _, p := range paths {
		if seen[p] != 1 {
			t.Errorf("%s reviewed %d times, want 1", p, seen[p])
		}
	}
	if len(seen) != len(paths) {
		t.Errorf("reviewed %d files, want %d", len(seen), len(paths))
	}
}

func TestLargeDiffIsSplitWithSubagentsOff(t *testing.T) {
	paths := numberedPaths(9)
	fa := &sizeLimitedFake{}
	res := runBatchReview(t, fa, batchRepo(t, paths...), engine.SubagentConfig{MaxBatchBytes: 7000})
	wantEachReviewedOnce(t, fa, paths)
	if len(fa.ok) < 3 {
		t.Fatalf("passes = %d, want at least 3", len(fa.ok))
	}
	for _, rc := range fa.ok {
		if len(rc.Text) > 7000 {
			t.Errorf("batch is %d bytes, over the limit", len(rc.Text))
		}
		if !strings.Contains(rc.Instruction, "one part of a larger diff") {
			t.Errorf("batch instruction does not say it is partial: %q", rc.Instruction)
		}
	}
	if len(res.Findings) != len(paths) {
		t.Errorf("findings = %d, want %d", len(res.Findings), len(paths))
	}
	if engine.SubagentsDegraded(res.Stats) {
		t.Error("a complete batched review must not be degraded")
	}
}

func TestSmallDiffStaysOnePass(t *testing.T) {
	fa := &sizeLimitedFake{}
	res := runBatchReview(t, fa, batchRepo(t, "a.go", "b.go"), engine.SubagentConfig{})
	if len(fa.ok) != 1 || fa.ok[0].Instruction != "" {
		t.Fatalf("want one plain pass, got %d with instruction %q", len(fa.ok), fa.ok[0].Instruction)
	}
	if _, ok := res.Stats["subagents"]; ok {
		t.Error("a single pass must not report subagent stats")
	}
}

func TestLargeSubagentScopeKeepsItsPromptInEveryBatch(t *testing.T) {
	paths := []string{"api/a.go", "api/b.go", "api/c.go", "web/a.ts"}
	fa := &sizeLimitedFake{}
	runBatchReview(t, fa, batchRepo(t, paths...), engine.SubagentConfig{
		Mode: "always", RequireAll: true, MaxBatchBytes: 4000,
		Agents: []engine.SubagentSpec{{Name: "api", IncludeGlobs: []string{"api/**"}, OperatorPrompt: "api prompt"}},
	})
	wantEachReviewedOnce(t, fa, paths)
	apiPasses := 0
	for _, rc := range fa.ok {
		if strings.Contains(rc.Text, `path="api/`) {
			apiPasses++
			if !strings.Contains(rc.OperatorPrompt, "api prompt") || strings.Contains(rc.Text, `path="web/`) {
				t.Errorf("api batch lost its scope: prompt %q", rc.OperatorPrompt)
			}
		}
	}
	if apiPasses < 2 {
		t.Fatalf("api passes = %d, want at least 2", apiPasses)
	}
}

func TestRejectedPassIsHalvedAndRetried(t *testing.T) {
	paths := numberedPaths(8)
	for _, mode := range []string{"off", "always"} {
		t.Run(mode, func(t *testing.T) {
			fa := &sizeLimitedFake{limit: 7000}
			res := runBatchReview(t, fa, batchRepo(t, paths...), engine.SubagentConfig{Mode: mode, RequireAll: true,
				Agents: []engine.SubagentSpec{{Name: "go", IncludeGlobs: []string{"**/*.go"}}}})
			wantEachReviewedOnce(t, fa, paths)
			if fa.tooBig == 0 {
				t.Fatal("the fake never rejected a pass")
			}
			if engine.SubagentsDegraded(res.Stats) {
				t.Error("a recovered review must not be degraded")
			}
		})
	}
}

func TestOnlyTheFailedBatchCountsAsMissed(t *testing.T) {
	paths := numberedPaths(8)
	fa := &sizeLimitedFake{reject: `path="f03.go"`}
	res := runBatchReview(t, fa, batchRepo(t, paths...), engine.SubagentConfig{RequireAll: false})
	if !engine.SubagentsDegraded(res.Stats) {
		t.Fatal("a missed batch must hold approval, even when subagents are optional")
	}
	missed := 0.0
	for _, item := range res.Stats["subagents"].([]any) {
		if sub := item.(map[string]any); sub["status"] == "failed" {
			missed += sub["files_reviewed"].(float64)
		}
	}
	if missed != 1 || len(fa.reviewed()) != 7 {
		t.Fatalf("missed = %v, reviewed = %d, want 1 and 7", missed, len(fa.reviewed()))
	}
}

func TestReviewStopsAtThePassLimit(t *testing.T) {
	paths := numberedPaths(30)
	fa := &sizeLimitedFake{}
	res := runBatchReview(t, fa, batchRepo(t, paths...), engine.SubagentConfig{MaxBatchBytes: 1, RequireAll: true})
	if len(fa.ok) != 24 {
		t.Fatalf("passes = %d, want 24", len(fa.ok))
	}
	if !engine.SubagentsDegraded(res.Stats) || res.Stats["subagents_failed"] != float64(6) {
		t.Fatalf("files past the limit must count as missed: %v", res.Stats["subagents_failed"])
	}
}
