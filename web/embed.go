// Package web embeds the static UIs, so a single binary is all a tool needs.
package web

import (
	"embed"
	"io/fs"
)

//go:embed kit hfm kvm pgp
var files embed.FS

// Sub returns one UI directory ("kit", "hfm" or "kvm").
func Sub(dir string) fs.FS {
	sub, err := fs.Sub(files, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
