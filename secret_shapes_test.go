package github

import (
	"slices"
	"testing"

	"github.com/Herrscherd/herrscher-contracts/plugin"
)

func TestRegisteredPluginDeclaresTheGitHubTokenShapes(t *testing.T) {
	want := []plugin.SecretShape{{Prefix: "ghp_"}, {Prefix: "gho_"}, {Prefix: "ghu_"}, {Prefix: "ghs_"}, {Prefix: "ghr_"}, {Prefix: "github_pat_"}}
	var found bool
	for _, declared := range plugin.Default.Forges() {
		if declared.Manifest.Kind != kind {
			continue
		}
		found = true
		if !slices.Equal(declared.SecretShapes, want) {
			t.Fatalf("SecretShapes = %v, want %v", declared.SecretShapes, want)
		}
	}
	if !found {
		t.Fatal("kind github is not registered as a forge")
	}
}
