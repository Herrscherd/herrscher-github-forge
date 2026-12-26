package github

import (
	"context"
	"fmt"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const pullListingQuery = `query($owner: String!, $name: String!, $first: Int!, $after: String, $states: [PullRequestState!]!, $withChecks: Boolean!) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: $states, first: $first, after: $after, orderBy: {field: UPDATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        number title url state isDraft updatedAt headRefName baseRefName
        author { login }
        labels(first: 100) { nodes { name } }
        assignees(first: 100) { nodes { __typename login ... on User { databaseId } ... on Bot { databaseId } } }
        commits(last: 1) @include(if: $withChecks) {
          nodes {
            commit {
              oid
              statusCheckRollup {
                contexts(first: 100) {
                  pageInfo { hasNextPage }
                  nodes {
                    __typename
                    ... on CheckRun { name status conclusion }
                    ... on StatusContext { context state }
                  }
                }
              }
            }
          }
        }
      }
    }
  }
}`

type pullListingResponse struct {
	Repository *struct {
		PullRequests struct {
			PageInfo pageInfoWire   `json:"pageInfo"`
			Nodes    []pullNodeWire `json:"nodes"`
		} `json:"pullRequests"`
	} `json:"repository"`
}

type pullNodeWire struct {
	Number      int                       `json:"number"`
	Title       string                    `json:"title"`
	URL         string                    `json:"url"`
	State       string                    `json:"state"`
	IsDraft     bool                      `json:"isDraft"`
	UpdatedAt   time.Time                 `json:"updatedAt"`
	HeadRefName string                    `json:"headRefName"`
	BaseRefName string                    `json:"baseRefName"`
	Author      *loginWire                `json:"author"`
	Labels      nodesWire[labelWire]      `json:"labels"`
	Assignees   nodesWire[assigneeWire]   `json:"assignees"`
	Commits     nodesWire[headCommitWire] `json:"commits"`
}

type nodesWire[T any] struct {
	Nodes []T `json:"nodes"`
}

type loginWire struct {
	Login string `json:"login"`
}

type assigneeWire struct {
	TypeName   string `json:"__typename"`
	Login      string `json:"login"`
	DatabaseID int64  `json:"databaseId"`
}

type headCommitWire struct {
	Commit struct {
		OID               string           `json:"oid"`
		StatusCheckRollup *checkRollupWire `json:"statusCheckRollup"`
	} `json:"commit"`
}

type checkRollupWire struct {
	Contexts struct {
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
		Nodes []rollupContextWire `json:"nodes"`
	} `json:"contexts"`
}

type rollupContextWire struct {
	TypeName   string `json:"__typename"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Context    string `json:"context"`
	State      string `json:"state"`
}

func (f *forge) PullRequests(ctx context.Context, repo contracts.ForgeRepoRef, query contracts.PullRequestQuery, page contracts.PageRequest) (contracts.Page[contracts.PullRequestSummary], error) {
	if err := f.checkRepo(repo); err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	if err := query.Validate(); err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	limit, err := pageLimit(page)
	if err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	listed := query.Listed()
	stateNames, err := graphQLPullStateNames(listed)
	if err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	variables := map[string]any{
		"owner":       repo.Namespace(),
		"name":        repo.Name(),
		"first":       limit,
		afterVariable: cursorVariable(page.Cursor),
		"states":      stateNames,
		"withChecks":  checksAsked(listed),
	}
	var response pullListingResponse
	err = f.graphQL(ctx, pullListingQuery, variables, &response)
	if err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	if response.Repository == nil {
		return contracts.Page[contracts.PullRequestSummary]{}, fmt.Errorf("pull requests of %s: %w", repo, contracts.ErrForgeNotFound)
	}
	listing := response.Repository.PullRequests
	items, err := pullSummariesOf(listing.Nodes, repo)
	if err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	return contracts.Page[contracts.PullRequestSummary]{Items: items, Next: listing.PageInfo.cursor()}, nil
}

func graphQLPullStateNames(states []contracts.PullRequestState) ([]string, error) {
	names := make([]string, 0, len(states))
	for index := range states {
		name, err := graphQLPullStateName(states[index])
		if err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

func graphQLPullStateName(state contracts.PullRequestState) (string, error) {
	switch state {
	case contracts.PullRequestOpen:
		return "OPEN", nil
	case contracts.PullRequestClosed:
		return "CLOSED", nil
	case contracts.PullRequestMerged:
		return "MERGED", nil
	}
	return "", fmt.Errorf("pull request state %d: %w", int(state), contracts.ErrInvalidPullRequestQuery)
}

func pullStateOf(name string) (contracts.PullRequestState, error) {
	switch name {
	case "OPEN":
		return contracts.PullRequestOpen, nil
	case "CLOSED":
		return contracts.PullRequestClosed, nil
	case "MERGED":
		return contracts.PullRequestMerged, nil
	}
	return 0, fmt.Errorf("pull request state %s: %w", quotedValue(name), errUnexpectedValue)
}

func checksAsked(listed []contracts.PullRequestState) bool {
	return len(listed) == 1 && listed[0] == contracts.PullRequestOpen
}

func pullSummariesOf(nodes []pullNodeWire, repo contracts.ForgeRepoRef) ([]contracts.PullRequestSummary, error) {
	items := make([]contracts.PullRequestSummary, 0, len(nodes))
	for index := range nodes {
		summary, err := nodes[index].toSummary(repo)
		if err != nil {
			return nil, err
		}
		items = append(items, summary)
	}
	return items, nil
}

func (n pullNodeWire) toSummary(repo contracts.ForgeRepoRef) (contracts.PullRequestSummary, error) {
	ref, err := contracts.NewPullRequestRef(repo, n.Number)
	if err != nil {
		return contracts.PullRequestSummary{}, fmt.Errorf("pull request %d: %w", n.Number, err)
	}
	state, err := pullStateOf(n.State)
	if err != nil {
		return contracts.PullRequestSummary{}, fmt.Errorf("pull request %d: %w", n.Number, err)
	}
	head, err := branchOf(n.HeadRefName)
	if err != nil {
		return contracts.PullRequestSummary{}, fmt.Errorf("pull request %d head: %w", n.Number, err)
	}
	base, err := branchOf(n.BaseRefName)
	if err != nil {
		return contracts.PullRequestSummary{}, fmt.Errorf("pull request %d base: %w", n.Number, err)
	}
	return contracts.NewPullRequestSummary(contracts.PullRequestFields{
		Ref:       ref,
		Title:     n.Title,
		URL:       n.URL,
		State:     state,
		Head:      head,
		Base:      base,
		Draft:     n.IsDraft,
		Author:    n.authorLogin(),
		UpdatedAt: n.UpdatedAt,
		Labels:    n.labelNames(),
		Assignees: n.assigneeActors(),
		Checks:    n.checkState(repo),
	})
}

func (n pullNodeWire) authorLogin() string {
	if n.Author == nil {
		return ""
	}
	return n.Author.Login
}

func (n pullNodeWire) labelNames() []string {
	names := make([]string, 0, len(n.Labels.Nodes))
	for _, label := range n.Labels.Nodes {
		names = append(names, label.Name)
	}
	return names
}

func (n pullNodeWire) assigneeActors() []contracts.ForgeActor {
	actors := make([]contracts.ForgeActor, 0, len(n.Assignees.Nodes))
	for _, assignee := range n.Assignees.Nodes {
		actors = append(actors, actorWire{Login: assignee.Login, ID: assignee.DatabaseID, Type: assignee.TypeName}.forgeActor(""))
	}
	return actors
}

func (n pullNodeWire) checkState(repo contracts.ForgeRepoRef) contracts.ChecksState {
	if len(n.Commits.Nodes) == 0 {
		return contracts.ChecksUnknown
	}
	head := n.Commits.Nodes[len(n.Commits.Nodes)-1].Commit
	if head.StatusCheckRollup == nil {
		return contracts.ChecksNone
	}
	if head.StatusCheckRollup.Contexts.PageInfo.HasNextPage {
		return contracts.ChecksUnknown
	}
	commit, err := contracts.ParseCommitSHA(head.OID)
	if err != nil {
		return contracts.ChecksUnknown
	}
	contexts := head.StatusCheckRollup.Contexts.Nodes
	checks := make([]contracts.Check, 0, len(contexts))
	for _, node := range contexts {
		check, err := node.toCheck(repo, commit)
		if err != nil {
			return contracts.ChecksUnknown
		}
		checks = append(checks, check)
	}
	return contracts.SummarizeChecks(checks)
}

func (c rollupContextWire) toCheck(repo contracts.ForgeRepoRef, commit contracts.CommitSHA) (contracts.Check, error) {
	switch c.TypeName {
	case "CheckRun":
		return checkRunCheck(repo, commit, checkRunFacts{name: c.Name, status: c.Status, conclusion: c.Conclusion})
	case "StatusContext":
		return statusCheck(commit, c.Context, c.State, "", 0)
	}
	return contracts.Check{}, fmt.Errorf("rollup context %s: %w", quotedValue(c.TypeName), errUnexpectedValue)
}
