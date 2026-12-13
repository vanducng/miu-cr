package context

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "config", "user.email", "t@example.com")
	runGit(t, repo, "config", "user.name", "T")
	runGit(t, repo, "config", "commit.gpgsign", "false")
	return repo
}

func writeFile(t *testing.T, repo, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func commit(t *testing.T, repo, msg string) string {
	t.Helper()
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-q", "-m", msg)
	out, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestReadRange_Cap500(t *testing.T) {
	repo := initRepo(t)
	var b strings.Builder
	for i := 1; i <= 800; i++ {
		b.WriteString("line")
		b.WriteString("\n")
	}
	writeFile(t, repo, "big.txt", b.String())
	sha := commit(t, repo, "big")

	out, err := ReadRange(context.Background(), repo, sha, "big.txt", 1, 0, gitcmd.New())
	if err != nil {
		t.Fatalf("ReadRange: %v", err)
	}
	got := strings.Count(out, "\n")
	if got != readRangeMaxCap {
		t.Fatalf("expected %d lines, got %d", readRangeMaxCap, got)
	}
	if !strings.HasPrefix(out, "1|line\n") {
		t.Fatalf("bad first line: %q", out[:20])
	}
	if !strings.Contains(out, "500|line\n") {
		t.Fatalf("expected line 500 present")
	}
	if strings.Contains(out, "501|") {
		t.Fatalf("line 501 must be capped out")
	}
}

func TestReadRange_SameRevision_CommitMode(t *testing.T) {
	repo := initRepo(t)
	writeFile(t, repo, "f.go", "package main\nfunc Old() {}\n")
	sha := commit(t, repo, "v1")

	// Edit the worktree AFTER the commit; it must NOT leak into the reviewed read.
	writeFile(t, repo, "f.go", "package main\nfunc Leaked() {}\n")

	out, err := ReadRange(context.Background(), repo, sha, "f.go", 1, 10, gitcmd.New())
	if err != nil {
		t.Fatalf("ReadRange: %v", err)
	}
	if !strings.Contains(out, "Old()") {
		t.Fatalf("expected reviewed-revision content, got %q", out)
	}
	if strings.Contains(out, "Leaked") {
		t.Fatalf("worktree edit leaked into reviewed read: %q", out)
	}
}

func TestGrep_SameRevision_CommitMode(t *testing.T) {
	repo := initRepo(t)
	writeFile(t, repo, "f.go", "package main\nvar Token = \"committed\"\n")
	sha := commit(t, repo, "v1")

	writeFile(t, repo, "f.go", "package main\nvar Token = \"worktree\"\n")

	out, err := Grep(context.Background(), repo, sha, "Token", gitcmd.New())
	if err != nil {
		t.Fatalf("Grep: %v", err)
	}
	if !strings.Contains(out, "committed") {
		t.Fatalf("expected committed content, got %q", out)
	}
	if strings.Contains(out, "worktree") {
		t.Fatalf("worktree edit leaked into grep: %q", out)
	}
	if !strings.Contains(out, "File: f.go") {
		t.Fatalf("expected file-grouped output, got %q", out)
	}
}

func TestGrep_FileScoped(t *testing.T) {
	repo := initRepo(t)
	writeFile(t, repo, "f.go", "package main\nvar Token = \"wanted\"\n")
	writeFile(t, repo, "other.go", "package main\nvar Token = \"other\"\n")
	sha := commit(t, repo, "v1")

	out, err := Grep(context.Background(), repo, sha, "Token", gitcmd.New(), "f.go")
	if err != nil {
		t.Fatalf("Grep: %v", err)
	}
	if !strings.Contains(out, "wanted") {
		t.Fatalf("expected scoped match, got %q", out)
	}
	if strings.Contains(out, "other") || strings.Contains(out, "File: other.go") {
		t.Fatalf("file-scoped grep leaked sibling match: %q", out)
	}
}

func TestGrep_FileScoped_StagedMode(t *testing.T) {
	repo := initRepo(t)
	writeFile(t, repo, "f.go", "package main\nvar Token = \"wanted\"\n")
	writeFile(t, repo, "other.go", "package main\nvar Token = \"other\"\n")
	runGit(t, repo, "add", "-A")

	out, err := Grep(context.Background(), repo, "", "Token", gitcmd.New(), "f.go")
	if err != nil {
		t.Fatalf("Grep: %v", err)
	}
	if !strings.Contains(out, "wanted") {
		t.Fatalf("expected scoped staged match, got %q", out)
	}
	if strings.Contains(out, "other") || strings.Contains(out, "File: other.go") {
		t.Fatalf("file-scoped staged grep leaked sibling match: %q", out)
	}
}

func TestGrep_StagedMode_ReadsIndexNotWorktree(t *testing.T) {
	repo := initRepo(t)
	writeFile(t, repo, "f.go", "package main\nvar Marker = \"staged\"\n")
	runGit(t, repo, "add", "-A") // stage into index (rev == "" path)

	// Edit the worktree AFTER staging; with rg on PATH this used to leak.
	writeFile(t, repo, "f.go", "package main\nvar Marker = \"worktree\"\n")

	if _, err := exec.LookPath("rg"); err != nil {
		t.Logf("rg not on PATH; staged grep must still read the index")
	}

	out, err := Grep(context.Background(), repo, "", "Marker", gitcmd.New())
	if err != nil {
		t.Fatalf("Grep: %v", err)
	}
	if !strings.Contains(out, "staged") {
		t.Fatalf("expected staged index content, got %q", out)
	}
	if strings.Contains(out, "worktree") {
		t.Fatalf("worktree edit leaked into staged grep: %q", out)
	}
	if !strings.Contains(out, "File: f.go") {
		t.Fatalf("expected file-grouped output, got %q", out)
	}
}

func TestGrepCutsAMultiMegabyteOneLineFile(t *testing.T) {
	repo := initRepo(t)
	line := strings.Repeat("x", 3<<20) + "timeZone" + strings.Repeat("y", 3<<20)
	writeFile(t, repo, "bundle.js", line+"\n")
	writeFile(t, repo, "app.js", "const timeZone = 'UTC'\n")
	sha := commit(t, repo, "bundle")
	out, err := Grep(context.Background(), repo, sha, "timeZone", gitcmd.New())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > 2*grepLineMaxBytes+200 {
		t.Fatalf("grep returned %d bytes", len(out))
	}
	if !strings.Contains(out, "1|…x") || !strings.Contains(out, "xtimeZoney") || !strings.Contains(out, "y… [line cut") {
		t.Fatalf("the cut line lost the match: %q", out)
	}
	if !strings.Contains(out, "[line cut: 6291464 bytes]") || !strings.Contains(out, "1|const timeZone = 'UTC'") {
		t.Fatalf("output = %q", out)
	}
}

func TestGrepSkipsSourceMapsAndMinifiedFilesUnlessNamed(t *testing.T) {
	repo := initRepo(t)
	big := strings.Repeat("timeZone,", 1<<20)
	for _, name := range []string{"vendor.js.map", "vendor.min.js", "theme.min.css", "lib.min.mjs"} {
		writeFile(t, repo, name, big+"\n")
	}
	writeFile(t, repo, "src.js", "let timeZone\n")
	sha := commit(t, repo, "assets")
	out, err := Grep(context.Background(), repo, sha, "timeZone", gitcmd.New())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "File: vendor") || strings.Contains(out, "File: theme") || strings.Contains(out, "File: lib") || !strings.Contains(out, "File: src.js") {
		t.Fatalf("generated files were searched: %q", out)
	}
	named, err := Grep(context.Background(), repo, sha, "timeZone", gitcmd.New(), "vendor.js.map")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(named, "File: vendor.js.map") || len(named) > grepLineMaxBytes+200 {
		t.Fatalf("a named source map was not searched or not cut: %d bytes", len(named))
	}
	staged, err := Grep(context.Background(), repo, "", "timeZone", gitcmd.New())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(staged, "File: vendor") || !strings.Contains(staged, "File: src.js") {
		t.Fatalf("staged grep searched generated files: %q", staged)
	}
}

func TestGrepStopsAtItsTotalByteBudget(t *testing.T) {
	repo := initRepo(t)
	row := strings.Repeat("a", 300) + " needle\n"
	for i := 0; i < 20; i++ {
		writeFile(t, repo, fmt.Sprintf("f%02d.txt", i), strings.Repeat(row, 50))
	}
	sha := commit(t, repo, "many")
	out, err := Grep(context.Background(), repo, sha, "needle", gitcmd.New())
	if err != nil {
		t.Fatal(err)
	}
	body, marker, ok := strings.Cut(out, "[grep output truncated at ")
	if !ok || len(body) > grepMaxBytes {
		t.Fatalf("no budget stop: %d bytes", len(out))
	}
	shown := strings.Count(body, " needle\n")
	files := 20 - strings.Count(body, "File: ") + 1
	if !strings.Contains(marker, fmt.Sprintf("%d more matching lines in %d files", 1000-shown, files)) || !strings.Contains(marker, "Pass file to narrow the search") {
		t.Fatalf("marker = %q (shown %d)", marker, shown)
	}
}

func TestGrepSnippetKeepsALineAtTheLimit(t *testing.T) {
	at := strings.Repeat("a", grepLineMaxBytes-6) + "needle"
	if got := grepSnippet(at, "needle"); got != at {
		t.Fatalf("a %d-byte line was cut: %q", len(at), got)
	}
	over := at + "b"
	if got := grepSnippet(over, "needle"); !strings.HasSuffix(got, fmt.Sprintf(" [line cut: %d bytes]", len(over))) {
		t.Fatalf("a %d-byte line was not cut: %q", len(over), got)
	}
}

func TestFormatGrepKeepsARowThatFillsTheBudgetExactly(t *testing.T) {
	const rows = 200
	var raw strings.Builder
	used := len(fmt.Sprintf("File: a.txt\nMatch lines: %d\n", rows+1))
	n := 1
	for ; ; n++ {
		row := fmt.Sprintf("%d|%s\n", n, strings.Repeat("x", 300))
		if grepMaxBytes-used-len(row) < 10 {
			break
		}
		used += len(row)
		raw.WriteString(fmt.Sprintf("a.txt:%d:%s\n", n, strings.Repeat("x", 300)))
	}
	last := grepMaxBytes - used - len(fmt.Sprintf("%d|\n", n))
	raw.WriteString(fmt.Sprintf("a.txt:%d:%s\n", n, strings.Repeat("y", last)))
	for i := n + 1; i <= rows+1; i++ {
		raw.WriteString(fmt.Sprintf("a.txt:%d:z\n", i))
	}
	out := formatGrep(raw.String(), "q")
	body, marker, ok := strings.Cut(out, "[grep output truncated at ")
	if !ok || len(body) != grepMaxBytes || !strings.Contains(marker, fmt.Sprintf("%d more matching lines in 1 files", rows+1-n)) {
		t.Fatalf("body %d bytes, marker %q", len(body), marker)
	}
}

func TestGrepNamesGeneratedFilesItSkipped(t *testing.T) {
	repo := initRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "public", "js"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "app.js", "let timeZone\n")
	writeFile(t, repo, "public/js/dist.min.js", "var timeZone=1\n")
	writeFile(t, repo, "public/js/dist.js.map", "{\"timeZone\":1}\n")
	writeFile(t, repo, "public/js/other.min.js", "var x=1\n")
	sha := commit(t, repo, "assets")
	const both = "[skipped 2 matching generated files (*.map, *.min.*): public/js/dist.js.map, public/js/dist.min.js. Name a file or glob to search them.]\n"
	const minJS = "[skipped 1 matching generated files (*.map, *.min.*): public/js/dist.min.js. Name a file or glob to search them.]\n"
	for _, tc := range []struct {
		name, rev string
		paths     []string
		want      string
	}{
		{"whole revision", sha, nil, both},
		{"staged", "", nil, both},
		{"a directory", sha, []string{"public"}, both},
		{"a directory with a slash", sha, []string{"public/"}, both},
		{"a recursive glob", sha, []string{"public/**"}, both},
		{"a glob of one folder", sha, []string{"public/js/*"}, both},
		{"a glob by extension", sha, []string{"*.js"}, minJS},
		{"a named map", sha, []string{"public/js/dist.js.map"}, ""},
		{"an ordinary file", sha, []string{"app.js"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Grep(context.Background(), repo, tc.rev, "timeZone", gitcmd.New(), tc.paths...)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if i := strings.Index(out, "[skipped "); i >= 0 {
				got = out[i:]
			}
			if got != tc.want {
				t.Fatalf("skip line = %q, want %q", got, tc.want)
			}
		})
	}
	scoped, err := Grep(context.Background(), repo, sha, "timeZone=1", gitcmd.New(), "public/**")
	if err != nil {
		t.Fatal(err)
	}
	if scoped != "[skipped 1 matching generated files (*.map, *.min.*): public/js/dist.min.js. Name a file or glob to search them.]\n" {
		t.Fatalf("a glob-scoped search lost the skip line: %q", scoped)
	}
	only, err := Grep(context.Background(), repo, sha, "timeZone=1", gitcmd.New())
	if err != nil {
		t.Fatal(err)
	}
	if only != "[skipped 1 matching generated files (*.map, *.min.*): public/js/dist.min.js. Name a file or glob to search them.]\n" {
		t.Fatalf("a match only in generated files read as no match: %q", only)
	}
}

func TestSkippedLineNamesAtMostFiveFiles(t *testing.T) {
	got := skippedLine([]string{"a.map", "b.map", "c.map", "d.map", "e.map", "f.map", "g.map"})
	if got != "[skipped 7 matching generated files (*.map, *.min.*): a.map, b.map, c.map, d.map, e.map and 2 more. Name a file or glob to search them.]\n" {
		t.Fatalf("got %q", got)
	}
	if skippedLine(nil) != "" {
		t.Fatal("a line without skipped files")
	}
}

func TestGrepNamesSkippedFilesWithQuotedNames(t *testing.T) {
	repo := initRepo(t)
	writeFile(t, repo, "café.min.js", "var timeZone=1\n")
	writeFile(t, repo, "tab\tname.js.map", "{\"timeZone\":1}\n")
	sha := commit(t, repo, "quoted")
	for _, rev := range []string{sha, ""} {
		out, err := Grep(context.Background(), repo, rev, "timeZone", gitcmd.New())
		if err != nil {
			t.Fatal(err)
		}
		if out != "[skipped 2 matching generated files (*.map, *.min.*): café.min.js, tab\tname.js.map. Name a file or glob to search them.]\n" {
			t.Fatalf("rev %q: %q", rev, out)
		}
	}
}
