package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	testNodeID        = "PR_kwDOTest5"
	testMovedHeadSHA  = "1111111111111111111111111111111111111111"
	testRejectionBody = `{"message":"Validation Failed","errors":[{"resource":"PullRequestReviewComment","field":"body","code":"missing_field"}]}`
	testAheadBody     = `{"message":"Validation Failed","errors":[{"resource":"PullRequest","field":"ahead","code":"invalid"}]}`
	testHeadRejection = `{"message":"Validation Failed","errors":[{"field":"commit_id","code":"invalid"}]}`
	testPathPull      = "/repos/acme/widgets/pulls/5"
	testPathReviews   = "/repos/acme/widgets/pulls/5/reviews"
	testPathComments  = "/repos/acme/widgets/pulls/5/comments"
	testPathMerge     = "/repos/acme/widgets/pulls/5/merge"
)

func pullWithNodeID() map[string]any {
	pull := pullPayload(testPullNumber, "open", "", "clean")
	pull["node_id"] = testNodeID
	return pull
}

func pullAtMovedHead() map[string]any {
	pull := pullWithNodeID()
	pull["head"] = map[string]any{"ref": "feature", "sha": testMovedHeadSHA}
	return pull
}

func decodeRequest(t *testing.T, r *http.Request, out any) {
	t.Helper()
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		t.Error(err)
	}
}

func mustReviewSubmission(t *testing.T, repo contracts.ForgeRepoRef, head contracts.CommitSHA, verdict contracts.ReviewVerdict, body string) contracts.ReviewSubmission {
	t.Helper()
	review, err := contracts.NewReviewSubmission(mustPullRef(t, repo), head, verdict, body)
	if err != nil {
		t.Fatal(err)
	}
	return review
}

func mustLineComment(t *testing.T, repo contracts.ForgeRepoRef, head contracts.CommitSHA, side contracts.DiffSide) contracts.LineComment {
	t.Helper()
	comment, err := contracts.NewLineComment(mustPullRef(t, repo), head, "main.go", 12, side, "rename this")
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

type writeVerb struct {
	name    string
	method  string
	path    string
	guarded bool
	call    func(context.Context, *forge, contracts.ForgeRepoRef, contracts.CommitSHA) error
}

func writeVerbs(t *testing.T) []writeVerb {
	t.Helper()
	return []writeVerb{
		{
			name: "SubmitReview", method: http.MethodPost, path: testPathReviews, guarded: true,
			call: func(ctx context.Context, f *forge, repo contracts.ForgeRepoRef, head contracts.CommitSHA) error {
				return f.SubmitReview(ctx, mustReviewSubmission(t, repo, head, contracts.ReviewVerdictApprove, ""))
			},
		},
		{
			name: "CommentOnLine", method: http.MethodPost, path: testPathComments, guarded: true,
			call: func(ctx context.Context, f *forge, repo contracts.ForgeRepoRef, head contracts.CommitSHA) error {
				return f.CommentOnLine(ctx, mustLineComment(t, repo, head, contracts.DiffSideRight))
			},
		},
		{
			name: "MergeAtHead", method: http.MethodPut, path: testPathMerge,
			call: func(ctx context.Context, f *forge, repo contracts.ForgeRepoRef, _ contracts.CommitSHA) error {
				return f.MergeAtHead(ctx, mustMerge(t, repo))
			},
		},
	}
}

type writeServer struct {
	mu     sync.Mutex
	writes []string
}

func (s *writeServer) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.writes...)
}

func (s *writeServer) record(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, path)
}

func newWriteForge(t *testing.T, verb writeVerb, pull map[string]any, status int, answer any) (*forge, *writeServer) {
	t.Helper()
	served := &writeServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+testPathPull, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, pull)
	})
	mux.HandleFunc(verb.method+" "+verb.path, func(w http.ResponseWriter, r *http.Request) {
		served.record(r.URL.Path)
		var sent map[string]any
		decodeRequest(t, r, &sent)
		writeJSON(t, w, status, answer)
	})
	f, _ := newTestForge(t, mux)
	return f, served
}

