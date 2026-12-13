// Package context builds the deterministic review context the agent sees:
// diff hunks plus grep expansion and read-surrounding-code, all read from the
// reviewed revision (never the live working tree).
package context

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
)

const (
	grepMaxCount     = 100
	grepLineMaxBytes = 400
	grepMaxBytes     = 48 << 10
	grepSkippedNamed = 5
	readRangeMaxCap  = 500
)

var grepSkippedSuffixes = []string{".map", ".min.js", ".min.mjs", ".min.css"}

// Grep searches the reviewed revision for a fixed-string pattern via `git grep`.
// An empty rev means the staged index (git grep --cached). Output is grouped by
// file with "N|line" rows; results are bounded by grepMaxCount per file, each
// line is cut to grepLineMaxBytes around the match and the whole output to
// grepMaxBytes. Source maps and minified files are skipped unless a path names one.
func Grep(ctx context.Context, repoDir, rev, pattern string, runner *gitcmd.Runner, paths ...string) (string, error) {
	if strings.TrimSpace(pattern) == "" {
		return "", nil
	}
	if runner == nil {
		runner = gitcmd.New()
	}
	paths = cleanPathspecs(paths)
	out, err := gitGrep(ctx, repoDir, rev, pattern, runner, grepPathspecs(paths))
	if err != nil {
		return "", err
	}
	formatted := formatGrep(out, pattern)
	skipped, err := skippedGeneratedFiles(ctx, repoDir, rev, pattern, runner, paths)
	if err != nil {
		return "", err
	}
	return formatted + skippedLine(skipped), nil
}

// gitGrep runs `git grep -n -F --max-count <N>` against the reviewed revision
// (or the staged index via --cached when rev is empty). All M1 modes are
// revision-pinned, so the live working tree is never searched.
func gitGrep(ctx context.Context, repoDir, rev, pattern string, runner *gitcmd.Runner, paths []string) (string, error) {
	args := []string{"--no-pager", "grep", "-n", "-F", "--no-color", "--max-count", strconv.Itoa(grepMaxCount)}
	if rev == "" {
		args = append(args, "--cached", "-e", pattern)
		if len(paths) > 0 {
			args = append(args, "--")
			args = append(args, paths...)
		}
		out, err := runner.Output(ctx, repoDir, args...)
		return string(out), grepErr(err, string(out))
	}
	args = append(args, "-e", pattern, "--end-of-options", rev)
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}
	out, err := runner.Output(ctx, repoDir, args...)
	return string(out), grepErr(err, string(out))
}

func cleanPathspecs(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func grepPathspecs(paths []string) []string {
	for _, p := range paths {
		if generatedPath(p) {
			return paths
		}
	}
	for _, s := range grepSkippedSuffixes {
		paths = append(paths, ":(exclude)*"+s)
	}
	return paths
}

func generatedPath(p string) bool {
	for _, s := range grepSkippedSuffixes {
		if strings.HasSuffix(p, s) {
			return true
		}
	}
	return false
}

func skippedLine(files []string) string {
	if len(files) == 0 {
		return ""
	}
	named := files
	if len(named) > grepSkippedNamed {
		named = named[:grepSkippedNamed]
	}
	list := strings.Join(named, ", ")
	if more := len(files) - len(named); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return fmt.Sprintf("[skipped %d matching generated files (*.map, *.min.*): %s. Name a file or glob to search them.]\n", len(files), list)
}

func skippedGeneratedFiles(ctx context.Context, repoDir, rev, pattern string, runner *gitcmd.Runner, paths []string) ([]string, error) {
	for _, p := range paths {
		if generatedPath(p) {
			return nil, nil
		}
	}
	specs := paths
	if len(specs) == 0 {
		for _, s := range grepSkippedSuffixes {
			specs = append(specs, "*"+s)
		}
	}
	args := []string{"--no-pager", "grep", "-l", "-z", "-F", "--no-color", "-e", pattern}
	if rev == "" {
		args = append(args, "--cached")
	} else {
		args = append(args, "--end-of-options", rev)
	}
	args = append(args, "--")
	args = append(args, specs...)
	out, err := runner.Output(ctx, repoDir, args...)
	if err := grepErr(err, string(out)); err != nil {
		return nil, err
	}
	var files []string
	for _, ln := range strings.Split(string(out), "\x00") {
		if ln = strings.TrimPrefix(ln, rev+":"); generatedPath(ln) {
			files = append(files, ln)
		}
	}
	return files, nil
}

// grepErr treats grep's exit-1 (no matches) as success.
func grepErr(err error, out string) error {
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return nil
	}
	if out != "" {
		return nil
	}
	return err
}

