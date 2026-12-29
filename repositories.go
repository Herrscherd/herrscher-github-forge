package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Herrscherd/herrscher-contracts/forge"
)

const (
	repoAffiliation = "owner,collaborator,organization_member"
	repoSortName    = "full_name"
	repoDirection   = "asc"
)

type repoListWire struct {
	Owner         userWire `json:"owner"`
	Name          string   `json:"name"`
	CloneURL      string   `json:"clone_url"`
	Description   *string  `json:"description"`
	Private       bool     `json:"private"`
	Archived      bool     `json:"archived"`
	DefaultBranch string   `json:"default_branch"`
}

func (f *githubForge) Repositories(ctx context.Context, page forge.PageRequest) (forge.Page[forge.Repo], error) {
	limit, err := pageLimit(page)
	if err != nil {
		return forge.Page[forge.Repo]{}, err
	}
	number, err := pageNumber(page.Cursor)
	if err != nil {
		return forge.Page[forge.Repo]{}, err
	}
	values := url.Values{}
	values.Set("affiliation", repoAffiliation)
	values.Set("sort", repoSortName)
	values.Set("direction", repoDirection)
	values.Set("per_page", strconv.Itoa(limit))
	values.Set("page", strconv.Itoa(number))
	spec := request{method: http.MethodGet, target: f.restURL(values, "user", "repos")}
	var items []forge.Repo
	var next forge.PageCursor
	exchangeErr := f.exchange(ctx, spec, func(_ forge.Token, resp *http.Response) error {
		var wires []repoListWire
		if err := decodeJSON(resp.Body, &wires); err != nil {
			return err
		}
		var listErr error
		items, listErr = f.listedRepos(wires)
		if listErr != nil {
			return listErr
		}
		var cursorErr error
		next, cursorErr = nextPageCursor(resp.Header.Get(headerLink))
		return cursorErr
	})
	if exchangeErr != nil {
		return forge.Page[forge.Repo]{}, exchangeErr
	}
	return forge.Page[forge.Repo]{Items: items, Next: next}, nil
}

func (f *githubForge) listedRepos(wires []repoListWire) ([]forge.Repo, error) {
	repos := make([]forge.Repo, 0, len(wires))
	for _, wire := range wires {
		repo, err := f.listedRepo(wire)
		if errors.Is(err, errRefusedRepo) {
			continue
		}
		if err != nil {
			return nil, err
		}
		repos = append(repos, repo)
	}
	return repos, nil
}

func (f *githubForge) listedRepo(wire repoListWire) (forge.Repo, error) {
	repo, err := forge.ParseRepoRef(f.host.String() + "/" + wire.Owner.Login + "/" + wire.Name)
	if err != nil {
		return forge.Repo{}, refusedRepo(err)
	}
	branch, err := branchOf(wire.DefaultBranch)
	if err != nil {
		return forge.Repo{}, refusedRepo(err)
	}
	listed, err := forge.NewRepo(f.host, forge.RepoFields{
		Repo:          repo,
		CloneURL:      wire.CloneURL,
		Description:   descriptionOf(wire.Description),
		Private:       wire.Private,
		Archived:      wire.Archived,
		DefaultBranch: branch,
	})
	if err != nil {
		return forge.Repo{}, refusedRepo(err)
	}
	return listed, nil
}

func refusedRepo(err error) error {
	return fmt.Errorf("%w: %w", errRefusedRepo, err)
}

func branchOf(text string) (forge.BranchName, error) {
	if text == "" {
		return forge.BranchName{}, nil
	}
	return forge.ParseBranchName(text)
}

func descriptionOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
