package github

import (
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
	"github.com/Herrscherd/herrscher-contracts/i18n"
)

func TestRegisteredAsAConnectorFamilyOfTheForgeKind(t *testing.T) {
	var found bool
	for _, plugin := range contracts.Default.Connectors() {
		if plugin.Manifest.Kind != kind {
			continue
		}
		found = true
		if plugin.Manifest.Category != contracts.CategoryForge {
			t.Errorf("category = %v, want forge", plugin.Manifest.Category)
		}
		if plugin.Connector.Family() != kind {
			t.Errorf("family = %q, want %q", plugin.Connector.Family(), kind)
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
