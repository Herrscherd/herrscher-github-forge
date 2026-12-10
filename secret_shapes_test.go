package github

import (
	"slices"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func TestRegisteredPluginDeclaresTheGitHubTokenShapes(t *testing.T) {
	want := []contracts.SecretShape{{Prefix: "ghp_"}, {Prefix: "gho_"}, {Prefix: "ghu_"}, {Prefix: "ghs_"}, {Prefix: "ghr_"}, {Prefix: "github_pat_"}}
	var found bool
	for _, plugin := range contracts.Default.Forges() {
		if plugin.Manifest.Kind != kind {
			continue
		}
		found = true
		if !slices.Equal(plugin.SecretShapes, want) {
			t.Fatalf("SecretShapes = %v, want %v", plugin.SecretShapes, want)
		}
	}
	if !found {
		t.Fatal("kind github is not registered as a forge")
	}
}
