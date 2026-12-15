package github

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vanducng/miu-cr/internal/engine"
)

func TestPathLabelTable(t *testing.T) {
	long := "svc/pkg/models/marts/exports/intermediate/order_export_daily_snapshot.sql"
	got := capPathLabel(long, ":64")
	want := "svc/…/intermediate/order_export_daily_snapshot.sql:64"
	if got != want {
		t.Fatalf("long path = %q, want %q", got, want)
	}

	web := "web/app/src/components/account-login/AccountSessionsOverviewTable.tsx"
	if got := capPathLabel(web, ":64"); got != "web/…/account-login/AccountSessionsOverviewTable.tsx:64" {
		t.Fatalf("web path = %q", got)
	}

	if capPathLabel("pkg/a.go", ":3") != "pkg/a.go:3" {
		t.Fatalf("short path changed: %q", capPathLabel("pkg/a.go", ":3"))
	}

	name := "order_export_daily_snapshot_with_a_very_long_descriptive_name_that_keeps_going.sql"
	longName := capPathLabel("models/"+name, ":7")
	if !strings.Contains(longName, "…") || !strings.HasSuffix(longName, ".sql:7") || strings.Contains(longName, name) {
		t.Fatalf("long file name: %q", longName)
	}
	if utf8.RuneCountInString(longName) > pathLabelCap {
		t.Fatalf("long file name is %d runes", utf8.RuneCountInString(longName))
	}

	exact := strings.Repeat("a", pathLabelCap-len(":1"))
	if capPathLabel(exact, ":1") != exact+":1" {
		t.Fatalf("exactly at the cap was shortened: %q", capPathLabel(exact, ":1"))
	}

	for _, n := range []int{59, 60} {
		base := strings.Repeat("n", n-len(":1"))
		if got := capPathLabel("dir/"+base, ":1"); got != "…/"+base+":1" {
			t.Fatalf("a 2-segment path whose name and line are %d runes must mark the dropped folder: %q", n, got)
		}
	}
	if got := capPathLabel("twenty_char_folder_x/"+strings.Repeat("n", 42)+".go", ":7"); got != "…/"+strings.Repeat("n", 42)+".go:7" {
		t.Fatalf("2-segment path = %q", got)
	}
	if one := "a/" + strings.Repeat("n", 55) + ".go"; capPathLabel(one, ":7") != one+":7" {
		t.Fatalf("a 1-rune folder replaced by …/ must stay the path: %q", capPathLabel(one, ":7"))
	}

	file := "order_export_daily_snapshot.sql"
	longParent := "svc/" + strings.Repeat("p", 40) + "/" + file
	dropped := capPathLabel(longParent, ":64")
	if dropped != "svc/…/"+file+":64" {
		t.Fatalf("long parent was not dropped: %q", dropped)
	}

	three := "internal/github/" + strings.Repeat("n", 42)
	if n := utf8.RuneCountInString(three + ":1250"); n != 63 {
		t.Fatalf("3-segment fixture is %d runes, want 63", n)
	}
	wantThree := "internal/…/" + strings.Repeat("n", 42) + ":1250"
	if got := capPathLabel(three, ":1250"); got != wantThree || utf8.RuneCountInString(got) >= 63 {
		t.Fatalf("3-segment path = %q", got)
	}

	same := "abcdefgh/i/" + strings.Repeat("n", 52) + ".go"
	if got := capPathLabel(same, ":7"); got != same+":7" {
		t.Fatalf("a 1-rune parent replaced by … must stay the path: %q", got)
	}

	one := "web/x/components/" + strings.Repeat("n", 40) + ".tsx"
	if got := capPathLabel(one, ":64"); got != one+":64" {
		t.Fatalf("a 1-rune middle segment replaced by … must stay the path: %q", got)
	}

	threeLong := "internal/github/" + strings.Repeat("n", 52)
	if n := utf8.RuneCountInString(threeLong + ":1250"); n != 73 {
		t.Fatalf("long 3-segment fixture is %d runes, want 73", n)
	}
	wantShort := "internal/…/" + strings.Repeat("n", 52) + ":1250"
	if got := capPathLabel(threeLong, ":1250"); got != wantShort || utf8.RuneCountInString(got) > utf8.RuneCountInString(threeLong+":1250") {
		t.Fatalf("long 3-segment path = %q", got)
	}

	multi := "docs/notes/deep/dir/name/keeps/going/here/and/further/down/the/tree/very_long_document_name.md"
	label := capPathLabel(multi, ":12")
	if !utf8.ValidString(label) || !strings.Contains(label, "…") || !strings.HasSuffix(label, "very_long_document_name.md:12") {
		t.Fatalf("deep label: %q", label)
	}
}

