package github

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const testNodeID = "PR_kwDOTest5"

func pullWithNodeID(node string) map[string]any {
	pull := pullPayload(testPullNumber, "open", "", "clean")
	pull["node_id"] = node
	return pull
}

func decodeRequest(t *testing.T, r *http.Request, out any) {
	t.Helper()
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		t.Error(err)
	}
}

func mustReviewSubmission(t *testing.T, repo contracts.ForgeRepoRef, verdict contracts.ReviewVerdict, body string) contracts.ReviewSubmission {
	t.Helper()
	review, err := contracts.NewReviewSubmission(mustPullRef(t, repo), verdict, body)
	if err != nil {
		t.Fatal(err)
	}
	return review
}

func mustLineComment(t *testing.T, repo contracts.ForgeRepoRef, side contracts.DiffSide) contracts.LineComment {
	t.Helper()
	comment, err := contracts.NewLineComment(mustPullRef(t, repo), "main.go", 12, side, "rename this")
	if err != nil {
		t.Fatal(err)
	}
	return comment
}

func mustMerge(t *testing.T, repo contracts.ForgeRepoRef) contracts.PullRequestMerge {
	t.Helper()
	merge, err := contracts.NewPullRequestMerge(mustPullRef(t, repo), contracts.MergeMethodMerge, mustCommit(t))
	if err != nil {
		t.Fatal(err)
	}
	return merge
}

func mustThread(t *testing.T, repo contracts.ForgeRepoRef) contracts.ThreadRef {
	t.Helper()
	thread, err := contracts.NewThreadRef(mustPullRef(t, repo), "T1")
	if err != nil {
		t.Fatal(err)
	}
	return thread
}

func TestReviewVerbsRefuseForeignHost(t *testing.T) {
	foreign := mustRepo(t, "ghe.example.com/acme/widgets")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a foreign-host call reached the server: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)
	})
	f, _ := newTestForge(t, handler)
	calls := map[string]func() error{
		"MarkReadyForReview": func() error {
			return f.MarkReadyForReview(t.Context(), mustPullRef(t, foreign))
		},
		"SubmitReview": func() error {
			return f.SubmitReview(t.Context(), mustReviewSubmission(t, foreign, contracts.ReviewVerdictApprove, ""))
		},
		"CommentOnLine": func() error {
			return f.CommentOnLine(t.Context(), mustLineComment(t, foreign, contracts.DiffSideRight))
		},
		"ResolveThread": func() error {
			return f.ResolveThread(t.Context(), mustThread(t, foreign))
		},
		"MergeAtHead": func() error {
			return f.MergeAtHead(t.Context(), mustMerge(t, foreign))
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, contracts.ErrForgeWrongHost) {
			t.Errorf("%s: err = %v, want ErrForgeWrongHost", name, err)
		}
	}
}

func TestMarkReadyForReviewSendsMutationWithNodeID(t *testing.T) {
	var seen sentGraphQL
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, pullWithNodeID(testNodeID))
	})
	mux.Handle("POST /graphql", graphQLHandler(t, &seen, json.RawMessage(`{"markPullRequestReadyForReview":{"pullRequest":{"id":"`+testNodeID+`"}}}`)))
	f, _ := newTestForge(t, mux)
	if err := f.MarkReadyForReview(t.Context(), mustPullRef(t, testRepo(t))); err != nil {
		t.Fatal(err)
	}
	input, ok := seen.Variables["input"].(map[string]any)
	if !ok {
		t.Fatalf("input = %v", seen.Variables["input"])
	}
	if input["pullRequestId"] != testNodeID {
		t.Errorf("pullRequestId = %v, want %s", input["pullRequestId"], testNodeID)
	}
	if !strings.Contains(seen.Query, "markPullRequestReadyForReview") {
		t.Error("the mutation name is missing from the query")
	}
}

