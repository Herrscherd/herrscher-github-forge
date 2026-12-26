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

func widgetsPullPayload() map[string]any {
	return map[string]any{
		"number":             5,
		"title":              "Add widgets",
		"html_url":           "https://github.com/acme/widgets/pull/5",
		"state":              "open",
		"draft":              false,
		"merged_at":          nil,
		"author_association": "CONTRIBUTOR",
		"user":               map[string]any{"login": "octocat", "id": 1, "type": "User"},
		"head":               map[string]any{"ref": "feat/widgets", "sha": "1111111111111111111111111111111111111111"},
		"base":               map[string]any{"ref": "main", "sha": "2222222222222222222222222222222222222222"},
	}
}

func openPullNode(number int, title, head string) map[string]any {
	return openPullNodeWithRollup(number, title, head, nil)
}

func openPullNodeWithRollup(number int, title, head string, rollup any) map[string]any {
	return map[string]any{
		"number":      number,
		"title":       title,
		"url":         "https://github.com/acme/widgets/pull/" + strconv.Itoa(number),
		"state":       "OPEN",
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
				"statusCheckRollup": rollup,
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

func checkRollup(hasNext bool, contexts ...map[string]any) map[string]any {
	return map[string]any{"contexts": map[string]any{
		"pageInfo": map[string]any{"hasNextPage": hasNext},
		"nodes":    contexts,
	}}
}

func openPullNumbers(items []contracts.PullRequestSummary) []int {
	numbers := make([]int, 0, len(items))
	for index := range items {
		numbers = append(numbers, items[index].Ref().Number())
	}
	return numbers
}

func TestPullRequestsMapsEachFieldOfAFullPage(t *testing.T) {
	first := openPullNode(7, "Add widgets", "feat/widgets")
	first["labels"] = map[string]any{"nodes": []any{map[string]any{"name": "enhancement"}}}
	first["assignees"] = map[string]any{"nodes": []any{map[string]any{"__typename": "User", "login": "alice", "databaseId": 42}}}
	second := openPullNode(8, "WIP: gears", "feat/gears")
	second["isDraft"] = true
	var seen sentGraphQL
	f, _ := newTestForge(t, graphQLHandler(t, &seen, openPullsData(t, false, "", first, second)))
	page, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{})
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

func TestPullRequestsFollowsEveryPage(t *testing.T) {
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
	first, err := f.PullRequests(t.Context(), repo, contracts.PullRequestQuery{}, contracts.PageRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := openPullNumbers(first.Items); !slices.Equal(got, []int{1, 2}) || first.Next != "c1" {
		t.Fatalf("first page = %v next %q, want [1 2] next c1", got, first.Next)
	}
	second, err := f.PullRequests(t.Context(), repo, contracts.PullRequestQuery{}, contracts.PageRequest{Cursor: first.Next, Limit: 2})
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

func TestPullRequestsOfAnEmptyRepositoryIsAnEmptyPage(t *testing.T) {
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "")))
	page, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 || page.Next != "" {
		t.Errorf("page = %+v, want no items and no next", page)
	}
}

func TestPullRequestsAsksOnlyForOpenPullRequestsByDefault(t *testing.T) {
	var seen sentGraphQL
	f, _ := newTestForge(t, graphQLHandler(t, &seen, openPullsData(t, false, "", openPullNode(4, "open one", "d"))))
	page, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got := seen.Variables["states"]; !slices.Equal(stringsOf(t, got), []string{"OPEN"}) || seen.Variables["withChecks"] != true {
		t.Errorf("variables states = %v withChecks = %v, want [OPEN] and checks read", got, seen.Variables["withChecks"])
	}
	if !strings.Contains(seen.Query, "orderBy: {field: UPDATED_AT, direction: DESC}") {
		t.Error("the listing does not ask for the most recently updated first")
	}
	if !strings.Contains(seen.Query, "$states") || len(page.Items) != 1 {
		t.Errorf("query does not take the states variable or items = %d, want one item", len(page.Items))
	}
}

func TestPullRequestsSendsEveryRequestedStateInOneCall(t *testing.T) {
	var calls atomic.Int32
	var seen sentGraphQL
	data := openPullsData(t, false, "", pullNodeInState(1, "MERGED"), pullNodeInState(2, "CLOSED"), pullNodeInState(3, "OPEN"))
	handler := graphQLHandler(t, &seen, data)
	f, _ := newTestForge(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		handler.ServeHTTP(w, r)
	}))
	query := contracts.PullRequestQuery{States: []contracts.PullRequestState{contracts.PullRequestMerged, contracts.PullRequestClosed, contracts.PullRequestOpen}}
	page, err := f.PullRequests(t.Context(), testRepo(t), query, contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Errorf("requests = %d, want one call for the whole page", calls.Load())
	}
	if got := stringsOf(t, seen.Variables["states"]); !slices.Equal(got, []string{"MERGED", "CLOSED", "OPEN"}) {
		t.Errorf("states = %v, want MERGED, CLOSED, OPEN", got)
	}
	if seen.Variables["withChecks"] != false {
		t.Errorf("withChecks = %v for a listing that is not open only, want false", seen.Variables["withChecks"])
	}
	wantStates := []contracts.PullRequestState{contracts.PullRequestMerged, contracts.PullRequestClosed, contracts.PullRequestOpen}
	for index := range page.Items {
		if page.Items[index].State() != wantStates[index] {
			t.Errorf("item %d state = %v, want %v", index, page.Items[index].State(), wantStates[index])
		}
	}
}

