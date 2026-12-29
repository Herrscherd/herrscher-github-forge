package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Herrscherd/herrscher-contracts/forge"
)

const (
	issueStateOpen   = "open"
	issueStateClosed = "closed"

	issueSortCreated   = "created"
	issueSortUpdated   = "updated"
	sortAscending      = "asc"
	sortDescending     = "desc"
	issueSinceWidening = time.Second
)

type labelWire struct {
	Name string `json:"name"`
}

type issueWire struct {
	Number            int         `json:"number"`
	Title             string      `json:"title"`
	Body              string      `json:"body"`
	HTMLURL           string      `json:"html_url"`
	State             string      `json:"state"`
	AuthorAssociation string      `json:"author_association"`
	User              actorWire   `json:"user"`
	Labels            []labelWire `json:"labels"`
	Assignees         []actorWire `json:"assignees"`
	CreatedAt         time.Time   `json:"created_at"`
	UpdatedAt         time.Time   `json:"updated_at"`
	PullRequest       *struct{}   `json:"pull_request"`
}

func (i issueWire) toIssue(repo forge.RepoRef) (forge.Issue, error) {
	ref, err := forge.NewIssueRef(repo, i.Number)
	if err != nil {
		return forge.Issue{}, fmt.Errorf("issue %d: %w", i.Number, err)
	}
	state, err := issueStateOf(i.State)
	if err != nil {
		return forge.Issue{}, err
	}
	labels := make([]string, 0, len(i.Labels))
	for _, label := range i.Labels {
		labels = append(labels, label.Name)
	}
	return forge.Issue{
		Ref:           ref,
		Title:         i.Title,
		Body:          i.Body,
		URL:           i.HTMLURL,
		Author:        i.User.forgeActor(i.AuthorAssociation),
		Labels:        labels,
		Assignees:     assigneesOf(i.Assignees),
		State:         state,
		CreatedAt:     i.CreatedAt,
		UpdatedAt:     i.UpdatedAt,
		IsPullRequest: i.PullRequest != nil,
	}, nil
}

func assigneesOf(wires []actorWire) []forge.Actor {
	actors := make([]forge.Actor, 0, len(wires))
	for _, wire := range wires {
		actors = append(actors, wire.forgeActor(""))
	}
	return actors
}

func issueStateOf(text string) (forge.IssueState, error) {
	switch text {
	case issueStateOpen:
		return forge.IssueOpen, nil
	case issueStateClosed:
		return forge.IssueClosed, nil
	}
	return forge.IssueStateUnknown, fmt.Errorf("%q: %w", text, errUnknownIssueState)
}

func issueStateName(state forge.IssueState) (string, error) {
	switch state {
	case forge.IssueOpen:
		return issueStateOpen, nil
	case forge.IssueClosed:
		return issueStateClosed, nil
	case forge.IssueStateUnknown:
	}
	return "", fmt.Errorf("%s: %w", state, errUnknownIssueState)
}

func issueSortName(sort forge.IssueSort) string {
	switch sort {
	case forge.IssueSortCreated:
		return issueSortCreated
	case forge.IssueSortUpdated:
		return issueSortUpdated
	case forge.IssueSortDefault:
	}
	return ""
}

func sortDirectionName(direction forge.SortDirection) string {
	switch direction {
	case forge.SortAscending:
		return sortAscending
	case forge.SortDescending:
		return sortDescending
	case forge.SortDirectionDefault:
	}
	return ""
}

func (f *githubForge) Issue(ctx context.Context, ref forge.IssueRef) (forge.Issue, error) {
	if err := f.checkRepo(ref.Repo()); err != nil {
		return forge.Issue{}, err
	}
	var wire issueWire
	if err := f.getJSON(ctx, f.repoURL(ref.Repo(), nil, "issues", strconv.Itoa(ref.Number())), &wire); err != nil {
		return forge.Issue{}, err
	}
	if wire.PullRequest != nil {
		return forge.Issue{}, fmt.Errorf("issue %d of %s: %w: %w", ref.Number(), ref.Repo(), ErrNamesPullRequest, forge.ErrNotFound)
	}
	return wire.toIssue(ref.Repo())
}

func checkLabels(labels []string) error {
	for _, label := range labels {
		if strings.Contains(label, ",") {
			return fmt.Errorf("label %q: %w: %w", label, ErrInvalidLabel, forge.ErrUnsupportedIssueFilter)
		}
		if strings.TrimSpace(label) == "" {
			return fmt.Errorf("label %q is empty: %w: %w", label, ErrInvalidLabel, forge.ErrUnsupportedIssueFilter)
		}
	}
	return nil
}

func issuesOf(wires []issueWire, repo forge.RepoRef, updatedSince time.Time) ([]forge.Issue, error) {
	items := make([]forge.Issue, 0, len(wires))
	secondBound := updatedSince.Truncate(time.Second)
	for index := range wires {
		issue, err := wires[index].toIssue(repo)
		if err != nil {
			return nil, err
		}
		if !updatedSince.IsZero() && issue.UpdatedAt.Before(secondBound) {
			continue
		}
		items = append(items, issue)
	}
	return items, nil
}

