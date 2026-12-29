package github

import (
	"context"
	"net"
	"net/http"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/forge"
	"github.com/Herrscherd/herrscher-contracts/plugin"
)

const (
	kind        = "github"
	identityKey = "github.user"
	forgeName   = "GitHub"
)

const (
	dialTimeout           = 30 * time.Second
	tlsHandshakeTimeout   = 10 * time.Second
	responseHeaderTimeout = 30 * time.Second
	idleConnTimeout       = 90 * time.Second
)

func init() {
	plugin.Register(pluginDeclaration())
}

func pluginDeclaration() plugin.Plugin {
	return plugin.Plugin{
		Manifest: manifest(),
		Forge: func(_ context.Context, _ contracts.PluginConfig, host contracts.ForgeHost, creds forge.Credentials) (forge.Forge, error) {
			return newForgeFor(host, creds)
		},
		ForgeDeclaration: declaration(),
		SecretShapes:     secretShapes(),
		Connector:        Connector(),
		Catalog:          localeRoot{},
		UI:               uiRoot{},
	}
}

func declaration() *forge.Declaration {
	return &forge.Declaration{Name: forgeName, IdentityKey: identityKey, Webhook: issueWebhook()}
}

func secretShapes() []plugin.SecretShape {
	return []plugin.SecretShape{
		{Prefix: "ghp_"},
		{Prefix: "gho_"},
		{Prefix: "ghu_"},
		{Prefix: "ghs_"},
		{Prefix: "ghr_"},
		{Prefix: "github_pat_"},
	}
}

func manifest() contracts.Manifest {
	return contracts.Manifest{Kind: kind, Category: contracts.CategoryForge}
}

func newTransport() *http.Transport {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if standard, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = standard.Clone()
	}
	transport.DialContext = (&net.Dialer{Timeout: dialTimeout}).DialContext
	transport.TLSHandshakeTimeout = tlsHandshakeTimeout
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	transport.IdleConnTimeout = idleConnTimeout
	return transport
}

func newPluginClient() *http.Client {
	return &http.Client{Transport: newTransport()}
}

func newForgeFor(host contracts.ForgeHost, creds forge.Credentials) (forge.Forge, error) {
	if host == (contracts.ForgeHost{}) {
		return nil, contracts.ErrInvalidForgeHost
	}
	if creds == nil {
		return nil, errNoCredentials
	}
	api, err := endpointsFor(host)
	if err != nil {
		return nil, err
	}
	return newForge(host, creds, api, newPluginClient(), time.Now), nil
}
