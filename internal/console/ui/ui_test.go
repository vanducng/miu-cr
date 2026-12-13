//go:build !embedui

package ui

import "testing"

func TestAPlainBuildCarriesNoApp(t *testing.T) {
	if files, ok := Files(); ok || files != nil {
		t.Fatal("a build without the embedui tag returned app files")
	}
}
