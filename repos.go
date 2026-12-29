package github

import (
	"context"
	"net/http"
	"strings"

	"github.com/Herrscherd/herrscher-contracts/forge"
)

type userWire struct {
	Login string `json:"login"`
}

type permissionsWire struct {
	Admin    bool `json:"admin"`
	Maintain bool `json:"maintain"`
	Push     bool `json:"push"`
	Triage   bool `json:"triage"`
	Pull     bool `json:"pull"`
}

type repoWire struct {
	Permissions permissionsWire `json:"permissions"`
}

func (p permissionsWire) repoPermission() forge.RepoPermission {
	switch {
	case p.Admin:
		return forge.PermissionAdmin
	case p.Maintain:
		return forge.PermissionMaintain
	case p.Push:
		return forge.PermissionWrite
	case p.Triage:
		return forge.PermissionTriage
	case p.Pull:
		return forge.PermissionRead
	}
	return forge.PermissionNone
}

func (f *githubForge) Connection(ctx context.Context) (forge.Connection, error) {
	var connection forge.Connection
	spec := request{method: http.MethodGet, target: f.restURL(nil, "user")}
	err := f.exchange(ctx, spec, func(token forge.Token, resp *http.Response) error {
		var user userWire
		if err := decodeJSON(resp.Body, &user); err != nil {
			return err
		}
		connection = forge.Connection{
			Login:       user.Login,
			Source:      token.Source(),
			Permissions: scopesOf(resp.Header.Get(headerOAuthScopes)),
			RateLimit:   readRateLimit(resp.Header),
		}
		return nil
	})
	return connection, err
}

func scopesOf(header string) []string {
	var scopes []string
	for _, scope := range strings.Split(header, ",") {
		if trimmed := strings.TrimSpace(scope); trimmed != "" {
			scopes = append(scopes, trimmed)
		}
	}
	return scopes
}

func (f *githubForge) RepoAccess(ctx context.Context, repo forge.RepoRef) (forge.RepoPermission, error) {
	if err := f.checkRepo(repo); err != nil {
		return forge.PermissionNone, err
	}
	var repository repoWire
	if err := f.getJSON(ctx, f.repoURL(repo, nil), &repository); err != nil {
		return forge.PermissionNone, err
	}
	return repository.Permissions.repoPermission(), nil
}
