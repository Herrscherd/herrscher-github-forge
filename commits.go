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

	"github.com/Herrscherd/herrscher-contracts/forge"
)

const (
	commitCursorFields = 7
	compareCommitCap   = 10000
)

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
	repo   string
	number int
	base   forge.CommitSHA
	head   forge.CommitSHA
	limit  int
	page   int
	seen   int
}

func commitRepoKey(repo forge.RepoRef) string {
	return repo.Namespace() + "/" + repo.Name()
}

func (c commitCursor) encode() forge.PageCursor {
	return forge.PageCursor(strings.Join([]string{
		c.repo,
		strconv.Itoa(c.number),
		c.base.String(),
		c.head.String(),
		strconv.Itoa(c.limit),
		strconv.Itoa(c.page),
		strconv.Itoa(c.seen),
	}, ":"))
}

func (c commitCursor) belongsTo(ref forge.PullRequestRef) bool {
	return strings.EqualFold(c.repo, commitRepoKey(ref.Repo())) && c.number == ref.Number()
}

func parseCommitCursor(cursor forge.PageCursor) (commitCursor, error) {
	fields := strings.Split(string(cursor), ":")
	if len(fields) != commitCursorFields {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, errInvalidCursor)
	}
	number, err := cursorNumber(fields[1], 1, math.MaxInt)
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, err)
	}
	base, err := forge.ParseCommitSHA(fields[2])
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, errInvalidCursor)
	}
	head, err := forge.ParseCommitSHA(fields[3])
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, errInvalidCursor)
	}
	limit, err := cursorNumber(fields[4], 1, forge.MaxPageLimit)
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, err)
	}
	page, err := cursorNumber(fields[5], 1, math.MaxInt)
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, err)
	}
	seen, err := cursorNumber(fields[6], 0, math.MaxInt)
	if err != nil {
		return commitCursor{}, fmt.Errorf("%q: %w", cursor, err)
	}
	return commitCursor{repo: fields[0], number: number, base: base, head: head, limit: limit, page: page, seen: seen}, nil
}

func cursorNumber(text string, least, most int) (int, error) {
	number, err := strconv.Atoi(text)
	if err != nil || number < least || number > most {
		return 0, fmt.Errorf("%q: %w", text, errInvalidCursor)
	}
	return number, nil
}

func (f *githubForge) PullRequestCommits(ctx context.Context, ref forge.PullRequestRef, page forge.PageRequest) (forge.Page[forge.PullRequestCommit], error) {
	if err := f.checkRepo(ref.Repo()); err != nil {
		return forge.Page[forge.PullRequestCommit]{}, err
	}
	limit, err := pageLimit(page)
	if err != nil {
		return forge.Page[forge.PullRequestCommit]{}, err
	}
	cursor, err := f.commitCursorFor(ctx, ref, page, limit)
	if err != nil {
		return forge.Page[forge.PullRequestCommit]{}, err
	}
	return f.commitPage(ctx, ref.Repo(), cursor)
}

func (f *githubForge) commitCursorFor(ctx context.Context, ref forge.PullRequestRef, page forge.PageRequest, limit int) (commitCursor, error) {
	if page.Cursor != "" {
		cursor, err := parseCommitCursor(page.Cursor)
		if err != nil {
			return commitCursor{}, err
		}
		if !cursor.belongsTo(ref) {
			return commitCursor{}, fmt.Errorf("%q belongs to %s #%d, not to this pull request: %w", page.Cursor, cursor.repo, cursor.number, errInvalidCursor)
		}
		if page.Limit != 0 && cursor.limit > page.Limit {
			return commitCursor{}, fmt.Errorf("cursor pages hold %d commits, above the requested limit %d: %w", cursor.limit, page.Limit, errInvalidCursor)
		}
		return cursor, nil
	}
	pull, err := f.fetchPull(ctx, ref, "")
	if err != nil {
		return commitCursor{}, err
	}
	base, err := forge.ParseCommitSHA(pull.wire.Base.SHA)
	if err != nil {
		return commitCursor{}, fmt.Errorf("pull request base: %w", err)
	}
	head, err := forge.ParseCommitSHA(pull.wire.Head.SHA)
	if err != nil {
		return commitCursor{}, fmt.Errorf("pull request head: %w", err)
	}
	return commitCursor{repo: commitRepoKey(ref.Repo()), number: ref.Number(), base: base, head: head, limit: limit, page: 1}, nil
}

func (f *githubForge) commitPage(ctx context.Context, repo forge.RepoRef, cursor commitCursor) (forge.Page[forge.PullRequestCommit], error) {
	values := url.Values{}
	values.Set("per_page", strconv.Itoa(cursor.limit))
	values.Set("page", strconv.Itoa(cursor.page))
	comparison := cursor.base.String() + "..." + cursor.head.String()
	spec := request{method: http.MethodGet, target: f.repoURL(repo, values, "compare", comparison)}
	var wire comparisonWire
	var links pageLinks
	exchangeErr := f.exchange(ctx, spec, func(_ forge.Token, resp *http.Response) error {
		if err := decodeJSON(resp.Body, &wire); err != nil {
			return err
		}
		parsed, err := parsePageLinks(resp.Header.Get(headerLink))
		links = parsed
		return err
	})
	if exchangeErr != nil {
		return forge.Page[forge.PullRequestCommit]{}, exchangeErr
	}
	if wire.TotalCommits >= compareCommitCap {
		return forge.Page[forge.PullRequestCommit]{}, fmt.Errorf("comparison counts %d commits, at the compare API cap of %d: %w", wire.TotalCommits, compareCommitCap, errCommitListingCapped)
	}
	items, err := commitsOf(wire.Commits)
	if err != nil {
		return forge.Page[forge.PullRequestCommit]{}, err
	}
	if cursor.seen > wire.TotalCommits || len(items) > wire.TotalCommits-cursor.seen {
		return forge.Page[forge.PullRequestCommit]{}, fmt.Errorf("%d commits listed after %d of %d counted: %w", len(items), cursor.seen, wire.TotalCommits, errCommitListingIncomplete)
	}
	listed := cursor.seen + len(items)
	if links.next == 0 {
		if listed != wire.TotalCommits {
			return forge.Page[forge.PullRequestCommit]{}, fmt.Errorf("%d commits listed of %d counted: %w", listed, wire.TotalCommits, errCommitListingIncomplete)
		}
		return forge.Page[forge.PullRequestCommit]{Items: items}, nil
	}
	if len(items) == 0 {
		return forge.Page[forge.PullRequestCommit]{}, fmt.Errorf("page %d holds no commit but names a next page: %w", cursor.page, errCommitListingIncomplete)
	}
	next := cursor
	next.page = links.next
	next.seen = listed
	return forge.Page[forge.PullRequestCommit]{Items: items, Next: next.encode()}, nil
}

func commitsOf(wires []commitWire) ([]forge.PullRequestCommit, error) {
	items := make([]forge.PullRequestCommit, 0, len(wires))
	for _, wire := range wires {
		sha, err := forge.ParseCommitSHA(wire.SHA)
		if err != nil {
			return nil, fmt.Errorf("pull request commit: %w", err)
		}
		commit, err := forge.NewPullRequestCommit(sha, wire.Commit.Message, wire.Commit.Author.Name, time.Time(wire.Commit.Author.Date))
		if err != nil {
			return nil, fmt.Errorf("pull request commit %s: %w", sha, err)
		}
		items = append(items, commit)
	}
	return items, nil
}