func TestPullRequestsReadsNoChecksForAListingThatIsNotOpenOnly(t *testing.T) {
	node := pullNodeInState(1, "MERGED")
	delete(node, "commits")
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", node)))
	query := contracts.PullRequestQuery{States: []contracts.PullRequestState{contracts.PullRequestMerged}}
	page, err := f.PullRequests(t.Context(), testRepo(t), query, contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got := page.Items[0].Checks(); got != contracts.ChecksUnknown {
		t.Errorf("checks = %v, want ChecksUnknown for a merged pull request", got)
	}
}

func TestPullRequestsRefusesAnUndeclaredStateWithoutSending(t *testing.T) {
	var calls atomic.Int32
	f, _ := newTestForge(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	query := contracts.PullRequestQuery{States: []contracts.PullRequestState{0}}
	if _, err := f.PullRequests(t.Context(), testRepo(t), query, contracts.PageRequest{}); !errors.Is(err, contracts.ErrInvalidPullRequestQuery) {
		t.Fatalf("err = %v, want ErrInvalidPullRequestQuery", err)
	}
	if calls.Load() != 0 {
		t.Error("a request was sent for an undeclared state")
	}
}

func TestPullRequestsRefusesAStateTheForgeDoesNotKnow(t *testing.T) {
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", pullNodeInState(1, "DRAFT"))))
	if _, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{}); !errors.Is(err, errUnexpectedValue) {
		t.Fatalf("err = %v, want errUnexpectedValue for a state the forge does not name", err)
	}
}

func TestPullRequestsMapsTheStateOfEachPullRequest(t *testing.T) {
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", pullNodeInState(1, "OPEN"), pullNodeInState(2, "CLOSED"), pullNodeInState(3, "MERGED"))))
	page, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	want := []contracts.PullRequestState{contracts.PullRequestOpen, contracts.PullRequestClosed, contracts.PullRequestMerged}
	for index := range page.Items {
		if page.Items[index].State() != want[index] {
			t.Errorf("pull request %d state = %v, want %v", index+1, page.Items[index].State(), want[index])
		}
	}
}

func pullNodeInState(number int, state string) map[string]any {
	node := openPullNode(number, "pull", "head")
	node["state"] = state
	return node
}

func stringsOf(t *testing.T, value any) []string {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("value is a %T, want a list", value)
	}
	names := make([]string, 0, len(items))
	for index := range items {
		name, ok := items[index].(string)
		if !ok {
			t.Fatalf("item %d is a %T, want a string", index, items[index])
		}
		names = append(names, name)
	}
	return names
}

func TestPullRequestsReadsTheChecksOfTheLastCommit(t *testing.T) {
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
		{name: "a passed run", node: openPullNodeWithRollup(1, "t", "a", checkRollup(false, passedRun)), want: contracts.ChecksPassed},
		{name: "a failed run", node: openPullNodeWithRollup(1, "t", "a", checkRollup(false, passedRun, failedRun)), want: contracts.ChecksFailed},
		{name: "a pending status", node: openPullNodeWithRollup(1, "t", "a", checkRollup(false, passedRun, pendingStatus)), want: contracts.ChecksPending},
		{name: "a run in progress", node: openPullNodeWithRollup(1, "t", "a", checkRollup(false, runningRun)), want: contracts.ChecksPending},
		{name: "a context type the forge does not know", node: openPullNodeWithRollup(1, "t", "a", checkRollup(false, map[string]any{"__typename": "Mystery"})), want: contracts.ChecksUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", test.node)))
			page, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if got := page.Items[0].Checks(); got != test.want {
				t.Errorf("checks = %v, want %v", got, test.want)
			}
		})
	}
}

