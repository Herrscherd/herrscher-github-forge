package github

import (
	"testing"
)

func TestTheConnectionDeclaresItsPagesAndItsDefaultHost(t *testing.T) {
	if err := Connector().Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	kind := connectionKind()
	if kind.DefaultHost != publicHost {
		t.Errorf("default host = %q, want %q", kind.DefaultHost, publicHost)
	}
	if want := "https://github.com/apps/herrscher-for-github/installations/new"; kind.Pages.Install != want {
		t.Errorf("install page = %q, want %q", kind.Pages.Install, want)
	}
	if want := "https://github.com/settings/connections/applications/" + deviceClientID; kind.Pages.Revoke != want {
		t.Errorf("revoke page = %q, want %q", kind.Pages.Revoke, want)
	}
	host, err := kind.ForgeHostOf(nil)
	if err != nil || host.String() != publicHost {
		t.Errorf("ForgeHostOf(nil) = %q, err = %v, want %q", host.String(), err, publicHost)
	}
}