// formatGrep regroups "rev:file:line:content" or "file:line:content" rows into
// per-file blocks of "N|line", stopping with a marker once grepMaxBytes is used.
func formatGrep(raw, pattern string) string {
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	type match struct {
		num     int
		content string
	}
	byFile := map[string][]match{}
	var order []string
	for _, ln := range lines {
		if ln == "" {
			continue
		}
		file, num, content, ok := splitGrepLine(ln)
		if !ok {
			continue
		}
		if _, seen := byFile[file]; !seen {
			order = append(order, file)
		}
		byFile[file] = append(byFile[file], match{num, content})
	}
	var sb strings.Builder
	for fi, file := range order {
		ms := byFile[file]
		sb.WriteString(fmt.Sprintf("File: %s\nMatch lines: %d\n", file, len(ms)))
		for mi, m := range ms {
			row := fmt.Sprintf("%d|%s\n", m.num, grepSnippet(m.content, pattern))
			if sb.Len()+len(row) > grepMaxBytes {
				lines := len(ms) - mi
				for _, rest := range order[fi+1:] {
					lines += len(byFile[rest])
				}
				sb.WriteString(fmt.Sprintf("[grep output truncated at %d bytes: %d more matching lines in %d files not shown. Pass file to narrow the search.]\n", grepMaxBytes, lines, len(order)-fi))
				return sb.String()
			}
			sb.WriteString(row)
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func grepSnippet(line, pattern string) string {
	if len(line) <= grepLineMaxBytes {
		return line
	}
	at := strings.Index(line, pattern)
	if at < 0 {
		at = 0
	}
	start := at - (grepLineMaxBytes-len(pattern))/2
	if start < 0 {
		start = 0
	}
	end := start + grepLineMaxBytes
	if end > len(line) {
		end = len(line)
		start = max(0, end-grepLineMaxBytes)
	}
	for start > 0 && !utf8.RuneStart(line[start]) {
		start--
	}
	for end < len(line) && !utf8.RuneStart(line[end]) {
		end++
	}
	out := line[start:end]
	if start > 0 {
		out = "…" + out
	}
	if end < len(line) {
		out += "…"
	}
	return out + fmt.Sprintf(" [line cut: %d bytes]", len(line))
}

// splitGrepLine parses "file:line:content"; a leading "rev:file:line:content"
// (git grep at a revision) is detected when the second-to-last numeric field is
// the line number.
func splitGrepLine(ln string) (file string, num int, content string, ok bool) {
	for splitN := 3; splitN <= 4; splitN++ {
		parts := strings.SplitN(ln, ":", splitN)
		if len(parts) < splitN {
			continue
		}
		n, err := strconv.Atoi(parts[splitN-2])
		if err != nil {
			continue
		}
		file = parts[splitN-3]
		num = n
		content = parts[splitN-1]
		return file, num, content, true
	}
	return "", 0, "", false
}

// ReadRange reads lines [start,end] of path at the reviewed revision and returns
// them formatted "N|line". An empty rev reads the staged index blob. The window
// is capped at readRangeMaxCap lines.
func ReadRange(ctx context.Context, repoDir, rev, path string, start, end int, runner *gitcmd.Runner) (string, error) {
	if runner == nil {
		runner = gitcmd.New()
	}
	if start <= 0 {
		start = 1
	}
	if end <= 0 || end < start {
		end = start + readRangeMaxCap - 1
	}
	if end-start+1 > readRangeMaxCap {
		end = start + readRangeMaxCap - 1
	}
	blob, err := runner.ShowBlob(ctx, repoDir, rev, path)
	if err != nil {
		return "", fmt.Errorf("read %s at ref %q: %w", path, rev, err)
	}
	all := strings.Split(string(blob), "\n")
	if len(all) > 0 && all[len(all)-1] == "" {
		all = all[:len(all)-1]
	}
	var sb strings.Builder
	for i := start; i <= end && i <= len(all); i++ {
		sb.WriteString(fmt.Sprintf("%d|%s\n", i, all[i-1]))
	}
	return sb.String(), nil
}