func TestMarkReadyForReviewRefusesPullWithoutNodeID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, pullPayload(testPullNumber, "open", "", "clean"))
	})
	f, _ := newTestForge(t, mux)
	if err := f.MarkReadyForReview(t.Context(), mustPullRef(t, testRepo(t))); !errors.Is(err, errUnexpectedValue) {
		t.Fatalf("err = %v, want errUnexpectedValue", err)
	}
}

func TestSubmitReviewSendsEventForEachVerdict(t *testing.T) {
	tests := []struct {
		verdict contracts.ReviewVerdict
		body    string
		want    string
	}{
		{contracts.ReviewVerdictApprove, "", "APPROVE"},
		{contracts.ReviewVerdictRequestChanges, "rename the fields", "REQUEST_CHANGES"},
		{contracts.ReviewVerdictComment, "looks good so far", "COMMENT"},
	}
	for _, test := range tests {
		mux := http.NewServeMux()
		mux.HandleFunc("POST /repos/acme/widgets/pulls/5/reviews", func(w http.ResponseWriter, r *http.Request) {
			var sent map[string]any
			decodeRequest(t, r, &sent)
			if sent["event"] != test.want {
				t.Errorf("event = %v, want %s", sent["event"], test.want)
			}
			body, hasBody := sent["body"]
			if hasBody != (test.body != "") || hasBody && body != test.body {
				t.Errorf("body = %v, want %q", body, test.body)
			}
			writeJSON(t, w, http.StatusOK, map[string]any{"id": 1})
		})
		f, _ := newTestForge(t, mux)
		if err := f.SubmitReview(t.Context(), mustReviewSubmission(t, testRepo(t), test.verdict, test.body)); err != nil {
			t.Errorf("%v: %v", test.verdict, err)
		}
	}
}

func TestSubmitReviewRefusesZeroValueWithoutRequest(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a zero review reached the server: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)
	})
	f, _ := newTestForge(t, handler)
	if err := f.SubmitReview(t.Context(), contracts.ReviewSubmission{}); !errors.Is(err, contracts.ErrInvalidRef) {
		t.Fatalf("err = %v, want ErrInvalidRef", err)
	}
}

func TestCommentOnLineSendsHeadCommitAndSide(t *testing.T) {
	tests := map[contracts.DiffSide]string{
		contracts.DiffSideLeft:  "LEFT",
		contracts.DiffSideRight: "RIGHT",
	}
	for side, want := range tests {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /repos/acme/widgets/pulls/5", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(t, w, http.StatusOK, pullWithNodeID(testNodeID))
		})
		mux.HandleFunc("POST /repos/acme/widgets/pulls/5/comments", func(w http.ResponseWriter, r *http.Request) {
			var sent struct {
				Body     string `json:"body"`
				CommitID string `json:"commit_id"`
				Path     string `json:"path"`
				Line     int    `json:"line"`
				Side     string `json:"side"`
			}
			decodeRequest(t, r, &sent)
			if sent.CommitID != testHeadSHA || sent.Path != "main.go" || sent.Line != 12 || sent.Side != want || sent.Body != "rename this" {
				t.Errorf("sent = %+v, side want %s", sent, want)
			}
			writeJSON(t, w, http.StatusCreated, map[string]any{"id": 2})
		})
		f, _ := newTestForge(t, mux)
		if err := f.CommentOnLine(t.Context(), mustLineComment(t, testRepo(t), side)); err != nil {
			t.Errorf("%v: %v", side, err)
		}
	}
}

func TestCommentOnLineRefusesZeroValueWithoutRequest(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a zero comment reached the server: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)
	})
	f, _ := newTestForge(t, handler)
	if err := f.CommentOnLine(t.Context(), contracts.LineComment{}); !errors.Is(err, contracts.ErrInvalidRef) {
		t.Fatalf("err = %v, want ErrInvalidRef", err)
	}
}

