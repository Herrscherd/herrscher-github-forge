package github

import (
	"encoding/json"
	"errors"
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

func openPullNode(number int, title, head string) map[string]any {
	return map[string]any{
		"number":      number,
		"title":       title,
		"url":         "https://github.com/acme/widgets/pull/" + strconv.Itoa(number),
		"isDraft":     false,
		"updatedAt":   "2026-12-20T10:30:00Z",
		"headRefName": head,
		"baseRefName": "main",
		"author":      map[string]any{"login": "octocat"},
		"labels":      map[string]any{"nodes": []any{}},
		"assignees":   map[string]any{"nodes": []any{}},
		"commits": map[string]any{"nodes": []any{
			map[string]any{"commit": map[string]any{
				"oid":               "1111111111111111111111111111111111111111",
				"statusCheckRollup": nil,
			}},
		}},
	}
}

func openPullsData(t *testing.T, hasNext bool, cursor string, nodes ...map[string]any) json.RawMessage {
	t.Helper()
	if nodes == nil {
		nodes = []map[string]any{}
	}
	raw, err := json.Marshal(map[string]any{"repository": map[string]any{"pullRequests": map[string]any{
		"pageInfo": map[string]any{"hasNextPage": hasNext, "endCursor": cursor},
		"nodes":    nodes,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func withHeadRollup(node map[string]any, contexts ...map[string]any) map[string]any {
	commits := node["commits"].(map[string]any)["nodes"].([]any)
	commit := commits[0].(map[string]any)["commit"].(map[string]any)
	commit["statusCheckRollup"] = map[string]any{
		"contexts": map[string]any{
			"pageInfo": map[string]any{"hasNextPage": false},
			"nodes":    contexts,
		},
	}
	return node
}

func openPullNumbers(items []contracts.PullRequestSummary) []int {
	numbers := make([]int, 0, len(items))
	for index := range items {
		numbers = append(numbers, items[index].Ref().Number())
	}
	return numbers
}

func TestOpenPullRequestsMapsEachFieldOfAFullPage(t *testing.T) {
	first := openPullNode(7, "Add widgets", "feat/widgets")
	first["labels"] = map[string]any{"nodes": []any{map[string]any{"name": "enhancement"}}}
	first["assignees"] = map[string]any{"nodes": []any{map[string]any{"__typename": "User", "login": "alice", "databaseId": 42}}}
	second := openPullNode(8, "WIP: gears", "feat/gears")
	second["isDraft"] = true
	var seen sentGraphQL
	f, _ := newTestForge(t, graphQLHandler(t, &seen, openPullsData(t, false, "", first, second)))
	page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got := openPullNumbers(page.Items); !slices.Equal(got, []int{7, 8}) || page.Next != "" {
		t.Fatalf("page = %v next %q, want [7 8] and no next", got, page.Next)
	}
	if seen.Variables["owner"] != "acme" || seen.Variables["name"] != "widgets" || seen.Variables["first"] != float64(defaultPageSize) {
		t.Errorf("variables = %v, want the repository and the default page size", seen.Variables)
	}
	summary := page.Items[0]
	if summary.Title() != "Add widgets" || summary.URL() != "https://github.com/acme/widgets/pull/7" || summary.Author() != "octocat" {
		t.Errorf("summary = title %q url %q author %q", summary.Title(), summary.URL(), summary.Author())
	}
	if summary.Draft() || !page.Items[1].Draft() {
		t.Errorf("draft flags = %v %v, want false then true", summary.Draft(), page.Items[1].Draft())
	}
	if summary.Head().String() != "feat/widgets" || summary.Base().String() != "main" {
		t.Errorf("branches = %q into %q", summary.Head(), summary.Base())
	}
	if !summary.UpdatedAt().Equal(time.Date(2026, 12, 20, 10, 30, 0, 0, time.UTC)) {
		t.Errorf("updatedAt = %v", summary.UpdatedAt())
	}
	if got := summary.Labels(); !slices.Equal(got, []string{"enhancement"}) {
		t.Errorf("labels = %v, want [enhancement]", got)
	}
	if got := summary.Assignees(); len(got) != 1 || got[0].Login != "alice" || got[0].ID != 42 || got[0].Bot {
		t.Errorf("assignees = %+v, want alice (42) as a user", got)
	}
}

func TestOpenPullRequestsFollowsEveryPage(t *testing.T) {
	var cursors []any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, r *http.Request) {
		var sent sentGraphQL
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		cursors = append(cursors, sent.Variables["after"])
		if sent.Variables["after"] == nil {
			graphQLData(t, w, openPullsData(t, true, "c1", openPullNode(1, "one", "a"), openPullNode(2, "two", "b")))
			return
		}
		graphQLData(t, w, openPullsData(t, false, "", openPullNode(3, "three", "c")))
	})
	f, _ := newTestForge(t, mux)
	repo := testRepo(t)
	first, err := f.OpenPullRequests(t.Context(), repo, contracts.PageRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := openPullNumbers(first.Items); !slices.Equal(got, []int{1, 2}) || first.Next != "c1" {
		t.Fatalf("first page = %v next %q, want [1 2] next c1", got, first.Next)
	}
	second, err := f.OpenPullRequests(t.Context(), repo, contracts.PageRequest{Cursor: first.Next, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := openPullNumbers(second.Items); !slices.Equal(got, []int{3}) || second.Next != "" {
		t.Errorf("last page = %v next %q, want [3] and no next", got, second.Next)
	}
	if len(cursors) != 2 || cursors[1] != "c1" {
		t.Errorf("cursors sent = %v, want nil then c1", cursors)
	}
}

func TestOpenPullRequestsOfAnEmptyRepositoryIsAnEmptyPage(t *testing.T) {
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "")))
	page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 || page.Next != "" {
		t.Errorf("page = %+v, want no items and no next", page)
	}
}

func TestOpenPullRequestsAsksOnlyForOpenPullRequests(t *testing.T) {
	var seen sentGraphQL
	f, _ := newTestForge(t, graphQLHandler(t, &seen, openPullsData(t, false, "", openPullNode(4, "open one", "d"))))
	page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seen.Query, "states: OPEN") || len(page.Items) != 1 {
		t.Errorf("query open filter missing or items = %d, want the open filter and one item", len(page.Items))
	}
}

func TestOpenPullRequestsReadsTheChecksOfTheLastCommit(t *testing.T) {
	failedRun := map[string]any{"__typename": "CheckRun", "name": "build", "status": "COMPLETED", "conclusion": "FAILURE"}
	passedRun := map[string]any{"__typename": "CheckRun", "name": "lint", "status": "COMPLETED", "conclusion": "SUCCESS"}
	pendingStatus := map[string]any{"__typename": "StatusContext", "context": "ci/deploy", "state": "PENDING"}
	runningRun := map[string]any{"__typename": "CheckRun", "name": "test", "status": "IN_PROGRESS", "conclusion": ""}
	tests := []struct {
		name string
		node map[string]any
		want contracts.ChecksState
	}{
		{name: "no rollup", node: openPullNode(1, "t", "a"), want: contracts.ChecksNone},
		{name: "a passed run", node: withHeadRollup(openPullNode(1, "t", "a"), passedRun), want: contracts.ChecksPassed},
		{name: "a failed run", node: withHeadRollup(openPullNode(1, "t", "a"), passedRun, failedRun), want: contracts.ChecksFailed},
		{name: "a pending status", node: withHeadRollup(openPullNode(1, "t", "a"), passedRun, pendingStatus), want: contracts.ChecksPending},
		{name: "a run in progress", node: withHeadRollup(openPullNode(1, "t", "a"), runningRun), want: contracts.ChecksPending},
		{name: "a context type the forge does not know", node: withHeadRollup(openPullNode(1, "t", "a"), map[string]any{"__typename": "Mystery"}), want: contracts.ChecksUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", test.node)))
			page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if got := page.Items[0].Checks(); got != test.want {
				t.Errorf("checks = %v, want %v", got, test.want)
			}
		})
	}
}

func TestOpenPullRequestsOfAHeadWithMoreContextsThanOnePageIsUnknown(t *testing.T) {
	node := openPullNode(1, "t", "a")
	commit := node["commits"].(map[string]any)["nodes"].([]any)[0].(map[string]any)["commit"].(map[string]any)
	commit["statusCheckRollup"] = map[string]any{"contexts": map[string]any{
		"pageInfo": map[string]any{"hasNextPage": true},
		"nodes":    []any{map[string]any{"__typename": "CheckRun", "name": "build", "status": "COMPLETED", "conclusion": "SUCCESS"}},
	}}
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", node)))
	page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got := page.Items[0].Checks(); got != contracts.ChecksUnknown {
		t.Errorf("checks = %v, want ChecksUnknown when a later context could fail", got)
	}
}

func TestOpenPullRequestsMapsNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusNotFound, map[string]string{"message": "Not Found"})
	})
	f, _ := newTestForge(t, mux)
	if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeNotFound) {
		t.Fatalf("err = %v, want ErrForgeNotFound", err)
	}
}

