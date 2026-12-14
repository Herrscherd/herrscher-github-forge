package github

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultThreadPage = 30
	priorCommitSHA    = "1111111111111111111111111111111111111111"
	mergeDocsURL      = "https://docs.github.com/rest/pulls/pulls#merge-a-pull-request"
	headModifiedText  = "Head branch was modified. Review and try the merge again."
)

func reviewStateOf(event string) string {
	switch event {
	case reviewEventApprove:
		return "APPROVED"
	case reviewEventChanges:
		return "CHANGES_REQUESTED"
	case reviewEventComment:
		return "COMMENTED"
	}
	return ""
}

type reviewPost struct {
	Event    string `json:"event"`
	CommitID string `json:"commit_id"`
}

type commentPost struct {
	Body     string `json:"body"`
	CommitID string `json:"commit_id"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
}

type mergePost struct {
	SHA string `json:"sha"`
}

type graphQLCall struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

func (g *fakeGitHub) head() string {
	branch, ok := g.pull["head"].(map[string]any)
	if !ok {
		return ""
	}
	sha, ok := branch["sha"].(string)
	if !ok {
		return ""
	}
	return sha
}

func (g *fakeGitHub) knownCommit(commit string) bool {
	return commit == g.head() || slices.Contains(g.history, commit)
}

func (g *fakeGitHub) decode(r *http.Request, out any) {
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		g.t.Error(err)
	}
}

func (g *fakeGitHub) refuseUnknownCommit(w http.ResponseWriter, commit string) bool {
	if g.knownCommit(commit) {
		return false
	}
	g.bill(w, false)
	writeJSON(g.t, w, http.StatusUnprocessableEntity, map[string]any{
		"message": "Validation Failed",
		"errors":  []map[string]string{{"field": "commit_id", "code": "invalid"}},
	})
	return true
}

func (g *fakeGitHub) postReview(w http.ResponseWriter, r *http.Request) {
	var sent reviewPost
	g.decode(r, &sent)
	if g.refuseUnknownCommit(w, sent.CommitID) {
		return
	}
	id := len(g.reviews) + 1
	g.reviews = append(g.reviews, map[string]any{
		"id":           id,
		"state":        reviewStateOf(sent.Event),
		"submitted_at": testNow().Add(time.Duration(id) * time.Minute).Format(time.RFC3339),
		"commit_id":    sent.CommitID,
	})
	g.bill(w, false)
	writeJSON(g.t, w, http.StatusOK, map[string]int{"id": id})
}

func (g *fakeGitHub) postComment(w http.ResponseWriter, r *http.Request) {
	var sent commentPost
	g.decode(r, &sent)
	if g.refuseUnknownCommit(w, sent.CommitID) {
		return
	}
	id := len(g.threads) + 1
	g.threads = append(g.threads, threadFixture(id, sent))
	g.bill(w, false)
	writeJSON(g.t, w, http.StatusCreated, map[string]int{"id": id})
}

func threadFixture(id int, sent commentPost) map[string]any {
	return map[string]any{
		"id":           "T" + strconv.Itoa(id),
		"isResolved":   false,
		"path":         sent.Path,
		"line":         sent.Line,
		"originalLine": sent.Line,
		"comments": map[string]any{
			"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
			"nodes": []map[string]any{{
				"body":              sent.Body,
				"createdAt":         testNow().Format(time.RFC3339),
				"authorAssociation": "NONE",
				"author":            map[string]any{"__typename": "User", "login": "octocat", "databaseId": 1},
			}},
		},
	}
}

func (g *fakeGitHub) merge(w http.ResponseWriter, r *http.Request) {
	if g.mergeCode != http.StatusOK {
		g.bill(w, false)
		writeJSON(g.t, w, g.mergeCode, map[string]bool{"merged": false})
		return
	}
	var sent mergePost
	g.decode(r, &sent)
	if sent.SHA != "" && sent.SHA != g.head() {
		g.bill(w, false)
		writeJSON(g.t, w, http.StatusConflict, map[string]string{"message": headModifiedText, "documentation_url": mergeDocsURL})
		return
	}
	g.pull["state"] = "closed"
	g.pull["merged_at"] = testNow().Format(time.RFC3339)
	g.bill(w, false)
	writeJSON(g.t, w, http.StatusOK, map[string]bool{"merged": true})
}

func (g *fakeGitHub) graphQL(w http.ResponseWriter, r *http.Request) {
	var sent graphQLCall
	g.decode(r, &sent)
	g.bill(w, false)
	if !strings.Contains(sent.Query, "reviewThreads(") {
		g.t.Errorf("GraphQL query the fake does not serve: %q", sent.Query)
		writeJSON(g.t, w, http.StatusBadRequest, map[string]string{"message": "unsupported query"})
		return
	}
	start := min(threadCursor(sent.Variables), len(g.threads))
	end := min(start+threadPageSize(sent.Variables), len(g.threads))
	next := ""
	if end < len(g.threads) {
		next = strconv.Itoa(end)
	}
	graphQLData(g.t, w, map[string]any{"repository": map[string]any{"pullRequest": map[string]any{"reviewThreads": map[string]any{
		"pageInfo": map[string]any{"hasNextPage": next != "", "endCursor": next},
		"nodes":    append([]map[string]any{}, g.threads[start:end]...),
	}}}})
}

func threadPageSize(variables map[string]any) int {
	size, ok := variables["first"].(float64)
	if !ok || size < 1 {
		return defaultThreadPage
	}
	return int(size)
}

func threadCursor(variables map[string]any) int {
	after, ok := variables["after"].(string)
	if !ok {
		return 0
	}
	index, err := strconv.Atoi(after)
	if err != nil || index < 0 {
		return 0
	}
	return index
}
