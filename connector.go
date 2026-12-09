package github

import (
	"context"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	settingHost    = "host"
	installPage    = deviceBase + "/apps/herrscher-for-github/installations/new"
	revokePageBase = deviceBase + "/settings/connections/applications/"
)

// Connector declares the github connector family: one instance is one forge
// connection, whose authorised repositories are its folders.
func Connector() *contracts.Connector {
	return contracts.NewConnector(kind, []contracts.ConnectorKind{connectionKind()}, buildConnection)
}

func connectionKind() contracts.ConnectorKind {
	return contracts.ConnectorKind{
		Name:        kind,
		Help:        "github.kind." + kind,
		SignIn:      contracts.SignInInteractive,
		Interactive: signInDevice,
		Renewal:     contracts.OAuthEndpoint{TokenURL: deviceBase + deviceGrantPath, ClientID: deviceClientID},
		HostSetting: settingHost,
		DefaultHost: publicHost,
		Pages: contracts.ConnectorPages{
			Install: installPage,
			Revoke:  revokePageBase + deviceClientID,
		},
		Settings: []contracts.ConnectorSetting{{
			Key:  settingHost,
			Help: "github.setting.host",
		}},
	}
}

type connection struct{}

func buildConnection(_ context.Context, _ contracts.ConnectorConfig, _ contracts.ConnectorSecrets) (connection, error) {
	return connection{}, nil
}
