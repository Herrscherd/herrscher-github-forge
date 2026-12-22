package github

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/forgetest"
)

const (
	commitBaseSHA  = "2222222222222222222222222222222222222222"
	commitHeadSHA  = "1111111111111111111111111111111111111111"
	commitMovedSHA = "3333333333333333333333333333333333333333"
	commitOneSHA   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	commitTwoSHA   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	commitThreeSHA = "cccccccccccccccccccccccccccccccccccccccc"
	commitDate     = "2026-11-20T09:30:00Z"
)

func commitFixture(sha, message, author, date string) map[string]any {
	return map[string]any{
		"sha": sha,
		"commit": map[string]any{
			"message": message,
			"author":  map[string]any{"name": author, "date": date},
		},
	}
}

func pullWithHead(head string) map[string]any {
	payload := openPullPayload(5, "Add widgets", "feat/widgets", false)
	payload["head"] = map[string]any{"ref": "feat/widgets", "sha": head}
	payload["base"] = map[string]any{"ref": "main", "sha": commitBaseSHA}
	return payload
}

type compareRecorder struct {
	t         *testing.T
	pages     map[string][]map[string]any
	total     int
	links     map[string]string
	specs     []string
	perPage   []string
	pullCalls atomic.Int32
	head      atomic.Pointer[string]
}

func newCompareRecorder(t *testing.T) *compareRecorder {
	t.Helper()
	recorder := &compareRecorder{t: t, links: make(map[string]string)}
	head := commitHeadSHA
	recorder.head.Store(&head)
	return recorder
}

func (c *compareRecorder) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5", func(w http.ResponseWriter, _ *http.Request) {
		c.pullCalls.Add(1)
		writeJSON(c.t, w, http.StatusOK, pullWithHead(*c.head.Load()))
	})
	mux.HandleFunc("GET /repos/acme/widgets/compare/{spec}", func(w http.ResponseWriter, r *http.Request) {
		spec := r.PathValue("spec")
		c.specs = append(c.specs, spec)
		c.perPage = append(c.perPage, r.URL.Query().Get("per_page"))
		page := r.URL.Query().Get("page")
		if link, ok := c.links[page]; ok {
			w.Header().Set(headerLink, link)
		}
		writeJSON(c.t, w, http.StatusOK, map[string]any{
			"total_commits": c.total,
			"commits":       c.pages[page],
		})
	})
	return mux
}

func (c *compareRecorder) lastSpec() string {
	if len(c.specs) == 0 {
		return ""
	}
	return c.specs[len(c.specs)-1]
}

func commitsForge(t *testing.T, recorder *compareRecorder) *forge {
	t.Helper()
	f, _ := newTestForge(t, recorder.handler())
	return f
}

func commitPageSHAs(items []contracts.PullRequestCommit) []string {
	shas := make([]string, 0, len(items))
	for _, item := range items {
		shas = append(shas, item.SHA().String())
	}
	return shas
}

func threeCommitRecorder(t *testing.T) *compareRecorder {
	t.Helper()
	recorder := newCompareRecorder(t)
	recorder.total = 3
	recorder.pages = map[string][]map[string]any{
		"1": {
			commitFixture(commitOneSHA, "First line\n\nlong body", "Ada", commitDate),
			commitFixture(commitTwoSHA, "Second", "Grace", ""),
		},
		"2": {commitFixture(commitThreeSHA, "Third", "Linus", "2026-11-21T10:00:00Z")},
	}
	recorder.links["1"] = `<https://api.github.com/repos/acme/widgets/compare/x?page=2>; rel="next"`
	return recorder
}

func TestPullRequestCommitsListsEveryPageOldestFirst(t *testing.T) {
	recorder := threeCommitRecorder(t)
	f := commitsForge(t, recorder)
	ref := mustPullRef(t, testRepo(t))
	first, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := commitPageSHAs(first.Items); !slices.Equal(got, []string{commitOneSHA, commitTwoSHA}) || first.Next == "" {
		t.Fatalf("first page = %v next %q, want two commits and a next cursor", got, first.Next)
	}
	if title := first.Items[0].Title(); title != "First line" {
		t.Errorf("title = %q, want the first line of the message", title)
	}
	if author := first.Items[0].Author(); author != "Ada" || !first.Items[0].Date().Equal(time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("first commit author %q date %v, want Ada at %s", author, first.Items[0].Date(), commitDate)
	}
	if !first.Items[1].Date().IsZero() {
		t.Errorf("date = %v, want the zero instant for a commit with no date", first.Items[1].Date())
	}
	second, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Cursor: first.Next, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := commitPageSHAs(second.Items); !slices.Equal(got, []string{commitThreeSHA}) || second.Next != "" {
		t.Errorf("last page = %v next %q, want [%s] and no next", got, second.Next, commitThreeSHA)
	}
	if recorder.specs[0] != commitBaseSHA+"..."+commitHeadSHA {
		t.Errorf("comparison = %q, want base and head SHAs", recorder.specs[0])
	}
	for _, perPage := range recorder.perPage {
		if perPage != "2" {
			t.Errorf("per_page = %q, want the page limit 2", perPage)
		}
	}
}