func TestSummaryKeepsTheFullPathTarget(t *testing.T) {
	path := "svc/pkg/models/marts/exports/intermediate/order_export_daily_snapshot.sql"
	info := &PRInfo{Owner: "o", Repo: "r", Number: 1, HeadSHA: "deadbeefcafe", HTMLBase: "https://github.com/o/r"}
	out := RenderSummaryFull(info, nil, nil, 0, nil, nil, SummaryOptions{Ledger: []LedgerEntry{{
		FP: "aaaaaaaaaaaaaaaa", Path: path, Line: 64, Title: "long path", Status: statusOpen, Sev: "medium", FirstSev: "medium",
	}}})
	if !strings.Contains(out, "https://github.com/o/r/blob/deadbeefcafe/"+path+"#L64") {
		t.Fatalf("summary link target lost the full path:\n%s", out)
	}
	if !strings.Contains(out, "svc/…/intermediate/") {
		t.Fatalf("summary label was not the segment form:\n%s", out)
	}
}

func TestEveryPathSiteCapsTheLabel(t *testing.T) {
	path := "svc/pkg/models/marts/exports/intermediate/order_export_daily_snapshot.sql"
	segments := "`svc/…/intermediate/order_export_daily_snapshot.sql:64`"
	nameOnly := "[`order_export_daily_snapshot.sql:64`](<https://github.com/o/r/"
	fullTarget := "blob/deadbeefcafe/" + path + "#L64"
	info := &PRInfo{Owner: "o", Repo: "r", Number: 1, HeadSHA: "deadbeefcafe", HTMLBase: "https://github.com/o/r"}
	f := engine.Finding{File: path, Line: 64, Severity: "high", Title: "t", Rationale: "r", Category: "bug"}
	for name, site := range map[string]struct{ out, want string }{
		"location":        {ledgerLocation(info, LedgerEntry{FP: "aaaaaaaaaaaaaaaa", Path: path, Line: 64}, nil), segments},
		"offdiff finding": {RenderOffDiffComment([]engine.Finding{f}), segments},
		"offdiff carried": {AppendCarriedOffDiff("", []LedgerEntry{{FP: "aaaaaaaaaaaaaaaa", Path: path, Line: 64, Title: "t", Sev: "high"}}), segments},
		"overflow table":  {RenderSummaryFull(info, nil, nil, 1, []engine.Finding{f}, nil, SummaryOptions{}), segments},
		"notice":          {RenderResponseNotice("alice", []NoticeItem{{Path: path, Line: 64, Title: "T", URL: "https://github.com/o/r/pull/1#discussion_r1"}}), nameOnly + "pull/1#discussion_r1>)"},
		"reply":           {replyFileLink(info, path, 64), nameOnly + fullTarget},
	} {
		if !strings.Contains(site.out, site.want) {
			t.Errorf("%s: want %q in:\n%s", name, site.want, site.out)
		}
	}
}

