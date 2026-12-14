package github

import (
	"embed"
	"io/fs"
)

//go:embed ui
var uiFiles embed.FS

type uiRoot struct{}

func (uiRoot) Open(name string) (fs.File, error) {
	return openEmbedded(uiFiles, "ui", name, "github forge interface")
}
