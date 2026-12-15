package github

import (
	"regexp"
	"strings"
	"testing"
)

func TestCopiedTextMentionsNobody(t *testing.T) {
	live := regexp.MustCompile(`(^|[^A-Za-z0-9])@[A-Za-z0-9]`)
	for name, text := range map[string]string{
		"inline": mdInline("rule from @someone, mail a@b.example"),
		"prose":  mdProse("ping @someone about it"),
		"entity": mdInline("see &#64;someone"),
	} {
		if m := live.FindString(text); m != "" {
			t.Errorf("%s keeps a live mention %q: %q", name, m, text)
		}
		if name == "entity" {
			if strings.Contains(text, "&#64;") {
				t.Errorf("%s still decodes to @: %q", name, text)
			}
			continue
		}
		if !strings.Contains(text, "@\u200b") {
			t.Errorf("%s lost the @: %q", name, text)
		}
	}
	if mdInline("mail a@b.example") != "mail a@b.example" && strings.Contains(mdInline("mail a@b.example"), "\u200b") {
		t.Fatalf("an email was treated as a mention: %q", mdInline("mail a@b.example"))
	}
}

func TestTheAuthorMentionStays(t *testing.T) {
	got := RenderResponseNotice("octocat", []NoticeItem{{Path: "a.go", Line: 1, Title: "ask @someone"}})
	if !strings.Contains(got, "@octocat ") {
		t.Errorf("the author mention is gone: %q", got)
	}
	if strings.Contains(got, "@someone") && !strings.Contains(got, "@\u200bsomeone") {
		t.Errorf("a finding title mentions someone: %q", got)
	}
}