func TestPullRequestCommitsKeepsTheHeadOfTheCursorWhenTheHeadMoves(t *testing.T) {
	recorder := threeCommitRecorder(t)
	f := commitsForge(t, recorder)
	ref := mustPullRef(t, testRepo(t))
	first, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	moved := commitMovedSHA
	recorder.head.Store(&moved)
	second, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Cursor: first.Next})
	if err != nil {
		t.Fatal(err)
	}
	if got := recorder.lastSpec(); got != commitBaseSHA+"..."+commitHeadSHA {
		t.Errorf("second page compares %q, want the head the cursor was taken at", got)
	}
	if got := commitPageSHAs(second.Items); !slices.Equal(got, []string{commitThreeSHA}) {
		t.Errorf("second page = %v, want the commit of the first head's comparison", got)
	}
	if calls := recorder.pullCalls.Load(); calls != 1 {
		t.Errorf("pull requests read = %d, want the cursor to carry the SHAs without reading the pull request again", calls)
	}
}

func TestPullRequestCommitsComparesTheShasNotTheBranchNames(t *testing.T) {
	recorder := threeCommitRecorder(t)
	f := commitsForge(t, recorder)
	if _, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{Limit: 2}); err != nil {
		t.Fatal(err)
	}
	if spec := recorder.lastSpec(); strings.Contains(spec, "feat") || strings.Contains(spec, "main") {
		t.Errorf("comparison = %q, want the SHAs so that forks and deleted branches still resolve", spec)
	}
}

func TestPullRequestCommitsRefusesACountBelowTheTotal(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.total = 3
	recorder.pages = map[string][]map[string]any{"1": {commitFixture(commitOneSHA, "One", "Ada", commitDate)}}
	f := commitsForge(t, recorder)
	_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{})
	if !errors.Is(err, errCommitListingIncomplete) {
		t.Errorf("error = %v, want errCommitListingIncomplete rather than a truncated list", err)
	}
}

func TestPullRequestCommitsRefusesMoreCommitsThanTheTotal(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.total = 1
	recorder.pages = map[string][]map[string]any{"1": {
		commitFixture(commitOneSHA, "One", "Ada", commitDate),
		commitFixture(commitTwoSHA, "Two", "Ada", commitDate),
	}}
	f := commitsForge(t, recorder)
	_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{})
	if !errors.Is(err, errCommitListingIncomplete) {
		t.Errorf("error = %v, want errCommitListingIncomplete", err)
	}
}

func TestPullRequestCommitsRefusesMoreCommitsThanTheTotalAcrossPages(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.total = 1
	recorder.pages = map[string][]map[string]any{"1": {
		commitFixture(commitOneSHA, "One", "Ada", commitDate),
		commitFixture(commitTwoSHA, "Two", "Ada", commitDate),
	}}
	recorder.links["1"] = `<https://api.github.com/repos/acme/widgets/compare/x?page=2>; rel="next"`
	f := commitsForge(t, recorder)
	_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{})
	if !errors.Is(err, errCommitListingIncomplete) {
		t.Errorf("error = %v, want errCommitListingIncomplete when a page overshoots the count", err)
	}
}

func TestPullRequestCommitsRefusesAPageThatNamesANextWithoutCommits(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.total = 2
	recorder.pages = map[string][]map[string]any{"1": {}}
	recorder.links["1"] = `<https://api.github.com/repos/acme/widgets/compare/x?page=2>; rel="next"`
	f := commitsForge(t, recorder)
	_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{})
	if !errors.Is(err, errCommitListingIncomplete) {
		t.Errorf("error = %v, want errCommitListingIncomplete for a page that makes no progress", err)
	}
}

func TestPullRequestCommitsOfAnEmptyComparisonIsEmpty(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.pages = map[string][]map[string]any{"1": {}}
	f := commitsForge(t, recorder)
	page, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 || page.Next != "" {
		t.Errorf("page = %+v, want no commit and no next", page)
	}
}

