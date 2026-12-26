package github

import (
	"context"
	"fmt"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const openPullsQuery = `query($owner: String!, $name: String!, $first: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: OPEN, first: $first, after: $after, orderBy: {field: CREATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        number title url isDraft updatedAt headRefName baseRefName
        author { login }
        labels(first: 100) { nodes { name } }
        assignees(first: 100) { nodes { __typename login ... on User { databaseId } ... on Bot { databaseId } } }
        commits(last: 1) {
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

type openPullsResponse struct {
	Repository *struct {
		PullRequests struct {
			PageInfo pageInfoWire       `json:"pageInfo"`
			Nodes    []openPullNodeWire `json:"nodes"`
		} `json:"pullRequests"`
	} `json:"repository"`
}

type openPullNodeWire struct {
	Number      int                       `json:"number"`
	Title       string                    `json:"title"`
	URL         string                    `json:"url"`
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

func (f *forge) OpenPullRequests(ctx context.Context, repo contracts.ForgeRepoRef, page contracts.PageRequest) (contracts.Page[contracts.PullRequestSummary], error) {
	if err := f.checkRepo(repo); err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	limit, err := pageLimit(page)
	if err != nil {
		return contracts.Page[contracts.PullRequestSummary]{}, err
	}
	variables := map[string]any{
		"owner":       repo.Namespace(),
		"name":        repo.Name(),
		"first":       limit,
		afterVariable: cursorVariable(page.Cursor),
	}
	var response openPullsResponse
	if err := f.graphQL(ctx, openPullsQuery, variables, &response); err != nil {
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

func pullSummariesOf(nodes []openPullNodeWire, repo contracts.ForgeRepoRef) ([]contracts.PullRequestSummary, error) {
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

func (n openPullNodeWire) toSummary(repo contracts.ForgeRepoRef) (contracts.PullRequestSummary, error) {
	ref, err := contracts.NewPullRequestRef(repo, n.Number)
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
	checks, err := n.checkState(repo)
	if err != nil {
		return contracts.PullRequestSummary{}, fmt.Errorf("pull request %d checks: %w", n.Number, err)
	}
	return contracts.NewPullRequestSummary(contracts.PullRequestFields{
		Ref:       ref,
		Title:     n.Title,
		URL:       n.URL,
		Head:      head,
		Base:      base,
		Draft:     n.IsDraft,
		Author:    n.authorLogin(),
		UpdatedAt: n.UpdatedAt,
		Labels:    n.labelNames(),
		Assignees: n.assigneeActors(),
		Checks:    checks,
	})
}

func (n openPullNodeWire) authorLogin() string {
	if n.Author == nil {
		return ""
	}
	return n.Author.Login
}

func (n openPullNodeWire) labelNames() []string {
	names := make([]string, 0, len(n.Labels.Nodes))
	for _, label := range n.Labels.Nodes {
		names = append(names, label.Name)
	}
	return names
}

func (n openPullNodeWire) assigneeActors() []contracts.ForgeActor {
	actors := make([]contracts.ForgeActor, 0, len(n.Assignees.Nodes))
	for _, assignee := range n.Assignees.Nodes {
		actors = append(actors, actorWire{Login: assignee.Login, ID: assignee.DatabaseID, Type: assignee.TypeName}.forgeActor(""))
	}
	return actors
}

func (n openPullNodeWire) checkState(repo contracts.ForgeRepoRef) (contracts.ChecksState, error) {
	if len(n.Commits.Nodes) == 0 {
		return contracts.ChecksUnknown, nil
	}
	head := n.Commits.Nodes[len(n.Commits.Nodes)-1].Commit
	if head.StatusCheckRollup == nil {
		return contracts.ChecksNone, nil
	}
	if head.StatusCheckRollup.Contexts.PageInfo.HasNextPage {
		return contracts.ChecksUnknown, nil
	}
	commit, err := contracts.ParseCommitSHA(head.OID)
	if err != nil {
		return contracts.ChecksUnknown, err
	}
	contexts := head.StatusCheckRollup.Contexts.Nodes
	checks := make([]contracts.Check, 0, len(contexts))
	for _, node := range contexts {
		check, err := node.toCheck(repo, commit)
		if err != nil {
			return contracts.ChecksUnknown, err
		}
		checks = append(checks, check)
	}
	return contracts.SummarizeChecks(checks), nil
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
