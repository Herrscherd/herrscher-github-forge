package github

import (
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
	"github.com/Herrscherd/herrscher-contracts/i18n"
	"github.com/Herrscherd/herrscher-contracts/plugin"
)

func TestRegisteredAsAConnectorFamilyOfTheForgeKind(t *testing.T) {
	var found bool
	for _, declaration := range plugin.Default.Connectors() {
		if declaration.Manifest.Kind != kind {
			continue
		}
		found = true
		if declaration.Manifest.Category != contracts.CategoryForge {
			t.Errorf("category = %v, want forge", declaration.Manifest.Category)
		}
		if declaration.Connector.Family() != kind {
			t.Errorf("family = %q, want %q", declaration.Connector.Family(), kind)
		}
	}
	if !found {
		t.Fatal("kind github declares no connector family")
	}
}

func TestConnectorPassesTheDeclarationChecks(t *testing.T) {
	connectortest.CheckConnectorDeclarations(t, Connector())
}

func TestEveryHelpKeyOfTheConnectorHasATextInTheCatalog(t *testing.T) {
	catalog, err := i18n.NewCatalog(nil, localeRoot{})
	if err != nil {
		t.Fatal(err)
	}
	for _, declared := range Connector().Kinds() {
		if !catalog.Has(declared.Help) {
			t.Errorf("kind %q: the help key %q has no text", declared.Name, declared.Help)
		}
		for _, setting := range declared.Settings {
			if !catalog.Has(setting.Help) {
				t.Errorf("setting %q: the help key %q has no text", setting.Key, setting.Help)
			}
		}
	}
}