func assertNoToken(t *testing.T, err error) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), testSecret) {
		t.Errorf("error carries the token: %v", err)
	}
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
			return f.SubmitReview(t.Context(), mustReviewSubmission(t, foreign, mustCommit(t), contracts.ReviewVerdictApprove, ""))
		},
		"CommentOnLine": func() error {
			return f.CommentOnLine(t.Context(), mustLineComment(t, foreign, mustCommit(t), contracts.DiffSideRight))
		},
		"ResolveThread": func() error {
			return f.ResolveThread(t.Context(), mustThread(t, foreign))
		},
		"UnresolveThread": func() error {
			return f.UnresolveThread(t.Context(), mustThread(t, foreign))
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
		writeJSON(t, w, http.StatusOK, pullWithNodeID())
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
		mux.HandleFunc("GET "+testPathPull, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(t, w, http.StatusOK, pullWithNodeID())
		})
		mux.HandleFunc("POST "+testPathReviews, func(w http.ResponseWriter, r *http.Request) {
			var sent map[string]any
			decodeRequest(t, r, &sent)
			if sent["event"] != test.want {
				t.Errorf("event = %v, want %s", sent["event"], test.want)
			}
			if sent["commit_id"] != testHeadSHA {
				t.Errorf("commit_id = %v, want the head %s", sent["commit_id"], testHeadSHA)
			}
			body, hasBody := sent["body"]
			if hasBody != (test.body != "") || hasBody && body != test.body {
				t.Errorf("body = %v, want %q", body, test.body)
			}
			writeJSON(t, w, http.StatusOK, map[string]any{"id": 1})
		})
		f, _ := newTestForge(t, mux)
		if err := f.SubmitReview(t.Context(), mustReviewSubmission(t, testRepo(t), mustCommit(t), test.verdict, test.body)); err != nil {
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
		mux.HandleFunc("GET "+testPathPull, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(t, w, http.StatusOK, pullWithNodeID())
		})
		mux.HandleFunc("POST "+testPathComments, func(w http.ResponseWriter, r *http.Request) {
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
		if err := f.CommentOnLine(t.Context(), mustLineComment(t, testRepo(t), mustCommit(t), side)); err != nil {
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

func TestUnresolveThreadSendsMutation(t *testing.T) {
	var seen sentGraphQL
	f, _ := newTestForge(t, graphQLHandler(t, &seen, json.RawMessage(`{"unresolveReviewThread":{"thread":{"id":"T1"}}}`)))
	if err := f.UnresolveThread(t.Context(), mustThread(t, testRepo(t))); err != nil {
		t.Fatal(err)
	}
	input, ok := seen.Variables["input"].(map[string]any)
	if !ok {
		t.Fatalf("input = %v", seen.Variables["input"])
	}
	if input["threadId"] != "T1" {
		t.Errorf("threadId = %v, want T1", input["threadId"])
	}
	if !strings.Contains(seen.Query, "unresolveReviewThread") {
		t.Error("the mutation name is missing from the query")
	}
}

func TestUnresolveThreadRefusesZeroValueWithoutRequest(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a zero thread reached the server: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)
	})
	f, _ := newTestForge(t, handler)
	if err := f.UnresolveThread(t.Context(), contracts.ThreadRef{}); !errors.Is(err, contracts.ErrInvalidRepoRef) {
		t.Fatalf("err = %v, want ErrInvalidRepoRef", err)
	}
}