func TestPullRequestCommitsRefusesALimitBelowTheCursorsPageSize(t *testing.T) {
	recorder := threeCommitRecorder(t)
	f := commitsForge(t, recorder)
	ref := mustPullRef(t, testRepo(t))
	first, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	before := len(recorder.specs)
	_, err = f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Cursor: first.Next, Limit: 1})
	if !errors.Is(err, errInvalidCursor) {
		t.Errorf("error = %v, want errInvalidCursor for a limit under the cursor's page size", err)
	}
	if len(recorder.specs) != before {
		t.Errorf("a refused cursor reached the forge %d times", len(recorder.specs)-before)
	}
}

func TestPullRequestCommitsKeepsThePageSizeOfTheCursorForALargerLimit(t *testing.T) {
	recorder := threeCommitRecorder(t)
	f := commitsForge(t, recorder)
	ref := mustPullRef(t, testRepo(t))
	first, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Cursor: first.Next, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if got := commitPageSHAs(second.Items); !slices.Equal(got, []string{commitThreeSHA}) {
		t.Errorf("page = %v, want [%s]", got, commitThreeSHA)
	}
	if last := recorder.perPage[len(recorder.perPage)-1]; last != "2" {
		t.Errorf("per_page = %q, want the cursor's page size 2", last)
	}
}

func TestPullRequestCommitsRefusesACursorOfAnotherPullRequestOrRepository(t *testing.T) {
	recorder := threeCommitRecorder(t)
	f := commitsForge(t, recorder)
	first, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	otherPull, err := contracts.NewPullRequestRef(testRepo(t), testPullNumber+1)
	if err != nil {
		t.Fatal(err)
	}
	otherRepoPull, err := contracts.NewPullRequestRef(mustRepo(t, "github.com/acme/gadgets"), testPullNumber)
	if err != nil {
		t.Fatal(err)
	}
	for name, ref := range map[string]contracts.PullRequestRef{"another pull request": otherPull, "another repository": otherRepoPull} {
		before := len(recorder.specs)
		_, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Cursor: first.Next, Limit: 2})
		if !errors.Is(err, errInvalidCursor) {
			t.Errorf("%s: error = %v, want errInvalidCursor", name, err)
		}
		if len(recorder.specs) != before {
			t.Errorf("%s: a refused cursor reached the forge", name)
		}
	}
}

func TestPullRequestCommitsRefusesTheCompareCapOnTheFirstPage(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.total = compareCommitCap
	recorder.pages = map[string][]map[string]any{"1": {commitFixture(commitOneSHA, "First line", "Ada", commitDate)}}
	recorder.links["1"] = `<https://api.github.com/repos/acme/widgets/compare/x?page=2>; rel="next"`
	f := commitsForge(t, recorder)
	_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{Limit: 100})
	if !errors.Is(err, errCommitListingCapped) {
		t.Errorf("error = %v, want errCommitListingCapped at the cap", err)
	}
	if len(recorder.specs) != 1 {
		t.Errorf("requests = %d, want the refusal on the first page", len(recorder.specs))
	}
}

