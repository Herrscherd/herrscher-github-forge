package github

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const unknownCommitSHA = "2222222222222222222222222222222222222222"

func postToFake(t *testing.T, fake *fakeGitHub, path, body string) int {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
	recorder := httptest.NewRecorder()
	fake.ServeHTTP(recorder, request)
	return recorder.Code
}

func TestFakeGitHubRefusesAReviewOnACommitUnknownToThePullRequest(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(testPullNumber, "open", "", "clean"))
	code := postToFake(t, fake, "/repos/acme/widgets/pulls/5/reviews", `{"event":"COMMENT","commit_id":"`+unknownCommitSHA+`"}`)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", code, http.StatusUnprocessableEntity)
	}
	if len(fake.reviews) != 0 {
		t.Fatalf("reviews = %d, want none written", len(fake.reviews))
	}
}

func TestFakeGitHubRefusesACommentOnACommitUnknownToThePullRequest(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(testPullNumber, "open", "", "clean"))
	code := postToFake(t, fake, "/repos/acme/widgets/pulls/5/comments", `{"body":"x","path":"main.go","line":12,"commit_id":"`+unknownCommitSHA+`"}`)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", code, http.StatusUnprocessableEntity)
	}
	if len(fake.threads) != 0 {
		t.Fatalf("threads = %d, want none written", len(fake.threads))
	}
}

func TestFakeGitHubAcceptsAReviewOnAPriorCommitOfThePullRequest(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(testPullNumber, "open", "", "clean"))
	code := postToFake(t, fake, "/repos/acme/widgets/pulls/5/reviews", `{"event":"COMMENT","commit_id":"`+priorCommitSHA+`"}`)
	if code != http.StatusOK {
		t.Fatalf("status = %d, want %d", code, http.StatusOK)
	}
	if len(fake.reviews) != 1 {
		t.Fatalf("reviews = %d, want one written", len(fake.reviews))
	}
}
