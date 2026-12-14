package github

import (
	"embed"
	"io/fs"
)

//go:embed locales
var localeFiles embed.FS

type localeRoot struct{}

func (localeRoot) Open(name string) (fs.File, error) {
	return openEmbedded(localeFiles, "locales", name, "github forge locales")
}
