package github

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestAPathLabelNeverPassesSeventyTwoRunesAndDropsALongFirstFolderWhole(t *testing.T) {
	model := "fairly_long_model_or_component_name.go"
	longFirst := "very_long_first_directory_name"
	name52 := strings.Repeat("n", 49) + ".go"
	name40 := strings.Repeat("n", 37) + ".go"
	cases := []struct {
		name, path, want string
	}{
		{"long first folder, 4 segments", longFirst + "/sub/dir/" + model, "…/dir/" + model + ":64"},
		{"long first folder, 3 segments", longFirst + "/dir/" + model, "…/dir/" + model + ":64"},
		{"no folder fits", strings.Repeat("f", 60) + "/" + strings.Repeat("m", 60) + "/" + name40, "…/" + name40 + ":64"},
		{"first/…/name at exactly 72 keeps the first folder", strings.Repeat("f", 14) + "/mid/" + name52, strings.Repeat("f", 14) + "/…/" + name52 + ":64"},
		{"first/…/name at 73 drops the first folder", strings.Repeat("f", 15) + "/mid/" + name52, "…/mid/" + name52 + ":64"},
		{"a label no shorter than the path keeps the path", strings.Repeat("f", 30) + "/a/b/" + strings.Repeat("n", 27) + ".go", strings.Repeat("f", 30) + "/a/b/" + strings.Repeat("n", 27) + ".go:64"},
	}
	for _, c := range cases {
		got := capPathLabel(c.path, ":64")
		if got != c.want {
			t.Errorf("%s: got %q (%d runes), want %q", c.name, got, utf8.RuneCountInString(got), c.want)
		}
		if n := utf8.RuneCountInString(got); n > pathLabelParentCap {
			t.Errorf("%s: label is %d runes, over %d", c.name, n, pathLabelParentCap)
		}
	}
}
