package github

import (
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

const pathLabelCap = 60

const pathLabelParentCap = 72

// capPathLabel shortens a path for a table cell. Length is measured after mdPathLabel, which grows pipes and comment markers.
func capPathLabel(filePath, lineSuffix string) string {
	filePath = mdPathLabel(filePath)
	lineSuffix = mdPathLabel(lineSuffix)
	full := filePath + lineSuffix
	if utf8.RuneCountInString(full) <= pathLabelCap {
		return full
	}
	base := pathBase(filePath)
	name := base + lineSuffix
	if utf8.RuneCountInString(name) > pathLabelCap {
		return shorterLabel(full, ellipsisName(base, lineSuffix))
	}
	segs := strings.Split(filePath, "/")
	if len(segs) == 2 {
		return shorterLabel(full, "…/"+name)
	}
	first := segs[0]
	parent := segs[len(segs)-2]
	candidates := []string{first + "/…/" + name, "…/" + parent + "/" + name}
	if len(segs) > 3 {
		candidates = append([]string{first + "/…/" + parent + "/" + name}, candidates...)
	}
	label := "…/" + name
	for _, c := range candidates {
		if utf8.RuneCountInString(c) <= pathLabelParentCap {
			label = c
			break
		}
	}
	return shorterLabel(full, label)
}

func shorterLabel(full, label string) string {
	if utf8.RuneCountInString(label) >= utf8.RuneCountInString(full) {
		return full
	}
	return label
}

func ellipsisName(base, lineSuffix string) string {
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	tail := ext + lineSuffix
	budget := pathLabelCap - utf8.RuneCountInString(tail) - 1
	if budget < 1 {
		return takeRunes(base+lineSuffix, pathLabelCap-1) + "…"
	}
	left := (budget + 1) / 2
	right := budget - left
	return takeRunes(stem, left) + "…" + takeLastRunes(stem, right) + tail
}

func takeRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	i := 0
	for k := range s {
		if i == n {
			return s[:k]
		}
		i++
	}
	return s
}

func takeLastRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if n >= len(r) {
		return s
	}
	return string(r[len(r)-n:])
}

func lineSuffix(line int) string {
	if line <= 0 {
		return ""
	}
	return ":" + strconv.Itoa(line)
}
