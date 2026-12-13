//go:build embedui

package ui

import (
	"io/fs"
	"testing"
)

func TestTheEmbeddedAppHasItsIndex(t *testing.T) {
	files, ok := Files()
	if !ok {
		t.Fatal("an embedui build returned no app")
	}
	if _, err := fs.Stat(files, "index.html"); err != nil {
		t.Fatalf("index.html: %v", err)
	}
}