func TestOpenPullRequestsMapsAMissingRepository(t *testing.T) {
	f, _ := newTestForge(t, graphQLHandler(t, nil, json.RawMessage(`{"repository":null}`)))
	if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeNotFound) {
		t.Fatalf("err = %v, want ErrForgeNotFound", err)
	}
}

func TestOpenPullRequestsMapsThrottledForbidden(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, _ *http.Request) {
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
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, _ *http.Request) {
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

func TestOpenPullRequestsRefusesAnEmptyHeadBranch(t *testing.T) {
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", openPullNode(9, "bad head", ""))))
	if _, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{}); !errors.Is(err, contracts.ErrInvalidRef) {
		t.Fatalf("err = %v, want ErrInvalidRef for an empty head branch", err)
	}
}

func TestOpenPullRequestsPassesTheContractConformance(t *testing.T) {
	mux := http.NewServeMux()
	f, _ := newTestForge(t, mux)
	forgetest.CheckPullRequestListerRefusesInvalidInput(t, f, testRepo(t))
}

func TestOpenPullRequestsWithAnUnknownCheckKeepsTheOtherPulls(t *testing.T) {
	unknown := withHeadRollup(openPullNode(1, "unknown", "a"), map[string]any{"__typename": "Mystery"})
	known := withHeadRollup(openPullNode(2, "known", "b"), map[string]any{"__typename": "CheckRun", "name": "build", "status": "COMPLETED", "conclusion": "SUCCESS"})
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", unknown, known)))
	page, err := f.OpenPullRequests(t.Context(), testRepo(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got := openPullNumbers(page.Items); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("items = %v, want both pull requests", got)
	}
	if page.Items[0].Checks() != contracts.ChecksUnknown || page.Items[1].Checks() != contracts.ChecksPassed {
		t.Errorf("checks = %v %v, want unknown then passed", page.Items[0].Checks(), page.Items[1].Checks())
	}
}
