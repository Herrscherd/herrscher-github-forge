package github

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Herrscherd/herrscher-contracts/forge"
)

const (
	mergeMethodMerge    = "merge"
	reviewEventApprove  = "APPROVE"
	reviewEventChanges  = "REQUEST_CHANGES"
	reviewEventComment  = "COMMENT"
	diffSideLeftName    = "LEFT"
	diffSideRightName   = "RIGHT"
	statusHeadMoved     = http.StatusConflict
	statusMethodRefused = http.StatusMethodNotAllowed
	statusRejected      = http.StatusUnprocessableEntity
	markReadyMutation   = `mutation($input: MarkPullRequestReadyForReviewInput!) { markPullRequestReadyForReview(input: $input) { pullRequest { id } } }`
)

type reviewSubmitWire struct {
	Event    string `json:"event"`
	Body     string `json:"body,omitempty"`
	CommitID string `json:"commit_id"`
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

func ignoreResponse(forge.Token, *http.Response) error {
	return nil
}

func reviewEventName(verdict forge.ReviewVerdict) (string, error) {
	switch verdict {
	case forge.ReviewVerdictApprove:
		return reviewEventApprove, nil
	case forge.ReviewVerdictRequestChanges:
		return reviewEventChanges, nil
	case forge.ReviewVerdictComment:
		return reviewEventComment, nil
	}
	return "", fmt.Errorf("%s: %w", verdict, forge.ErrInvalidReviewVerdict)
}

func diffSideName(side forge.DiffSide) (string, error) {
	switch side {
	case forge.DiffSideLeft:
		return diffSideLeftName, nil
	case forge.DiffSideRight:
		return diffSideRightName, nil
	}
	return "", fmt.Errorf("%s: %w", side, forge.ErrInvalidDiffSide)
}

func (f *githubForge) MarkReadyForReview(ctx context.Context, ref forge.PullRequestRef) error {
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
	return f.mutate(ctx, markReadyMutation, map[string]any{"pullRequestId": read.wire.NodeID})
}

func (f *githubForge) SubmitReview(ctx context.Context, review forge.ReviewSubmission) error {
	if err := review.Validate(); err != nil {
		return err
	}
	ref := review.Ref()
	if err := f.checkRepo(ref.Repo()); err != nil {
		return err
	}
	if err := f.requireHead(ctx, ref, review.Head()); err != nil {
		return err
	}
	event, err := reviewEventName(review.Verdict())
	if err != nil {
		return err
	}
	payload, err := encodeJSON(reviewSubmitWire{Event: event, Body: review.Body(), CommitID: review.Head().String()})
	if err != nil {
		return err
	}
	spec := request{method: http.MethodPost, target: f.pullURL(ref, "reviews"), body: payload}
	return f.exchangeWrite(ctx, spec)
}

func (f *githubForge) CommentOnLine(ctx context.Context, comment forge.LineComment) error {
	if err := comment.Validate(); err != nil {
		return err
	}
	ref := comment.Ref()
	if err := f.checkRepo(ref.Repo()); err != nil {
		return err
	}
	if err := f.requireHead(ctx, ref, comment.Head()); err != nil {
		return err
	}
	side, err := diffSideName(comment.Side())
	if err != nil {
		return err
	}
	payload, err := encodeJSON(lineCommentWire{
		Body:     comment.Body(),
		CommitID: comment.Head().String(),
		Path:     comment.Path(),
		Line:     comment.Line(),
		Side:     side,
	})
	if err != nil {
		return err
	}
	spec := request{method: http.MethodPost, target: f.pullURL(ref, "comments"), body: payload}
	return f.exchangeWrite(ctx, spec)
}

func (f *githubForge) MergeAtHead(ctx context.Context, merge forge.PullRequestMerge) error {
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
	spec := request{method: http.MethodPut, target: f.pullURL(ref, "merge"), body: payload}
	var refusedCode int
	check := func(resp *http.Response) error {
		if resp.StatusCode == statusHeadMoved || resp.StatusCode == statusMethodRefused {
			refusedCode = resp.StatusCode
			return nil
		}
		return f.writeStatus(ctx, resp)
	}
	err = f.exchangeChecked(ctx, spec, check, ignoreResponse)
	if err != nil {
		return err
	}
	switch refusedCode {
	case statusHeadMoved:
		return headMovedError(ref)
	case statusMethodRefused:
		return f.mergeRefusal(ctx, ref)
	}
	return nil
}

func (f *githubForge) requireHead(ctx context.Context, ref forge.PullRequestRef, head forge.CommitSHA) error {
	read, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return err
	}
	pull, err := read.wire.toPullRequest(ref)
	if err != nil {
		return err
	}
	if pull.HeadSHA != head {
		return headMovedError(ref)
	}
	return nil
}

func (f *githubForge) exchangeWrite(ctx context.Context, spec request) error {
	check := func(resp *http.Response) error {
		return f.writeStatus(ctx, resp)
	}
	return f.exchangeChecked(ctx, spec, check, ignoreResponse)
}

func (f *githubForge) writeStatus(ctx context.Context, resp *http.Response) error {
	if resp.StatusCode == statusRejected {
		return fmt.Errorf("forge answered %d: %w", resp.StatusCode, forge.ErrWriteRefused)
	}
	return f.statusError(ctx, resp, nil)
}

func (f *githubForge) mergeRefusal(ctx context.Context, ref forge.PullRequestRef) error {
	read, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return err
	}
	pull, err := read.wire.toPullRequest(ref)
	if err != nil {
		return err
	}
	if pull.Merge == forge.MergeStateUnknown {
		return fmt.Errorf("forge answered %d: %w", statusMethodRefused, forge.ErrWriteRefused)
	}
	return &forge.MergeRefusedError{State: pull.Merge}
}

func headMovedError(ref forge.PullRequestRef) error {
	return fmt.Errorf("pull request %d of %s: %w", ref.Number(), ref.Repo(), forge.ErrHeadMoved)
}