func TestPathLabelKeepsMarkdownIntact(t *testing.T) {
	for _, p := range []string{
		"src/we`ird|dir/[x]/" + strings.Repeat("segment/", 8) + "fi<!--le.go",
		"we`ird|first/mid/dle/par]ent|x/an_unremarkable_but_fairly_long_model_file_name.sql",
		strings.Repeat("d", 20) + "/" + strings.Repeat("x", 40) + "|`[b]`.go",
		"line\nbreak/" + strings.Repeat("y", 60) + ".go",
	} {
		label := capPathLabel(p, ":3")
		if bare := strings.ReplaceAll(label, `\|`, ""); strings.ContainsAny(bare, "`|[]\n") || strings.Contains(label, "<!--") {
			t.Errorf("label breaks markdown: %q", label)
		}
	}
}

func TestPathLabelCapBoundaries(t *testing.T) {
	for _, tc := range []struct {
		parent int
		want   func(parent string) string
	}{
		{54, func(parent string) string { return "ab/…/" + parent + "/model.sql:64" }},
		{55, func(string) string { return "ab/…/model.sql:64" }},
	} {
		parent := strings.Repeat("p", tc.parent)
		if got := capPathLabel("ab/mid/"+parent+"/model.sql", ":64"); got != tc.want(parent) {
			t.Errorf("parent of %d runes: %q (%d runes)", tc.parent, got, utf8.RuneCountInString(got))
		}
	}

	whole := strings.Repeat("n", 55) + ".go"
	if got := capPathLabel("dir/sub/"+whole, ":7"); got != "dir/…/"+whole+":7" {
		t.Errorf("a name and line of exactly %d runes was cut: %q", pathLabelCap, got)
	}
	cut := capPathLabel("dir/sub/"+strings.Repeat("n", 56)+".go", ":7")
	if utf8.RuneCountInString(cut) != pathLabelCap || !strings.HasSuffix(cut, ".go:7") || !strings.Contains(cut, "…") || strings.Contains(cut, "/") {
		t.Errorf("a name and line of %d runes: %q", pathLabelCap+1, cut)
	}
}

func TestPathLabelCapHoldsAfterEscaping(t *testing.T) {
	raw := strings.Repeat("a", pathLabelCap-len(":1")-1) + "|"
	got := capPathLabel(raw, ":1")
	full := mdPathLabel(raw + ":1")
	n := utf8.RuneCountInString(got)
	if n > pathLabelCap || n > utf8.RuneCountInString(full) {
		t.Fatalf("label %q is %d runes, cap %d, escaped path %d", got, n, pathLabelCap, utf8.RuneCountInString(full))
	}
	if strings.Contains(got, "|") && !strings.Contains(got, `\|`) {
		t.Fatalf("pipe was not escaped: %q", got)
	}
	wide := "dir/" + strings.Repeat("p|", 20) + "/" + strings.Repeat("n", 40) + ".go"
	got = capPathLabel(wide, ":7")
	full = mdPathLabel(wide + ":7")
	n = utf8.RuneCountInString(got)
	if n > pathLabelParentCap || n > utf8.RuneCountInString(full) {
		t.Fatalf("wide label %q is %d runes, parent cap %d, escaped path %d", got, n, pathLabelParentCap, utf8.RuneCountInString(full))
	}
}

func TestPathLabelIsNeverLongerThanThePath(t *testing.T) {
	for _, p := range []string{
		"a/b/" + strings.Repeat("n", 58) + ".go",
		"abcdefgh/i/" + strings.Repeat("n", 52) + ".go",
		"aaaaaaaaaaaa/b/" + strings.Repeat("n", 56) + ".sql",
		"x/y/z/" + strings.Repeat("n", 55) + ".go",
		"a/" + strings.Repeat("n", 57) + ".go",
	} {
		if l := capPathLabel(p, ":7"); utf8.RuneCountInString(l) > utf8.RuneCountInString(p+":7") || utf8.RuneCountInString(l) > pathLabelParentCap {
			t.Errorf("label %q is longer than the path %q or the cap", l, p)
		}
	}
}
