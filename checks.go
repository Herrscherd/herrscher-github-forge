package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/forge"
)

const (
	actionsAppSlug = "github-actions"
	maxQuotedValue = 64
)

type checkRunFacts struct {
	name        string
	status      string
	conclusion  string
	url         string
	jobID       int64
	appID       int64
	attempt     int64
	fromActions bool
	startedAt   time.Time
	completedAt time.Time
}

func checkRunCheck(repo forge.RepoRef, commit forge.CommitSHA, facts checkRunFacts) (forge.Check, error) {
	status, err := checkRunStatus(facts.status)
	if err != nil {
		return forge.Check{}, fmt.Errorf("check run %q: %w", facts.name, err)
	}
	check := forge.Check{
		Name:        facts.name,
		Commit:      commit,
		Status:      status,
		URL:         facts.url,
		AppID:       facts.appID,
		Attempt:     facts.attempt,
		StartedAt:   facts.startedAt,
		CompletedAt: facts.completedAt,
	}
	if check.Status == forge.CheckCompleted {
		check.Conclusion = checkRunConclusion(facts.conclusion)
	}
	if facts.fromActions {
		job, err := forge.NewJobRef(repo, facts.jobID)
		if err != nil {
			return forge.Check{}, fmt.Errorf("check run %q: %w", facts.name, err)
		}
		check.Job = &job
	}
	return check, nil
}

func statusCheck(commit forge.CommitSHA, name, state, targetURL string, attempt int64) (forge.Check, error) {
	check := forge.Check{Name: name, Commit: commit, URL: targetURL, Attempt: attempt}
	switch state {
	case "SUCCESS":
		check.Status, check.Conclusion = forge.CheckCompleted, forge.ConclusionSuccess
	case "FAILURE", "ERROR":
		check.Status, check.Conclusion = forge.CheckCompleted, forge.ConclusionFailure
	case "PENDING":
		check.Status = forge.CheckInProgress
	case "EXPECTED":
		check.Status = forge.CheckQueued
	default:
		return forge.Check{}, fmt.Errorf("status context %q state %s: %w", name, quotedValue(state), errUnexpectedValue)
	}
	return check, nil
}

func checkRunStatus(text string) (forge.CheckStatus, error) {
	switch text {
	case "QUEUED", "REQUESTED", "WAITING", "PENDING":
		return forge.CheckQueued, nil
	case "IN_PROGRESS":
		return forge.CheckInProgress, nil
	case "COMPLETED":
		return forge.CheckCompleted, nil
	}
	return 0, fmt.Errorf("status %s: %w", quotedValue(text), errUnexpectedValue)
}

func quotedValue(text string) string {
	if len(text) > maxQuotedValue {
		return strconv.QuoteToASCII(text[:maxQuotedValue]) + "..."
	}
	return strconv.QuoteToASCII(text)
}

func checkRunConclusion(text string) forge.CheckConclusion {
	switch text {
	case "SUCCESS":
		return forge.ConclusionSuccess
	case "FAILURE":
		return forge.ConclusionFailure
	case "NEUTRAL":
		return forge.ConclusionNeutral
	case "CANCELLED":
		return forge.ConclusionCancelled
	case "SKIPPED":
		return forge.ConclusionSkipped
	case "TIMED_OUT":
		return forge.ConclusionTimedOut
	case "ACTION_REQUIRED":
		return forge.ConclusionActionRequired
	}
	return forge.ConclusionOther
}

func (f *githubForge) Checks(ctx context.Context, repo forge.RepoRef, commit forge.CommitSHA, page forge.PageRequest) (forge.Page[forge.Check], error) {
	if err := f.checkRepo(repo); err != nil {
		return forge.Page[forge.Check]{}, err
	}
	if commit == (forge.CommitSHA{}) {
		return forge.Page[forge.Check]{}, errMissingCommit
	}
	limit, err := pageLimit(page)
	if err != nil {
		return forge.Page[forge.Check]{}, err
	}
	offset, err := checkOffset(page.Cursor)
	if err != nil {
		return forge.Page[forge.Check]{}, err
	}
	runs, _, err := readListing(ctx, f, f.checkRunsListing(repo, commit), checkRunChecks(repo, commit))
	if err != nil {
		return forge.Page[forge.Check]{}, err
	}
	statuses, _, err := readListing(ctx, f, f.statusListing(repo, commit), statusChecks(commit))
	if err != nil {
		return forge.Page[forge.Check]{}, err
	}
	return checksPage(append(runs, statuses...), offset, limit), nil
}

func checkOffset(cursor forge.PageCursor) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(string(cursor))
	if err != nil || offset < 0 {
		return 0, fmt.Errorf("%q: %w", cursor, errInvalidCursor)
	}
	return offset, nil
}

