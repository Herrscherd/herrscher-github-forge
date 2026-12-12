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

func interfaceVerbs() []contracts.Cmd {
	connector := Connector()
	family := connector.Family()
	verbs := []contracts.Cmd{{Path: []string{family, "list"}, ReadOnly: true}}
	for _, spec := range connector.Operations() {
		verbs = append(verbs, contracts.Cmd{Path: []string{family, spec.Name}, ReadOnly: spec.Effect == contracts.EffectRead})
	}
	return verbs
}