func TestPullRequestCommitsListsEveryCommitBelowTheCompareCap(t *testing.T) {
	const total = compareCommitCap - 1
	recorder := newCompareRecorder(t)
	recorder.total = total
	recorder.pages = make(map[string][]map[string]any)
	pageCount := total / 100
	for page := 1; page <= pageCount+1; page++ {
		var commits []map[string]any
		for index := (page - 1) * 100; index < min(page*100, total); index++ {
			commits = append(commits, commitFixture(fmt.Sprintf("%040x", index+1), "message", "Ada", commitDate))
		}
		recorder.pages[strconv.Itoa(page)] = commits
		if page <= pageCount {
			recorder.links[strconv.Itoa(page)] = fmt.Sprintf(`<https://api.github.com/repos/acme/widgets/compare/x?page=%d>; rel="next"`, page+1)
		}
	}
	f := commitsForge(t, recorder)
	ref := mustPullRef(t, testRepo(t))
	listed := 0
	cursor := contracts.PageCursor("")
	for {
		page, err := f.PullRequestCommits(t.Context(), ref, contracts.PageRequest{Cursor: cursor, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		listed += len(page.Items)
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	if listed != total {
		t.Errorf("listed = %d, want %d", listed, total)
	}
}

func TestPullRequestCommitsRefusesASeenCountThatOverflows(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.total = 5
	recorder.pages = map[string][]map[string]any{"1": {commitFixture(commitOneSHA, "First line", "Ada", commitDate)}}
	recorder.links["1"] = `<https://api.github.com/repos/acme/widgets/compare/x?page=2>; rel="next"`
	f := commitsForge(t, recorder)
	cursor := contracts.PageCursor(fmt.Sprintf("acme/widgets:%d:%s:%s:2:1:%d", testPullNumber, commitBaseSHA, commitHeadSHA, math.MaxInt))
	_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{Cursor: cursor, Limit: 2})
	if !errors.Is(err, errCommitListingIncomplete) {
		t.Errorf("error = %v, want errCommitListingIncomplete when seen is at the largest int", err)
	}
}

func TestPullRequestCommitsRefusesAMalformedCursorWithoutRequest(t *testing.T) {
	for _, cursor := range []contracts.PageCursor{"junk", "a:b:c:d:e", contracts.PageCursor(commitBaseSHA + ":" + commitHeadSHA + ":0:1:0")} {
		recorder := threeCommitRecorder(t)
		f := commitsForge(t, recorder)
		_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{Cursor: cursor})
		if !errors.Is(err, errInvalidCursor) {
			t.Errorf("cursor %q: error = %v, want errInvalidCursor", cursor, err)
		}
		if len(recorder.specs) != 0 {
			t.Errorf("cursor %q reached the forge", cursor)
		}
	}
}

func TestPullRequestCommitsRefusesAnInvalidPageLimitWithoutRequest(t *testing.T) {
	recorder := threeCommitRecorder(t)
	f := commitsForge(t, recorder)
	for _, limit := range []int{-1, contracts.MaxPageLimit + 1} {
		_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{Limit: limit})
		if !errors.Is(err, contracts.ErrInvalidPageLimit) {
			t.Errorf("limit %d: error = %v, want ErrInvalidPageLimit", limit, err)
		}
	}
	if len(recorder.specs) != 0 {
		t.Errorf("an invalid limit reached the forge %d times", len(recorder.specs))
	}
}

func TestPullRequestCommitsPropagatesANotFoundPullRequest(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusNotFound, map[string]any{"message": "Not Found"})
	})
	f, _ := newTestForge(t, mux)
	_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{})
	if !errors.Is(err, contracts.ErrForgeNotFound) {
		t.Errorf("error = %v, want ErrForgeNotFound", err)
	}
}

func TestPullRequestCommitsRefusesAnUnreadableCommitSHA(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.total = 1
	recorder.pages = map[string][]map[string]any{"1": {commitFixture("not-a-sha", "One", "Ada", commitDate)}}
	f := commitsForge(t, recorder)
	_, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{})
	if !errors.Is(err, contracts.ErrInvalidCommitSHA) {
		t.Errorf("error = %v, want ErrInvalidCommitSHA", err)
	}
}

func TestPullRequestCommitsPassesTheContractConformance(t *testing.T) {
	var calls atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		t.Errorf("a refused commit listing reached the server: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)
	})
	f, _ := newTestForge(t, handler)
	forgetest.CheckPullRequestCommitListerRefusesInvalidInput(t, f, mustPullRef(t, testRepo(t)))
	if calls.Load() != 0 {
		t.Errorf("calls = %d, want none", calls.Load())
	}
}

func TestPullRequestCommitsListsTwoPagesOnceEach(t *testing.T) {
	recorder := newCompareRecorder(t)
	recorder.total = 2
	recorder.pages = map[string][]map[string]any{
		"1": {commitFixture(commitOneSHA, "One", "Ada", commitDate)},
		"2": {commitFixture(commitTwoSHA, "Two", "Ada", commitDate)},
	}
	recorder.links["1"] = `<https://api.github.com/repos/acme/widgets/compare/x?page=2>; rel="next"`
	f := commitsForge(t, recorder)
	first, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.PullRequestCommits(t.Context(), mustPullRef(t, testRepo(t)), contracts.PageRequest{Cursor: first.Next})
	if err != nil {
		t.Fatal(err)
	}
	if got := append(commitPageSHAs(first.Items), commitPageSHAs(second.Items)...); !slices.Equal(got, []string{commitOneSHA, commitTwoSHA}) {
		t.Errorf("listed = %v, want each commit once in order", got)
	}
	if !strings.Contains(string(first.Next), ":"+commitBaseSHA+":"+commitHeadSHA+":") {
		t.Errorf("cursor = %q, want the base and head SHAs", first.Next)
	}
}
