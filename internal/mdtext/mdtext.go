// Package mdtext escapes untrusted text for GitHub Markdown.
package mdtext

import (
	"regexp"
	"strings"
)

// Inline escapes text for one line of Markdown so emphasis, code, links, tables, headings, HTML and mentions stay literal.
func Inline(s string) string {
	s = EscapeAtRefs(strings.Join(strings.Fields(s), " "))
	s = strings.NewReplacer(
		"<", "&lt;", ">", "&gt;", "`", "\\`", "[", "\\[", "]", "\\]", "*", "\\*", "_", "\\_", "|", "\\|", "#", "\\#",
	).Replace(s)
	return NeutralizeMentions(s)
}

// Prose keeps Markdown formatting but neutralises HTML, code fences and mentions.
func Prose(s string) string {
	s = proseEscaper.Replace(s)
	s = fenceRe.ReplaceAllStringFunc(s, func(run string) string {
		return strings.Repeat("\\`", len(run))
	})
	return NeutralizeMentions(EscapeAtRefs(s))
}

var (
	proseEscaper = strings.NewReplacer("<", "&lt;", ">", "&gt;")
	atRefRe      = regexp.MustCompile(`&(#0*64;|#[xX]0*40;|commat;)`)
	fenceRe      = regexp.MustCompile("`{3,}")
)

// EscapeAtRefs keeps an HTML reference to @ from rendering as one.
func EscapeAtRefs(s string) string {
	return atRefRe.ReplaceAllString(s, "&amp;$1")
}

// NeutralizeMentions puts a zero-width space after each @ that GitHub would read as a mention.
func NeutralizeMentions(s string) string {
	if !strings.Contains(s, "@") {
		return s
	}
	var b strings.Builder
	prev := rune(-1)
	for i, r := range s {
		b.WriteRune(r)
		if r == '@' && mentionMayFollow(prev) && !strings.HasPrefix(s[i+1:], "\u200b") {
			b.WriteString("\u200b")
		}
		prev = r
	}
	return b.String()
}

func mentionMayFollow(prev rune) bool {
	return !(prev >= '0' && prev <= '9' || prev >= 'a' && prev <= 'z' || prev >= 'A' && prev <= 'Z')
}