func (f *githubForge) issuesURL(repo forge.RepoRef, query forge.IssueQuery, limit, number int) (*url.URL, error) {
	state, err := issueStateName(query.Listed())
	if err != nil {
		return nil, err
	}
	if err := checkLabels(query.Labels); err != nil {
		return nil, err
	}
	values := url.Values{}
	values.Set("state", state)
	if len(query.Labels) > 0 {
		values.Set("labels", strings.Join(query.Labels, ","))
	}
	if !query.Mentioned.IsZero() {
		values.Set("mentioned", query.Mentioned.String())
	}
	if !query.UpdatedSince.IsZero() {
		values.Set("since", query.UpdatedSince.Add(-issueSinceWidening).UTC().Format(time.RFC3339))
	}
	if sort := issueSortName(query.Sort); sort != "" {
		values.Set("sort", sort)
	}
	if direction := sortDirectionName(query.Direction); direction != "" {
		values.Set("direction", direction)
	}
	values.Set("per_page", strconv.Itoa(limit))
	values.Set("page", strconv.Itoa(number))
	return f.repoURL(repo, values, "issues"), nil
}

func (f *githubForge) Issues(ctx context.Context, repo forge.RepoRef, query forge.IssueQuery, page forge.PageRequest) (forge.Page[forge.Issue], error) {
	listing, err := f.IssuesSince(ctx, repo, query, page, "")
	if err != nil {
		return forge.Page[forge.Issue]{}, err
	}
	return listing.Page, nil
}

func (f *githubForge) IssuesSince(ctx context.Context, repo forge.RepoRef, query forge.IssueQuery, page forge.PageRequest, since forge.Revision) (forge.IssueListing, error) {
	if err := f.checkRepo(repo); err != nil {
		return forge.IssueListing{}, err
	}
	if err := query.Validate(); err != nil {
		return forge.IssueListing{}, err
	}
	spec, err := f.issuesRequest(repo, query, page, since)
	if err != nil {
		return forge.IssueListing{}, err
	}
	var listing forge.IssueListing
	unchanged := false
	exchangeErr := f.exchange(ctx, spec, func(_ forge.Token, resp *http.Response) error {
		if resp.StatusCode == http.StatusNotModified {
			unchanged = true
			return nil
		}
		decoded, err := decodeIssueListing(resp, repo, query, page)
		listing = decoded
		return err
	})
	if exchangeErr != nil {
		return forge.IssueListing{}, exchangeErr
	}
	if unchanged {
		return forge.IssueListing{}, fmt.Errorf("issues of %s: %w", repo, forge.ErrNotModified)
	}
	return listing, nil
}

func (f *githubForge) issuesRequest(repo forge.RepoRef, query forge.IssueQuery, page forge.PageRequest, since forge.Revision) (request, error) {
	limit, err := pageLimit(page)
	if err != nil {
		return request{}, err
	}
	number, err := pageNumber(page.Cursor)
	if err != nil {
		return request{}, err
	}
	target, err := f.issuesURL(repo, query, limit, number)
	if err != nil {
		return request{}, err
	}
	spec := request{method: http.MethodGet, target: target}
	if etag, bound := forge.IssueListingETag(since, repo, query, page); bound {
		spec.ifNoneMatch = etag
	}
	return spec, nil
}

func decodeIssueListing(resp *http.Response, repo forge.RepoRef, query forge.IssueQuery, page forge.PageRequest) (forge.IssueListing, error) {
	var wires []issueWire
	if err := decodeJSON(resp.Body, &wires); err != nil {
		return forge.IssueListing{}, err
	}
	items, err := issuesOf(wires, repo, query.UpdatedSince)
	if err != nil {
		return forge.IssueListing{}, err
	}
	next, err := nextPageCursor(resp.Header.Get(headerLink))
	if err != nil {
		return forge.IssueListing{}, err
	}
	return forge.IssueListing{
		Page:     forge.Page[forge.Issue]{Items: items, Next: next},
		Revision: forge.IssueListingRevision(repo, query, page, resp.Header.Get(headerETag)),
	}, nil
}

type issueCreateWire struct {
	Title  string   `json:"title"`
	Body   string   `json:"body,omitempty"`
	Labels []string `json:"labels,omitempty"`
}

type commentWire struct {
	Body string `json:"body"`
}

func (f *githubForge) OpenIssue(ctx context.Context, draft forge.IssueDraft) (forge.Issue, error) {
	if err := f.checkRepo(draft.Repo); err != nil {
		return forge.Issue{}, err
	}
	if strings.TrimSpace(draft.Title) == "" {
		return forge.Issue{}, forge.ErrEmptyIssueTitle
	}
	payload, err := encodeJSON(issueCreateWire{Title: draft.Title, Body: draft.Body, Labels: draft.Labels})
	if err != nil {
		return forge.Issue{}, err
	}
	spec := request{method: http.MethodPost, target: f.repoURL(draft.Repo, nil, "issues"), body: payload}
	var opened forge.Issue
	exchangeErr := f.exchange(ctx, spec, func(_ forge.Token, resp *http.Response) error {
		var wire issueWire
		if err := decodeJSON(resp.Body, &wire); err != nil {
			return err
		}
		converted, err := wire.toIssue(draft.Repo)
		if err != nil {
			return err
		}
		opened = converted
		return nil
	})
	return opened, exchangeErr
}

func (f *githubForge) CommentOnIssue(ctx context.Context, ref forge.IssueRef, body string) error {
	if err := f.checkRepo(ref.Repo()); err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" {
		return forge.ErrEmptyComment
	}
	if _, err := f.Issue(ctx, ref); err != nil {
		return err
	}
	payload, err := encodeJSON(commentWire{Body: body})
	if err != nil {
		return err
	}
	spec := request{method: http.MethodPost, target: f.repoURL(ref.Repo(), nil, "issues", strconv.Itoa(ref.Number()), "comments"), body: payload}
	return f.exchange(ctx, spec, func(forge.Token, *http.Response) error { return nil })
}
