package engine

import (
	"fmt"

	"github.com/vanducng/miu-cr/internal/engine/diff"
)

// StatFilesUnchanged counts pull request files a follow-up review left out
// because nothing touched them since the last one.
const StatFilesUnchanged = "files_unchanged"

func touchedFiles(selected, delta []diff.Diff) []diff.Diff {
	touched := make(map[string]bool, 2*len(delta))
	for _, d := range delta {
		touched[d.NewPath], touched[d.OldPath] = true, true
	}
	delete(touched, "")
	delete(touched, "/dev/null")
	out := make([]diff.Diff, 0, len(selected))
	for _, d := range selected {
		if touched[d.NewPath] || touched[d.OldPath] {
			out = append(out, d)
		}
	}
	return out
}

func followUpInstruction(unchanged int) string {
	if unchanged == 0 {
		return ""
	}
	return fmt.Sprintf("This is a follow-up review. The diff has only the files changed since the last review; %d other files in this pull request were reviewed before and are not shown. Do not report them as missing. Read them with tools when a changed file depends on them.", unchanged)
}
