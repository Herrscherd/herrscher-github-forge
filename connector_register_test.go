package github

import (
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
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
