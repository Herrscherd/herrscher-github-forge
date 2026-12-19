package github

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/forgetest"
)

func openPullPayload(number int, title, head string, draft bool) map[string]any {
	return map[string]any{
		"number":             number,
		"title":              title,
		"html_url":           "https://github.com/acme/widgets/pull/" + strconv.Itoa(number),
		"state":              "open",
		"draft":              draft,
		"merged_at":          nil,
		"author_association": "CONTRIBUTOR",
		"user":               map[string]any{"login": "octocat", "id": 1, "type": "User"},
		"head":               map[string]any{"ref": head, "sha": "1111111111111111111111111111111111111111"},
		"base":               map[string]any{"ref": "main", "sha": "2222222222222222222222222222222222222222"},
	}
}

func openPullNumbers(items []contracts.PullRequestSummary) []int {
	numbers := make([]int, 0, len(items))
	for index := range items {
		numbers = append(numbers, items[index].Ref().Number())
	}
	return numbers
}

func TestOpenPullRequestsMapsEachFieldOfAFullPage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("state"); got != "open" {
			t.Errorf("state = %q, want open", got)
		}
		writeJSON(t, w, http.StatusOK, []any{
			openPullPayload(7, "Add widgets", "feat/widgets", false),
			openPullPayload(8, "WIP: gears", "feat/gears", true),
		})
	})
	f, _ := newTestForge(t, mux)
	page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got := openPullNumbers(page.Items); !slices.Equal(got, []int{7, 8}) || page.Next != "" {
		t.Fatalf("page = %v next %q, want [7 8] and no next", got, page.Next)
	}
	first := page.Items[0]
	if first.Title() != "Add widgets" || first.URL() != "https://github.com/acme/widgets/pull/7" || first.Author() != "octocat" {
		t.Errorf("summary = title %q url %q author %q", first.Title(), first.URL(), first.Author())
	}
	if first.Head().String() != "feat/widgets" || first.Base().String() != "main" || first.Draft() {
		t.Errorf("summary branches = %s to %s draft %v", first.Head(), first.Base(), first.Draft())
	}
	if !page.Items[1].Draft() {
		t.Error("draft pull request 8 is not reported as a draft")
	}
}

func TestOpenPullRequestsFollowsEveryPage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("per_page"); got != "2" {
			t.Errorf("per_page = %q, want 2", got)
		}
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set(headerLink, `<https://api.github.com/repos/acme/widgets/pulls?page=2>; rel="next"`)
			writeJSON(t, w, http.StatusOK, []any{
				openPullPayload(1, "one", "a", false),
				openPullPayload(2, "two", "b", false),
			})
		case "2":
			writeJSON(t, w, http.StatusOK, []any{openPullPayload(3, "three", "c", false)})
		default:
			t.Errorf("unexpected page %q", r.URL.Query().Get("page"))
		}
	})
	f, _ := newTestForge(t, mux)
	repo := testRepo(t)
	first, err := f.OpenPullRequests(t.Context(), repo, contracts.PageRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := openPullNumbers(first.Items); !slices.Equal(got, []int{1, 2}) || first.Next != "2" {
		t.Fatalf("first page = %v next %q, want [1 2] next 2", got, first.Next)
	}
	second, err := f.OpenPullRequests(t.Context(), repo, contracts.PageRequest{Cursor: first.Next, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := openPullNumbers(second.Items); !slices.Equal(got, []int{3}) || second.Next != "" {
		t.Errorf("last page = %v next %q, want [3] and no next", got, second.Next)
	}
}

func TestOpenPullRequestsOfAnEmptyRepositoryIsAnEmptyPage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, []any{})
	})
	f, _ := newTestForge(t, mux)
	page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 || page.Next != "" {
		t.Errorf("page = %+v, want no items and no next", page)
	}
}

func TestOpenPullRequestsAsksOnlyForOpenPullRequests(t *testing.T) {
	var states atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") == "open" {
			states.Add(1)
		}
		writeJSON(t, w, http.StatusOK, []any{openPullPayload(4, "open one", "d", false)})
	})
	f, _ := newTestForge(t, mux)
	page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if states.Load() != 1 || len(page.Items) != 1 {
		t.Errorf("open requests = %d, items = %d, want one request for open pull requests", states.Load(), len(page.Items))
	}
}

func TestOpenPullRequestsMapsNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusNotFound, map[string]string{"message": "Not Found"})
	})
	f, _ := newTestForge(t, mux)
	if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeNotFound) {
		t.Fatalf("err = %v, want ErrForgeNotFound", err)
	}
}

func TestOpenPullRequestsMapsThrottledForbidden(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, _ *http.Request) {
		header := rateHeader(0, testNow().Add(time.Hour))
		for key, value := range header {
			w.Header()[key] = value
		}
		writeJSON(t, w, http.StatusForbidden, map[string]string{"message": "API rate limit exceeded"})
	})
	f, _ := newTestForge(t, mux)
	var limited *contracts.ForgeRateLimitedError
	if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{}); !errors.As(err, &limited) {
		t.Fatalf("err = %v, want ForgeRateLimitedError", err)
	}
}

func TestOpenPullRequestsMapsForbiddenWithoutThrottle(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusForbidden, map[string]string{"message": "Resource not accessible by integration"})
	})
	f, _ := newTestForge(t, mux)
	if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeForbidden) {
		t.Fatalf("err = %v, want ErrForgeForbidden", err)
	}
}

func TestOpenPullRequestsRefusesAForeignHostWithoutSending(t *testing.T) {
	var calls atomic.Int32
	f, _ := newTestForge(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	foreign := mustRepo(t, "gitlab.example.com/acme/widgets")
	if _, err := f.OpenPullRequests(t.Context(), foreign, contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeWrongHost) {
		t.Fatalf("err = %v, want ErrForgeWrongHost", err)
	}
	if calls.Load() != 0 {
		t.Error("a request was sent for a foreign host")
	}
}

func TestOpenPullRequestsRefusesAnInvalidPageLimit(t *testing.T) {
	var calls atomic.Int32
	f, _ := newTestForge(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	for _, limit := range []int{-1, contracts.MaxPageLimit + 1} {
		if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{Limit: limit}); !errors.Is(err, contracts.ErrInvalidPageLimit) {
			t.Errorf("limit %d: err = %v, want ErrInvalidPageLimit", limit, err)
		}
	}
	if calls.Load() != 0 {
		t.Error("a request was sent for an invalid page limit")
	}
}

func TestOpenPullRequestsRefusesACursorThatIsNotAPage(t *testing.T) {
	var calls atomic.Int32
	f, _ := newTestForge(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{Cursor: "next"}); !errors.Is(err, errInvalidCursor) {
		t.Fatalf("err = %v, want errInvalidCursor", err)
	}
	if calls.Load() != 0 {
		t.Error("a request was sent for a malformed cursor")
	}
}

func TestOpenPullRequestsRefusesAnEmptyHeadBranch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, []any{openPullPayload(9, "bad head", "", false)})
	})
	f, _ := newTestForge(t, mux)
	if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{}); !errors.Is(err, contracts.ErrInvalidRef) {
		t.Fatalf("err = %v, want ErrInvalidRef for an empty head branch", err)
	}
}

func TestOpenPullRequestsPassesTheContractConformance(t *testing.T) {
	mux := http.NewServeMux()
	f, _ := newTestForge(t, mux)
	forgetest.CheckPullRequestListerRefusesInvalidInput(t, f, testRepo(t))
}