func TestMergeAtHeadSendsMergeCommitAtHead(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+testPathMerge, func(w http.ResponseWriter, r *http.Request) {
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

func TestMergeAtHeadMethodRefusedReadsStateBack(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(5, "open", "", "blocked"))
	fake.mergeCode = http.StatusMethodNotAllowed
	f := newFakeForge(t, fake)
	err := f.MergeAtHead(t.Context(), mustMerge(t, testRepo(t)))
	refused, ok := errors.AsType[*contracts.ForgeMergeRefusedError](err)
	if !ok {
		t.Fatalf("err = %v, want ForgeMergeRefusedError", err)
	}
	if refused.State != contracts.MergeStateBlocked {
		t.Errorf("refused state = %v, want blocked", refused.State)
	}
	if got := len(fake.callsTo(endpointPull)); got != 1 {
		t.Errorf("pull request read %d times after a refused merge, want 1", got)
	}
	assertNoToken(t, err)
}

func TestMergeAtHeadMethodRefusedWithoutStateIsWriteRefused(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(5, "open", "", "computing"))
	fake.mergeCode = http.StatusMethodNotAllowed
	f := newFakeForge(t, fake)
	err := f.MergeAtHead(t.Context(), mustMerge(t, testRepo(t)))
	if !errors.Is(err, contracts.ErrForgeWriteRefused) {
		t.Fatalf("err = %v, want ErrForgeWriteRefused", err)
	}
	if _, ok := errors.AsType[*contracts.ForgeMergeRefusedError](err); ok {
		t.Errorf("err = %v, want no ForgeMergeRefusedError without a merge state", err)
	}
	assertNoToken(t, err)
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

func TestGuardedWritesRefuseMovedHeadWithoutWriting(t *testing.T) {
	for _, verb := range writeVerbs(t) {
		if !verb.guarded {
			continue
		}
		f, served := newWriteForge(t, verb, pullAtMovedHead(), http.StatusOK, map[string]any{"id": 1})
		err := verb.call(t.Context(), f, testRepo(t), mustCommit(t))
		if !errors.Is(err, contracts.ErrHeadMoved) {
			t.Errorf("%s: err = %v, want ErrHeadMoved", verb.name, err)
		}
		if writes := served.recorded(); len(writes) != 0 {
			t.Errorf("%s: sent %v after a moved head, want no write", verb.name, writes)
		}
	}
}

func TestWritesMapForbiddenToAccessErrorWithoutToken(t *testing.T) {
	for _, verb := range writeVerbs(t) {
		f, _ := newWriteForge(t, verb, pullWithNodeID(), http.StatusForbidden, map[string]string{"message": "Resource not accessible by integration"})
		err := verb.call(t.Context(), f, testRepo(t), mustCommit(t))
		if !errors.Is(err, contracts.ErrForgeForbidden) {
			t.Errorf("%s: err = %v, want ErrForgeForbidden", verb.name, err)
		}
		assertNoToken(t, err)
	}
}

func TestWritesMapRejectedToErrForgeWriteRefusedWhateverTheBody(t *testing.T) {
	for _, body := range []string{testRejectionBody, testHeadRejection, testAheadBody} {
		var answer map[string]any
		if err := json.Unmarshal([]byte(body), &answer); err != nil {
			t.Fatal(err)
		}
		for _, verb := range writeVerbs(t) {
			f, _ := newWriteForge(t, verb, pullWithNodeID(), http.StatusUnprocessableEntity, answer)
			err := verb.call(t.Context(), f, testRepo(t), mustCommit(t))
			if !errors.Is(err, contracts.ErrForgeWriteRefused) {
				t.Errorf("%s answering %s: err = %v, want ErrForgeWriteRefused", verb.name, body, err)
			}
			if errors.Is(err, contracts.ErrHeadMoved) {
				t.Errorf("%s answering %s: a 422 became ErrHeadMoved", verb.name, body)
			}
			if err != nil && strings.Contains(err.Error(), "Validation Failed") {
				t.Errorf("%s: error carries the GitHub body: %v", verb.name, err)
			}
			assertNoToken(t, err)
		}
	}
}

func TestReviewWritesDoNotMapConflictToErrHeadMoved(t *testing.T) {
	for _, verb := range writeVerbs(t) {
		if !verb.guarded {
			continue
		}
		f, _ := newWriteForge(t, verb, pullWithNodeID(), http.StatusConflict, map[string]string{"message": "Conflict"})
		err := verb.call(t.Context(), f, testRepo(t), mustCommit(t))
		if errors.Is(err, contracts.ErrHeadMoved) {
			t.Errorf("%s: a 409 became ErrHeadMoved, which only a merge answers", verb.name)
		}
		if !errors.Is(err, errUnexpectedStatus) {
			t.Errorf("%s: err = %v, want errUnexpectedStatus", verb.name, err)
		}
	}
}
