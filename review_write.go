package github

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	contracts "github.com/Herrscherd/herrscher-contracts"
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
	return f.mutate(ctx, markReadyMutation, map[string]any{"pullRequestId": read.wire.NodeID})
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
	if err := f.requireHead(ctx, ref, review.Head()); err != nil {
		return err
	}
	payload, err := encodeJSON(reviewSubmitWire{Event: event, Body: review.Body(), CommitID: review.Head().String()})
	if err != nil {
		return err
	}
	spec := request{method: http.MethodPost, target: f.pullURL(ref, "reviews"), body: payload}
	return f.exchangeWrite(ctx, ref, spec, nil)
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
	if err := f.requireHead(ctx, ref, comment.Head()); err != nil {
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
	return f.exchangeWrite(ctx, ref, spec, nil)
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
	spec := request{method: http.MethodPut, target: f.pullURL(ref, "merge"), body: payload}
	return f.exchangeWrite(ctx, ref, spec, contracts.ErrMergeMethodRefused)
}

func (f *forge) requireHead(ctx context.Context, ref contracts.PullRequestRef, head contracts.CommitSHA) error {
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

func (f *forge) exchangeWrite(ctx context.Context, ref contracts.PullRequestRef, spec request, methodRefusal error) error {
	check := func(resp *http.Response) error {
		return f.writeStatus(ctx, resp, ref, methodRefusal)
	}
	return f.exchangeChecked(ctx, spec, check, ignoreResponse)
}

func (f *forge) writeStatus(ctx context.Context, resp *http.Response, ref contracts.PullRequestRef, methodRefusal error) error {
	switch {
	case resp.StatusCode == statusHeadMoved:
		return headMovedError(ref)
	case resp.StatusCode == statusMethodRefused && methodRefusal != nil:
		return fmt.Errorf("pull request %d of %s: %w", ref.Number(), ref.Repo(), methodRefusal)
	case resp.StatusCode == statusRejected:
		return rejectedWriteError(resp, ref)
	}
	return f.statusError(ctx, resp, nil)
}

func rejectedWriteError(resp *http.Response, ref contracts.PullRequestRef) error {
	answer, err := readBounded(resp.Body)
	if err != nil {
		return err
	}
	if namesHead(answer) {
		return headMovedError(ref)
	}
	return fmt.Errorf("forge answered %d: %w", resp.StatusCode, ErrWriteRejected)
}

func namesHead(answer []byte) bool {
	text := strings.ToLower(string(answer))
	return strings.Contains(text, "head") || strings.Contains(text, "commit")
}

func headMovedError(ref contracts.PullRequestRef) error {
	return fmt.Errorf("pull request %d of %s: %w", ref.Number(), ref.Repo(), contracts.ErrHeadMoved)
}