func checksPage(all []forge.Check, offset, limit int) forge.Page[forge.Check] {
	if offset >= len(all) {
		return forge.Page[forge.Check]{}
	}
	end := min(offset+limit, len(all))
	page := forge.Page[forge.Check]{Items: all[offset:end]}
	if end < len(all) {
		page.Next = forge.PageCursor(strconv.Itoa(end))
	}
	return page
}

type checkRunsWire struct {
	CheckRuns []checkRunWire `json:"check_runs"`
}

type checkRunWire struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Conclusion  string   `json:"conclusion"`
	DetailsURL  string   `json:"details_url"`
	App         *appWire `json:"app"`
	StartedAt   wireTime `json:"started_at"`
	CompletedAt wireTime `json:"completed_at"`
}

type wireTime time.Time

func (t *wireTime) UnmarshalJSON(data []byte) error {
	*t = wireTime(parseWireInstant(data))
	return nil
}

func parseWireInstant(data []byte) time.Time {
	var text string
	if json.Unmarshal(data, &text) != nil {
		return time.Time{}
	}
	instant, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}
	}
	return instant
}

type appWire struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
}

type combinedStatusWire struct {
	Statuses []statusWire `json:"statuses"`
}

type statusWire struct {
	ID        int64  `json:"id"`
	Context   string `json:"context"`
	State     string `json:"state"`
	TargetURL string `json:"target_url"`
}

func (r *checkRunWire) toCheck(repo forge.RepoRef, commit forge.CommitSHA) (forge.Check, error) {
	facts := checkRunFacts{
		name:        r.Name,
		status:      strings.ToUpper(r.Status),
		conclusion:  strings.ToUpper(r.Conclusion),
		url:         r.DetailsURL,
		jobID:       r.ID,
		attempt:     r.ID,
		fromActions: r.App != nil && r.App.Slug == actionsAppSlug,
		startedAt:   time.Time(r.StartedAt),
		completedAt: time.Time(r.CompletedAt),
	}
	if r.App != nil {
		facts.appID = r.App.ID
	}
	return checkRunCheck(repo, commit, facts)
}

func checkRunChecks(repo forge.RepoRef, commit forge.CommitSHA) func(io.Reader) ([]forge.Check, error) {
	return func(body io.Reader) ([]forge.Check, error) {
		var wire checkRunsWire
		if err := decodeJSON(body, &wire); err != nil {
			return nil, err
		}
		checks := make([]forge.Check, 0, len(wire.CheckRuns))
		for i := range wire.CheckRuns {
			check, err := wire.CheckRuns[i].toCheck(repo, commit)
			if err != nil {
				return nil, err
			}
			checks = append(checks, check)
		}
		return checks, nil
	}
}

func statusChecks(commit forge.CommitSHA) func(io.Reader) ([]forge.Check, error) {
	return func(body io.Reader) ([]forge.Check, error) {
		var wire combinedStatusWire
		if err := decodeJSON(body, &wire); err != nil {
			return nil, err
		}
		checks := make([]forge.Check, 0, len(wire.Statuses))
		for _, status := range wire.Statuses {
			check, err := statusCheck(commit, status.Context, strings.ToUpper(status.State), status.TargetURL, status.ID)
			if err != nil {
				return nil, err
			}
			checks = append(checks, check)
		}
		return checks, nil
	}
}

func (f *githubForge) checkRunsListing(repo forge.RepoRef, commit forge.CommitSHA) func(int) *url.URL {
	return func(number int) *url.URL {
		return f.pagedRepoURL(repo, url.Values{"filter": {"latest"}}, number, "commits", commit.String(), "check-runs")
	}
}

func (f *githubForge) statusListing(repo forge.RepoRef, commit forge.CommitSHA) func(int) *url.URL {
	return func(number int) *url.URL {
		return f.pagedRepoURL(repo, url.Values{}, number, "commits", commit.String(), "status")
	}
}

type headChecks struct {
	state    contracts.ChecksState
	runs     listingState
	statuses listingState
}

func (f *githubForge) readHeadChecks(ctx context.Context, repo forge.RepoRef, commit forge.CommitSHA) (headChecks, error) {
	runs, runState, runErr := readListing(ctx, f, f.checkRunsListing(repo, commit), checkRunChecks(repo, commit))
	statuses, statusState, statusErr := readListing(ctx, f, f.statusListing(repo, commit), statusChecks(commit))
	if err := firstUnreadable(runErr, statusErr); err != nil {
		return headChecks{}, err
	}
	if degraded(runErr) || degraded(statusErr) {
		return headChecks{state: contracts.ChecksUnknown, runs: runState, statuses: statusState}, nil
	}
	return headChecks{
		state:    forge.SummarizeChecks(append(runs, statuses...)),
		runs:     runState,
		statuses: statusState,
	}, nil
}

func firstUnreadable(errs ...error) error {
	for _, err := range errs {
		if err != nil && !degraded(err) {
			return err
		}
	}
	return nil
}
