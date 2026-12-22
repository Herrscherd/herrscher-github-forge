package github

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const commitCursorFields = 5

type commitWire struct {
	SHA    string           `json:"sha"`
	Commit commitDetailWire `json:"commit"`
}

type commitDetailWire struct {
	Message string           `json:"message"`
	Author  commitAuthorWire `json:"author"`
}

type commitAuthorWire struct {
	Name string   `json:"name"`
	Date wireTime `json:"date"`
}

type comparisonWire struct {
	TotalCommits int          `json:"total_commits"`
	Commits      []commitWire `json:"commits"`
}

type commitCursor struct {
	base  contracts.CommitSHA
	head  contracts.CommitSHA
	limit int
	page  int
	seen  int
}

func (c commitCursor) encode() contracts.PageCursor {
	return contracts.PageCursor(strings.Join([]string{
		c.base.String(),
		c.head.String(),
		strconv.Itoa(c.limit),
		strconv.Itoa(c.page),
		strconv.Itoa(c.seen),
	}, ":"))
}

func parseCommitCursor(cursor contracts.PageCursor) (commitCursor, error) {
	fields := strings.Split(string(cursor), ":")
	if len(fields) != commitCursorFields {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, errInvalidCursor)
	}
	base, err := contracts.ParseCommitSHA(fields[0])
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, errInvalidCursor)
	}
	head, err := contracts.ParseCommitSHA(fields[1])
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, errInvalidCursor)
	}
	limit, err := cursorNumber(fields[2], 1, contracts.MaxPageLimit)
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, err)
	}
	page, err := cursorNumber(fields[3], 1, math.MaxInt)
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, err)
	}
	seen, err := cursorNumber(fields[4], 0, math.MaxInt)
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, err)
	}
	return commitCursor{base: base, head: head, limit: limit, page: page, seen: seen}, nil
}

func cursorNumber(text string, least, most int) (int, error) {
	number, err := strconv.Atoi(text)
	if err != nil || number < least || number > most {
		return 0, fmt.Errorf("%q: %w", text, errInvalidCursor)
	}
	return number, nil
}

func (f *forge) PullRequestCommits(ctx context.Context, ref contracts.PullRequestRef, page contracts.PageRequest) (contracts.Page[contracts.PullRequestCommit], error) {
	if err := f.checkRepo(ref.Repo()); err != nil {
		return contracts.Page[contracts.PullRequestCommit]{}, err
	}
	limit, err := pageLimit(page)
	if err != nil {
		return contracts.Page[contracts.PullRequestCommit]{}, err
	}
	cursor, err := f.commitCursorFor(ctx, ref, page, limit)
	if err != nil {
		return contracts.Page[contracts.PullRequestCommit]{}, err
	}
	return f.commitPage(ctx, ref.Repo(), cursor)
}

func (f *forge) commitCursorFor(ctx context.Context, ref contracts.PullRequestRef, page contracts.PageRequest, limit int) (commitCursor, error) {
	if page.Cursor != "" {
		cursor, err := parseCommitCursor(page.Cursor)
		if err != nil {
			return commitCursor{}, err
		}
		if page.Limit != 0 && page.Limit != cursor.limit {
			return commitCursor{}, fmt.Errorf("limit %d differs from the cursor's %d: %w", page.Limit, cursor.limit, errInvalidCursor)
		}
		return cursor, nil
	}
	pull, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return commitCursor{}, err
	}
	base, err := contracts.ParseCommitSHA(pull.wire.Base.SHA)
	if err != nil {
		return commitCursor{}, fmt.Errorf("pull request base: %w", err)
	}
	head, err := contracts.ParseCommitSHA(pull.wire.Head.SHA)
	if err != nil {
		return commitCursor{}, fmt.Errorf("pull request head: %w", err)
	}
	return commitCursor{base: base, head: head, limit: limit, page: 1}, nil
}

func (f *forge) commitPage(ctx context.Context, repo contracts.ForgeRepoRef, cursor commitCursor) (contracts.Page[contracts.PullRequestCommit], error) {
	values := url.Values{}
	values.Set("per_page", strconv.Itoa(cursor.limit))
	values.Set("page", strconv.Itoa(cursor.page))
	comparison := cursor.base.String() + "..." + cursor.head.String()
	spec := request{method: http.MethodGet, target: f.repoURL(repo, values, "compare", comparison)}
	var wire comparisonWire
	var links pageLinks
	exchangeErr := f.exchange(ctx, spec, func(_ contracts.ForgeToken, resp *http.Response) error {
		if err := decodeJSON(resp.Body, &wire); err != nil {
			return err
		}
		parsed, err := parsePageLinks(resp.Header.Get(headerLink))
		links = parsed
		return err
	})
	if exchangeErr != nil {
		return contracts.Page[contracts.PullRequestCommit]{}, exchangeErr
	}
	items, err := commitsOf(wire.Commits)
	if err != nil {
		return contracts.Page[contracts.PullRequestCommit]{}, err
	}
	listed := cursor.seen + len(items)
	if listed > wire.TotalCommits {
		return contracts.Page[contracts.PullRequestCommit]{}, fmt.Errorf("%d commits listed of %d counted: %w", listed, wire.TotalCommits, errCommitListingIncomplete)
	}
	if links.next == 0 {
		if listed != wire.TotalCommits {
			return contracts.Page[contracts.PullRequestCommit]{}, fmt.Errorf("%d commits listed of %d counted: %w", listed, wire.TotalCommits, errCommitListingIncomplete)
		}
		return contracts.Page[contracts.PullRequestCommit]{Items: items}, nil
	}
	if len(items) == 0 {
		return contracts.Page[contracts.PullRequestCommit]{}, fmt.Errorf("page %d holds no commit but names a next page: %w", cursor.page, errCommitListingIncomplete)
	}
	next := commitCursor{base: cursor.base, head: cursor.head, limit: cursor.limit, page: links.next, seen: listed}
	return contracts.Page[contracts.PullRequestCommit]{Items: items, Next: next.encode()}, nil
}

func commitsOf(wires []commitWire) ([]contracts.PullRequestCommit, error) {
	items := make([]contracts.PullRequestCommit, 0, len(wires))
	for _, wire := range wires {
		sha, err := contracts.ParseCommitSHA(wire.SHA)
		if err != nil {
			return nil, fmt.Errorf("pull request commit: %w", err)
		}
		commit, err := contracts.NewPullRequestCommit(sha, wire.Commit.Message, wire.Commit.Author.Name, time.Time(wire.Commit.Author.Date))
		if err != nil {
			return nil, fmt.Errorf("pull request commit %s: %w", sha, err)
		}
		items = append(items, commit)
	}
	return items, nil
}
