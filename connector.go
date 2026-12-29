package github

import (
	"context"

	"github.com/Herrscherd/herrscher-contracts/connector"
)

const (
	settingHost    = "host"
	installPage    = deviceBase + "/apps/herrscher-for-github/installations/new"
	revokePageBase = deviceBase + "/settings/connections/applications/"
)

// Connector declares the github connector family: one instance is one forge
// connection, whose authorised repositories are its folders.
func Connector() *connector.Connector {
	return connector.New(kind, []connector.Kind{connectionKind()}, buildConnection)
}

func connectionKind() connector.Kind {
	return connector.Kind{
		Name:        kind,
		Help:        "github.kind." + kind,
		SignIn:      connector.SignInInteractive,
		Interactive: signInDevice,
		Renewal:     connector.OAuthEndpoint{TokenURL: deviceBase + deviceGrantPath, ClientID: deviceClientID},
		HostSetting: settingHost,
		DefaultHost: publicHost,
		Pages: connector.Pages{
			Install: installPage,
			Revoke:  revokePageBase + deviceClientID,
		},
		Settings: []connector.Setting{{
			Key:  settingHost,
			Help: "github.setting.host",
		}},
	}
}

type connection struct{}

func buildConnection(_ context.Context, _ connector.Config, _ connector.Secrets) (connection, error) {
	return connection{}, nil
}
