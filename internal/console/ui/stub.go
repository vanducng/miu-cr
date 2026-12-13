//go:build !embedui

// Package ui holds the console app's built files. They are embedded only in a
// build with the embedui tag (the release image), so a plain Go build and its
// tests need no Node.
package ui

import "io/fs"

// Files reports that this build carries no console app.
func Files() (fs.FS, bool) { return nil, false }
