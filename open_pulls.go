package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const pullStateOpenQuery = "open"

func (w pullWire) toSummary(repo contracts.ForgeRepoRef) (contracts.PullRequestSummary, error) {
	ref, err := contracts.NewPullRequestRef(repo, w.Number)
	if err != nil {
		return contracts.PullRequestSummary{}, fmt.Errorf("pull request %d: %w", w.Number, err)
	}
	head, err := branchOf(w.Head.Ref)
	if err != nil {
		return contracts.PullRequestSummary{}, fmt.Errorf("pull request %d head: %w", w.Number, err)
	}
	base, err := branchOf(w.Base.Ref)
	if err != nil {
		return contracts.PullRequestSummary{}, fmt.Errorf("pull request %d base: %w", w.Number, err)
	}
	return contracts.NewPullRequestSummary(ref, w.Title, w.HTMLURL, head, base, w.Draft, w.User.Login)
}

func (f *forge) OpenPullRequests(ctx context.Context, repo contracts.ForgeRepoRef, page contracts.PageRequest) (contracts.Page[contracts.PullRequestSummary], error) {
	if err := f.checkRepo(repo); err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	limit, err := pageLimit(page)
	if err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	number, err := pageNumber(page.Cursor)
	if err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	values := url.Values{}
	values.Set("state", pullStateOpenQuery)
	values.Set("per_page", strconv.Itoa(limit))
	values.Set("page", strconv.Itoa(number))
	spec := request{method: http.MethodGet, target: f.repoURL(repo, values, "pulls")}
	var items []contracts.PullRequestSummary
	var next contracts.PageCursor
	exchangeErr := f.exchange(ctx, spec, func(_ contracts.ForgeToken, resp *http.Response) error {
		var wires []pullWire
		if err := decodeJSON(resp.Body, &wires); err != nil {
			return err
		}
		decoded, err := pullSummariesOf(wires, repo)
		if err != nil {
			return err
		}
		items = decoded
		var cursorErr error
		next, cursorErr = nextPageCursor(resp.Header.Get(headerLink))
		return cursorErr
	})
	if exchangeErr != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, exchangeErr
	}
	return contracts.Page[contracts.PullRequestSummary]{Items: items, Next: next}, nil
}

func pullSummariesOf(wires []pullWire, repo contracts.ForgeRepoRef) ([]contracts.PullRequestSummary, error) {
	items := make([]contracts.PullRequestSummary, 0, len(wires))
	for index := range wires {
		summary, err := wires[index].toSummary(repo)
		if err != nil {
			return nil, err
		}
		items = append(items, summary)
	}
	return items, nil
}
