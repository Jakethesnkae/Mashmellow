// Package web holds the interface, built into the programs.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var static embed.FS

// The console's program is built first, see the Makefile.
//
//go:embed console
var console embed.FS

// Files is the interface shared by the apps and the browser console.
func Files() fs.FS { return sub(static, "static") }

// Console is what only the sync server serves.
func Console() fs.FS { return sub(console, "console") }

func sub(f embed.FS, dir string) fs.FS {
	s, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return s
}
