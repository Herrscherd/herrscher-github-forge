package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/forge"
)

type branchWire struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

type pullWire struct {
	NodeID            string     `json:"node_id"`
	Number            int        `json:"number"`
	Title             string     `json:"title"`
	HTMLURL           string     `json:"html_url"`
	State             string     `json:"state"`
	MergedAt          string     `json:"merged_at"`
	Draft             bool       `json:"draft"`
	Additions         *int       `json:"additions"`
	Deletions         *int       `json:"deletions"`
	MergeableState    string     `json:"mergeable_state"`
	AuthorAssociation string     `json:"author_association"`
	User              actorWire  `json:"user"`
	Head              branchWire `json:"head"`
	Base              branchWire `json:"base"`
}

type pullCreateWire struct {
	Title string `json:"title"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Body  string `json:"body"`
	Draft bool   `json:"draft"`
}

func (p pullWire) pullState() contracts.PullRequestState {
	switch {
	case p.MergedAt != "":
		return contracts.PullRequestMerged
	case p.State == "open":
		return contracts.PullRequestOpen
	}
	return contracts.PullRequestClosed
}

func mergeStateOf(mergeable string) forge.MergeState {
	switch mergeable {
	case "clean", "unstable", "has_hooks":
		return forge.MergeStateClean
	case "dirty":
		return forge.MergeStateConflicting
	case "blocked":
		return forge.MergeStateBlocked
	case "behind":
		return forge.MergeStateBehind
	case "draft":
		return forge.MergeStateDraft
	}
	return forge.MergeStateUnknown
}

func (p pullWire) toPullRequest(ref forge.PullRequestRef) (forge.PullRequest, error) {
	head, err := forge.ParseCommitSHA(p.Head.SHA)
	if err != nil {
		return forge.PullRequest{}, fmt.Errorf("pull request head: %w", err)
	}
	return forge.PullRequest{
		Ref:       ref,
		Title:     p.Title,
		URL:       p.HTMLURL,
		Head:      p.Head.Ref,
		Base:      p.Base.Ref,
		HeadSHA:   head,
		State:     p.pullState(),
		Draft:     p.Draft,
		Merge:     mergeStateOf(p.MergeableState),
		Author:    p.User.forgeActor(p.AuthorAssociation),
		Additions: p.Additions,
		Deletions: p.Deletions,
	}, nil
}

func (f *githubForge) pullURL(ref forge.PullRequestRef, elements ...string) *url.URL {
	path := slices.Concat([]string{"pulls", strconv.Itoa(ref.Number())}, elements)
	return f.repoURL(ref.Repo(), nil, path...)
}

type pullRead struct {
	wire        pullWire
	etag        string
	notModified bool
}

func (f *githubForge) fetchPull(ctx context.Context, ref forge.PullRequestRef, ifNoneMatch string) (pullRead, error) {
	spec := request{method: http.MethodGet, target: f.pullURL(ref), ifNoneMatch: ifNoneMatch}
	var read pullRead
	err := f.exchange(ctx, spec, func(_ forge.Token, resp *http.Response) error {
		read.etag = resp.Header.Get(headerETag)
		if resp.StatusCode == http.StatusNotModified {
			read.notModified = true
			return nil
		}
		return decodeJSON(resp.Body, &read.wire)
	})
	return read, err
}

func (f *githubForge) PullRequest(ctx context.Context, ref forge.PullRequestRef, since forge.Revision) (forge.PullRequest, error) {
	if err := f.checkRepo(ref.Repo()); err != nil {
		return forge.PullRequest{}, err
	}
	prev, err := parseRevision(since)
	if err != nil {
		return f.fullPull(ctx, ref)
	}
	read, err := f.fetchPull(ctx, ref, prev.pull)
	if err != nil {
		return forge.PullRequest{}, err
	}
	if !read.notModified {
		return f.assemble(ctx, ref, read)
	}
	unchanged, err := f.unchangedSince(ctx, ref, prev)
	if err != nil {
		return forge.PullRequest{}, err
	}
	if unchanged {
		return forge.PullRequest{}, forge.ErrNotModified
	}
	return f.fullPull(ctx, ref)
}

func (f *githubForge) fullPull(ctx context.Context, ref forge.PullRequestRef) (forge.PullRequest, error) {
	read, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return forge.PullRequest{}, err
	}
	return f.assemble(ctx, ref, read)
}

func (f *githubForge) unchangedSince(ctx context.Context, ref forge.PullRequestRef, prev revisionState) (bool, error) {
	if prev.head == (forge.CommitSHA{}) {
		return false, nil
	}
	repo := ref.Repo()
	probes := []struct {
		listing func(int) *url.URL
		state   listingState
	}{
		{f.checkRunsListing(repo, prev.head), prev.checks},
		{f.statusListing(repo, prev.head), prev.status},
		{f.reviewsListing(ref), prev.reviews},
	}
	for _, probe := range probes {
		unchanged, err := f.listingUnchanged(ctx, probe.listing, probe.state)
		if degraded(err) {
			return false, nil
		}
		if err != nil || !unchanged {
			return false, err
		}
	}
	return true, nil
}

func (f *githubForge) assemble(ctx context.Context, ref forge.PullRequestRef, read pullRead) (forge.PullRequest, error) {
	pull, err := read.wire.toPullRequest(ref)
	if err != nil {
		return forge.PullRequest{}, err
	}
	checks, err := f.readHeadChecks(ctx, ref.Repo(), pull.HeadSHA)
	if err != nil {
		return forge.PullRequest{}, err
	}
	latest, reviews, err := f.readReviews(ctx, ref)
	if err != nil {
		return forge.PullRequest{}, err
	}
	pull.Checks = checks.state
	pull.LatestReview = latest
	pull.Revision = revisionState{
		pull:    read.etag,
		head:    pull.HeadSHA,
		checks:  checks.runs,
		status:  checks.statuses,
		reviews: reviews,
	}.revision()
	return pull, nil
}

func (f *githubForge) OpenPullRequest(ctx context.Context, draft forge.PullRequestDraft) (forge.PullRequest, error) {
	if err := f.checkRepo(draft.Repo); err != nil {
		return forge.PullRequest{}, err
	}
	payload, err := encodeJSON(pullCreateWire{Title: draft.Title, Head: draft.Head, Base: draft.Base, Body: draft.Body, Draft: draft.Draft})
	if err != nil {
		return forge.PullRequest{}, err
	}
	spec := request{method: http.MethodPost, target: f.repoURL(draft.Repo, nil, "pulls"), body: payload}
	var pull forge.PullRequest
	exchangeErr := f.exchange(ctx, spec, func(_ forge.Token, resp *http.Response) error {
		var wire pullWire
		if err := decodeJSON(resp.Body, &wire); err != nil {
			return err
		}
		ref, err := forge.NewPullRequestRef(draft.Repo, wire.Number)
		if err != nil {
			return fmt.Errorf("opened pull request: %w", err)
		}
		converted, err := wire.toPullRequest(ref)
		if err != nil {
			return err
		}
		pull = converted
		return nil
	})
	return pull, exchangeErr
}
