package github

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	reviewStateApproved         = "APPROVED"
	reviewStateChangesRequested = "CHANGES_REQUESTED"
	reviewStateCommented        = "COMMENTED"
	reviewStateDismissed        = "DISMISSED"
)

type requestedReviewersWire struct {
	Users []actorWire `json:"users"`
}

func (f *forge) PullRequestReviewers(ctx context.Context, ref contracts.PullRequestRef) ([]contracts.PullRequestReviewer, error) {
	if err := f.checkRepo(ref.Repo()); err != nil {
		return nil, err
	}
	pull, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return nil, err
	}
	reviews, _, err := readListing(ctx, f, f.reviewsListing(ref), decodeReviews)
	if err != nil {
		return nil, err
	}
	requested, _, err := readListing(ctx, f, f.requestedReviewersListing(ref), decodeRequestedReviewers)
	if err != nil {
		return nil, err
	}
	head, err := contracts.ParseCommitSHA(pull.wire.Head.SHA)
	if err != nil {
		return nil, fmt.Errorf("pull request head: %w", err)
	}
	return reviewersOf(pull.wire.User.Login, head, requested, reviews)
}

func (f *forge) requestedReviewersListing(ref contracts.PullRequestRef) func(int) *url.URL {
	return func(number int) *url.URL {
		return f.pagedRepoURL(ref.Repo(), url.Values{}, number, "pulls", strconv.Itoa(ref.Number()), "requested_reviewers")
	}
}

func decodeRequestedReviewers(body io.Reader) ([]actorWire, error) {
	var page requestedReviewersWire
	err := decodeJSON(body, &page)
	return page.Users, err
}

func reviewersOf(author string, head contracts.CommitSHA, requested []actorWire, reviews []reviewWire) ([]contracts.PullRequestReviewer, error) {
	records, err := reviewRecordsByAccount(reviews)
	if err != nil {
		return nil, err
	}
	requestedNow := make(map[string]bool, len(requested))
	for _, user := range requested {
		requestedNow[user.Login] = true
	}
	accounts := make(map[string]bool, len(records)+len(requestedNow))
	for account := range records {
		accounts[account] = true
	}
	for account := range requestedNow {
		accounts[account] = true
	}
	var reviewers []contracts.PullRequestReviewer
	for _, account := range slices.Sorted(maps.Keys(accounts)) {
		if strings.EqualFold(account, author) {
			continue
		}
		standing, listed := contracts.DeriveReviewerState(records[account], requestedNow[account], head)
		if !listed {
			continue
		}
		reviewer, err := contracts.NewPullRequestReviewer(account, standing)
		if err != nil {
			return nil, fmt.Errorf("reviewer %q: %w", account, err)
		}
		reviewers = append(reviewers, reviewer)
	}
	return reviewers, nil
}

func reviewRecordsByAccount(reviews []reviewWire) (map[string][]contracts.ReviewRecord, error) {
	ordered := slices.Clone(reviews)
	slices.SortStableFunc(ordered, submissionOrder)
	records := make(map[string][]contracts.ReviewRecord)
	for _, review := range ordered {
		if review.User == nil || review.State == pendingReview {
			continue
		}
		record, err := reviewRecordOf(review.State)
		if err != nil {
			return nil, err
		}
		record.Commit, err = reviewCommitOf(review.CommitID)
		if err != nil {
			return nil, err
		}
		records[review.User.Login] = append(records[review.User.Login], record)
	}
	return records, nil
}

func submissionOrder(left, right reviewWire) int {
	switch {
	case left.newerThan(right):
		return 1
	case right.newerThan(left):
		return -1
	}
	return 0
}

func reviewCommitOf(text string) (contracts.CommitSHA, error) {
	if text == "" {
		return contracts.CommitSHA{}, nil
	}
	commit, err := contracts.ParseCommitSHA(text)
	if err != nil {
		return contracts.CommitSHA{}, fmt.Errorf("review commit %q: %w", text, err)
	}
	return commit, nil
}

func reviewRecordOf(state string) (contracts.ReviewRecord, error) {
	switch state {
	case reviewStateApproved:
		return contracts.ReviewRecord{Verdict: contracts.ReviewVerdictApprove}, nil
	case reviewStateChangesRequested:
		return contracts.ReviewRecord{Verdict: contracts.ReviewVerdictRequestChanges}, nil
	case reviewStateCommented:
		return contracts.ReviewRecord{Verdict: contracts.ReviewVerdictComment}, nil
	case reviewStateDismissed:
		return contracts.ReviewRecord{Dismissed: true}, nil
	}
	return contracts.ReviewRecord{}, fmt.Errorf("review state %q: %w", state, errUnexpectedValue)
}