func TestPullRequestsOfAHeadWithMoreContextsThanOnePageIsUnknown(t *testing.T) {
	node := openPullNodeWithRollup(1, "t", "a", checkRollup(true, map[string]any{
		"__typename": "CheckRun", "name": "build", "status": "COMPLETED", "conclusion": "SUCCESS",
	}))
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", node)))
	page, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got := page.Items[0].Checks(); got != contracts.ChecksUnknown {
		t.Errorf("checks = %v, want ChecksUnknown when a later context could fail", got)
	}
}

func TestPullRequestsMapsNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusNotFound, map[string]string{"message": "Not Found"})
	})
	f, _ := newTestForge(t, mux)
	if _, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeNotFound) {
		t.Fatalf("err = %v, want ErrForgeNotFound", err)
	}
}

func TestPullRequestsMapsAMissingRepository(t *testing.T) {
	f, _ := newTestForge(t, graphQLHandler(t, nil, json.RawMessage(`{"repository":null}`)))
	if _, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeNotFound) {
		t.Fatalf("err = %v, want ErrForgeNotFound", err)
	}
}

func TestPullRequestsMapsThrottledForbidden(t *testing.T) {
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
	if _, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{}); !errors.As(err, &limited) {
		t.Fatalf("err = %v, want ForgeRateLimitedError", err)
	}
}

func TestPullRequestsMapsForbiddenWithoutThrottle(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusForbidden, map[string]string{"message": "Resource not accessible by integration"})
	})
	f, _ := newTestForge(t, mux)
	if _, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeForbidden) {
		t.Fatalf("err = %v, want ErrForgeForbidden", err)
	}
}

func TestPullRequestsRefusesAForeignHostWithoutSending(t *testing.T) {
	var calls atomic.Int32
	f, _ := newTestForge(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	foreign := mustRepo(t, "gitlab.example.com/acme/widgets")
	if _, err := f.PullRequests(t.Context(), foreign, contracts.PullRequestQuery{}, contracts.PageRequest{}); !errors.Is(err, contracts.ErrForgeWrongHost) {
		t.Fatalf("err = %v, want ErrForgeWrongHost", err)
	}
	if calls.Load() != 0 {
		t.Error("a request was sent for a foreign host")
	}
}

func TestPullRequestsRefusesAnInvalidPageLimit(t *testing.T) {
	var calls atomic.Int32
	f, _ := newTestForge(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	for _, limit := range []int{-1, contracts.MaxPageLimit + 1} {
		if _, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{Limit: limit}); !errors.Is(err, contracts.ErrInvalidPageLimit) {
			t.Errorf("limit %d: err = %v, want ErrInvalidPageLimit", limit, err)
		}
	}
	if calls.Load() != 0 {
		t.Error("a request was sent for an invalid page limit")
	}
}

func TestPullRequestsRefusesAnEmptyHeadBranch(t *testing.T) {
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", openPullNode(9, "bad head", ""))))
	if _, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{}); !errors.Is(err, contracts.ErrInvalidRef) {
		t.Fatalf("err = %v, want ErrInvalidRef for an empty head branch", err)
	}
}

func TestPullRequestsPassesTheContractConformance(t *testing.T) {
	mux := http.NewServeMux()
	f, _ := newTestForge(t, mux)
	forgetest.CheckPullRequestListerRefusesInvalidInput(t, f, testRepo(t))
}

func TestPullRequestsWithAnUnknownCheckKeepsTheOtherPulls(t *testing.T) {
	unknown := openPullNodeWithRollup(1, "unknown", "a", checkRollup(false, map[string]any{"__typename": "Mystery"}))
	known := openPullNodeWithRollup(2, "known", "b", checkRollup(false, map[string]any{"__typename": "CheckRun", "name": "build", "status": "COMPLETED", "conclusion": "SUCCESS"}))
	f, _ := newTestForge(t, graphQLHandler(t, nil, openPullsData(t, false, "", unknown, known)))
	page, err := f.PullRequests(t.Context(), testRepo(t), contracts.PullRequestQuery{}, contracts.PageRequest{})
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
