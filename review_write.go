package github

import (
	"context"
	"fmt"
	"net/http"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	mergeMethodMerge   = "merge"
	reviewEventApprove = "APPROVE"
	reviewEventChanges = "REQUEST_CHANGES"
	reviewEventComment = "COMMENT"
	diffSideLeftName   = "LEFT"
	diffSideRightName  = "RIGHT"
	statusHeadMoved    = http.StatusConflict
	statusNotMergeable = http.StatusMethodNotAllowed
	markReadyMutation  = `mutation($input: MarkPullRequestReadyForReviewInput!) { markPullRequestReadyForReview(input: $input) { pullRequest { id } } }`
)

type reviewSubmitWire struct {
	Event string `json:"event"`
	Body  string `json:"body,omitempty"`
}

type lineCommentWire struct {
	Body     string `json:"body"`
	CommitID string `json:"commit_id"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Side     string `json:"side"`
}

type mergeWire struct {
	MergeMethod string `json:"merge_method"`
	SHA         string `json:"sha"`
}

func ignoreResponse(contracts.ForgeToken, *http.Response) error {
	return nil
}

func reviewEventName(verdict contracts.ReviewVerdict) (string, error) {
	switch verdict {
	case contracts.ReviewVerdictApprove:
		return reviewEventApprove, nil
	case contracts.ReviewVerdictRequestChanges:
		return reviewEventChanges, nil
	case contracts.ReviewVerdictComment:
		return reviewEventComment, nil
	}
	return "", fmt.Errorf("%s: %w", verdict, contracts.ErrInvalidReviewVerdict)
}

func diffSideName(side contracts.DiffSide) (string, error) {
	switch side {
	case contracts.DiffSideLeft:
		return diffSideLeftName, nil
	case contracts.DiffSideRight:
		return diffSideRightName, nil
	}
	return "", fmt.Errorf("%s: %w", side, contracts.ErrInvalidDiffSide)
}

func (f *forge) MarkReadyForReview(ctx context.Context, ref contracts.PullRequestRef) error {
	if err := f.checkRepo(ref.Repo()); err != nil {
		return err
	}
	read, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return err
	}
	if read.wire.NodeID == "" {
		return fmt.Errorf("pull request %d of %s has no node id: %w", ref.Number(), ref.Repo(), errUnexpectedValue)
	}
	variables := map[string]any{"input": map[string]any{"pullRequestId": read.wire.NodeID}}
	var ignored struct{}
	return f.graphQL(ctx, markReadyMutation, variables, &ignored)
}

func (f *forge) SubmitReview(ctx context.Context, review contracts.ReviewSubmission) error {
	if err := review.Validate(); err != nil {
		return err
	}
	ref := review.Ref()
	if err := f.checkRepo(ref.Repo()); err != nil {
		return err
	}
	event, err := reviewEventName(review.Verdict())
	if err != nil {
		return err
	}
	payload, err := encodeJSON(reviewSubmitWire{Event: event, Body: review.Body()})
	if err != nil {
		return err
	}
	spec := request{method: http.MethodPost, target: f.pullURL(ref, "reviews"), body: payload}
	return f.exchange(ctx, spec, ignoreResponse)
}

func (f *forge) CommentOnLine(ctx context.Context, comment contracts.LineComment) error {
	if err := comment.Validate(); err != nil {
		return err
	}
	ref := comment.Ref()
	if err := f.checkRepo(ref.Repo()); err != nil {
		return err
	}
	side, err := diffSideName(comment.Side())
	if err != nil {
		return err
	}
	read, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return err
	}
	pull, err := read.wire.toPullRequest(ref)
	if err != nil {
		return err
	}
	payload, err := encodeJSON(lineCommentWire{
		Body:     comment.Body(),
		CommitID: pull.HeadSHA.String(),
		Path:     comment.Path(),
		Line:     comment.Line(),
		Side:     side,
	})
	if err != nil {
		return err
	}
	spec := request{method: http.MethodPost, target: f.pullURL(ref, "comments"), body: payload}
	return f.exchange(ctx, spec, ignoreResponse)
}

func (f *forge) MergeAtHead(ctx context.Context, merge contracts.PullRequestMerge) error {
	if err := merge.Validate(); err != nil {
		return err
	}
	ref := merge.Ref()
	if err := f.checkRepo(ref.Repo()); err != nil {
		return err
	}
	payload, err := encodeJSON(mergeWire{MergeMethod: mergeMethodMerge, SHA: merge.Head().String()})
	if err != nil {
		return err
	}
	spec := request{
		method:   http.MethodPut,
		target:   f.pullURL(ref, "merge"),
		body:     payload,
		accepted: []int{statusNotMergeable, statusHeadMoved},
	}
	var status int
	err = f.exchange(ctx, spec, func(_ contracts.ForgeToken, resp *http.Response) error {
		status = resp.StatusCode
		return nil
	})
	switch {
	case err != nil:
		return err
	case status == statusHeadMoved:
		return fmt.Errorf("pull request %d of %s: %w", ref.Number(), ref.Repo(), contracts.ErrHeadMoved)
	case status == statusNotMergeable:
		return f.mergeRefusal(ctx, ref)
	}
	return nil
}

func (f *forge) mergeRefusal(ctx context.Context, ref contracts.PullRequestRef) error {
	read, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return err
	}
	pull, err := read.wire.toPullRequest(ref)
	if err != nil {
		return err
	}
	return &contracts.ForgeMergeRefusedError{State: pull.Merge}
}