func TestResolveThreadSendsMutation(t *testing.T) {
	var seen sentGraphQL
	f, _ := newTestForge(t, graphQLHandler(t, &seen, json.RawMessage(`{"resolveReviewThread":{"thread":{"id":"T1"}}}`)))
	if err := f.ResolveThread(t.Context(), mustThread(t, testRepo(t))); err != nil {
		t.Fatal(err)
	}
	input, ok := seen.Variables["input"].(map[string]any)
	if !ok {
		t.Fatalf("input = %v", seen.Variables["input"])
	}
	if input["threadId"] != "T1" {
		t.Errorf("threadId = %v, want T1", input["threadId"])
	}
	if !strings.Contains(seen.Query, "resolveReviewThread") {
		t.Error("the mutation name is missing from the query")
	}
}

func TestResolveThreadRefusesZeroValueWithoutRequest(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a zero thread reached the server: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)
	})
	f, _ := newTestForge(t, handler)
	if err := f.ResolveThread(t.Context(), contracts.ThreadRef{}); !errors.Is(err, contracts.ErrInvalidRepoRef) {
		t.Fatalf("err = %v, want ErrInvalidRepoRef", err)
	}
}

func TestMergeAtHeadSendsMergeCommitAtHead(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /repos/acme/widgets/pulls/5/merge", func(w http.ResponseWriter, r *http.Request) {
		var sent map[string]string
		decodeRequest(t, r, &sent)
		if sent["merge_method"] != "merge" || sent["sha"] != testCommit {
			t.Errorf("sent = %v, want merge_method merge and sha %s", sent, testCommit)
		}
		writeJSON(t, w, http.StatusOK, map[string]bool{"merged": true})
	})
	f, _ := newTestForge(t, mux)
	if err := f.MergeAtHead(t.Context(), mustMerge(t, testRepo(t))); err != nil {
		t.Fatal(err)
	}
}

func TestMergeAtHeadMovedHeadIsErrHeadMoved(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(5, "open", "", "clean"))
	fake.mergeCode = http.StatusConflict
	f := newFakeForge(t, fake)
	err := f.MergeAtHead(t.Context(), mustMerge(t, testRepo(t)))
	if !errors.Is(err, contracts.ErrHeadMoved) {
		t.Fatalf("err = %v, want ErrHeadMoved", err)
	}
	if got := len(fake.callsTo(endpointPull)); got != 0 {
		t.Errorf("pull request read %d times after a moved head, want 0", got)
	}
}

func TestMergeAtHeadRefusalReadsStateBack(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(5, "open", "", "blocked"))
	fake.mergeCode = http.StatusMethodNotAllowed
	fake.checkRuns = []map[string]any{checkRunFixture(1, "build", "completed", "failure")}
	fake.reviews = []map[string]any{reviewPayload(3, "APPROVED", "2026-11-20T09:00:00Z")}
	f := newFakeForge(t, fake)
	var refused *contracts.ForgeMergeRefusedError
	err := f.MergeAtHead(t.Context(), mustMerge(t, testRepo(t)))
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v, want ForgeMergeRefusedError", err)
	}
	if refused.State != contracts.MergeStateBlocked {
		t.Errorf("refused state = %v, want blocked", refused.State)
	}
	if got := len(fake.callsTo(endpointPull)); got != 1 {
		t.Errorf("pull request read %d times, want 1", got)
	}
	for _, kind := range []endpoint{endpointCheckRuns, endpointStatuses, endpointReviews} {
		if got := len(fake.callsTo(kind)); got != 0 {
			t.Errorf("endpoint %d read %d times on a merge refusal, want 0", kind, got)
		}
	}
}

func TestMergeAtHeadSucceedsOnOK(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(5, "open", "", "clean"))
	f := newFakeForge(t, fake)
	if err := f.MergeAtHead(t.Context(), mustMerge(t, testRepo(t))); err != nil {
		t.Fatal(err)
	}
}

func TestMergeAtHeadRefusesZeroValueWithoutRequest(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a zero merge reached the server: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)
	})
	f, _ := newTestForge(t, handler)
	if err := f.MergeAtHead(t.Context(), contracts.PullRequestMerge{}); !errors.Is(err, contracts.ErrInvalidRef) {
		t.Fatalf("err = %v, want ErrInvalidRef", err)
	}
}
