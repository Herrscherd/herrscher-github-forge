package github

import (
	"embed"
	"io/fs"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

//go:embed ui
var uiFiles embed.FS

type uiRoot struct{}

func (uiRoot) Open(name string) (fs.File, error) {
	return openEmbedded(uiFiles, "ui", name, "github forge interface")
}

func hostVerbs() []contracts.Cmd {
	return []contracts.Cmd{{Path: []string{"github", "list"}, ReadOnly: true}}
}
