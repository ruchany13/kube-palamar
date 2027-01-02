// Package web embeds the static UIs, so a single binary is all a tool needs.
package web

import (
	"embed"
	"io/fs"
)

//go:embed kit hfm kvm pgp bgm palamar
var files embed.FS

// Sub returns one UI directory ("kit", "hfm", "kvm", "pgp", "bgm" or "palamar").
func Sub(dir string) fs.FS {
	sub, err := fs.Sub(files, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
