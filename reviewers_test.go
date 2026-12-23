package github

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/forgetest"
)

const (
	reviewersPullPath = "GET /repos/acme/widgets/pulls/5"
	reviewedHeadSHA   = "1111111111111111111111111111111111111111"
	reviewedOlderSHA  = "2222222222222222222222222222222222222222"
)

func reviewerAccount(login, kind string) map[string]any {
	return map[string]any{"login": login, "id": 1, "type": kind}
}

func reviewerFixture(id int, login, state, submittedAt string) map[string]any {
	return map[string]any{
		"id":           id,
		"state":        state,
		"submitted_at": submittedAt,
		"commit_id":    reviewedHeadSHA,
		"user":         reviewerAccount(login, "User"),
	}
}

func reviewOnCommit(review map[string]any, commit string) map[string]any {
	review["commit_id"] = commit
	return review
}

func reviewersHandler(t *testing.T, reviewPages [][]any, requested, teams []any) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(reviewersPullPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, openPullPayload(5, "Add widgets", "feat/widgets", false))
	})
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5/requested_reviewers", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{"users": requested, "teams": teams})
	})
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5/reviews", func(w http.ResponseWriter, r *http.Request) {
		number, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil || number < 1 || number > len(reviewPages) {
			t.Errorf("unexpected reviews page %q", r.URL.Query().Get("page"))
			writeJSON(t, w, http.StatusOK, []any{})
			return
		}
		if number < len(reviewPages) {
			w.Header().Set(headerLink, fmt.Sprintf(`<https://api.github.com/repos/acme/widgets/pulls/5/reviews?page=%d>; rel="next"`, number+1))
		}
		writeJSON(t, w, http.StatusOK, reviewPages[number-1])
	})
	return mux
}

func listReviewers(t *testing.T, handler http.Handler) []contracts.PullRequestReviewer {
	t.Helper()
	f, _ := newTestForge(t, handler)
	reviewers, err := f.PullRequestReviewers(t.Context(), mustPullRef(t, testRepo(t)))
	if err != nil {
		t.Fatal(err)
	}
	return reviewers
}

func reviewerStates(reviewers []contracts.PullRequestReviewer) []string {
	states := make([]string, 0, len(reviewers))
	for _, reviewer := range reviewers {
		states = append(states, reviewer.Account()+":"+reviewer.State().String())
	}
	return states
}

func TestPullRequestReviewersListsRequestedAndReviewedAccountsByName(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{reviewerFixture(1, "mona", "APPROVED", "2026-11-20T09:00:00Z")}},
		[]any{reviewerAccount("zed", "User"), reviewerAccount("amy", "User")},
		nil,
	)
	got := reviewerStates(listReviewers(t, handler))
	want := []string{"amy:pending", "mona:approved", "zed:pending"}
	if !slices.Equal(got, want) {
		t.Errorf("reviewers = %v, want %v in name order", got, want)
	}
}

func TestPullRequestReviewersExcludesTheAuthorWhateverTheCase(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{
			reviewerFixture(1, "octocat", "COMMENTED", "2026-11-20T09:00:00Z"),
			reviewerFixture(2, "OctoCat", "APPROVED", "2026-11-21T09:00:00Z"),
		}},
		[]any{reviewerAccount("octocat", "User")},
		nil,
	)
	if got := listReviewers(t, handler); len(got) != 0 {
		t.Errorf("reviewers = %v, want the author left out", reviewerStates(got))
	}
}

func TestPullRequestReviewersDerivesStateFromTheLatestUndismissedReview(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{
			reviewerFixture(1, "lee", "CHANGES_REQUESTED", "2026-11-22T09:00:00Z"),
			reviewerFixture(2, "lee", "APPROVED", "2026-11-20T09:00:00Z"),
			reviewerFixture(3, "kim", "CHANGES_REQUESTED", "2026-11-20T09:00:00Z"),
			reviewerFixture(4, "kim", "DISMISSED", "2026-11-21T09:00:00Z"),
			reviewerFixture(5, "ann", "DISMISSED", "2026-11-21T09:00:00Z"),
			reviewerFixture(6, "bo", "COMMENTED", "2026-11-20T09:00:00Z"),
		}},
		nil,
		nil,
	)
	got := reviewerStates(listReviewers(t, handler))
	want := []string{"bo:commented", "kim:changes_requested", "lee:changes_requested"}
	if !slices.Equal(got, want) {
		t.Errorf("reviewers = %v, want %v: the latest submitted review decides and a dismissed one is skipped", got, want)
	}
}

func TestPullRequestReviewersKeepsAChangesRequestWhenRequestedAgain(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{reviewerFixture(1, "lee", "CHANGES_REQUESTED", "2026-11-20T09:00:00Z")}},
		[]any{reviewerAccount("lee", "User"), reviewerAccount("kim", "User")},
		nil,
	)
	got := reviewerStates(listReviewers(t, handler))
	want := []string{"kim:pending", "lee:changes_requested"}
	if !slices.Equal(got, want) {
		t.Errorf("reviewers = %v, want %v: a changes request stays blocking when the reviewer is requested again", got, want)
	}
}

func TestPullRequestReviewersIgnoresPendingReviews(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{reviewerFixture(1, "pia", "PENDING", "2026-11-20T09:00:00Z")}},
		nil,
		nil,
	)
	if got := listReviewers(t, handler); len(got) != 0 {
		t.Errorf("reviewers = %v, want a pending review to name nobody", reviewerStates(got))
	}
}

func TestPullRequestReviewersSkipsDeletedAccounts(t *testing.T) {
	ghost := reviewerFixture(1, "ghost", "APPROVED", "2026-11-20T09:00:00Z")
	ghost["user"] = nil
	handler := reviewersHandler(t, [][]any{{ghost}}, nil, nil)
	if got := listReviewers(t, handler); len(got) != 0 {
		t.Errorf("reviewers = %v, want a deleted account left out", reviewerStates(got))
	}
}

func TestPullRequestReviewersListsBots(t *testing.T) {
	bot := reviewerFixture(1, "dependabot[bot]", "COMMENTED", "2026-11-20T09:00:00Z")
	bot["user"] = reviewerAccount("dependabot[bot]", "Bot")
	handler := reviewersHandler(t, [][]any{{bot}}, nil, nil)
	got := reviewerStates(listReviewers(t, handler))
	if want := []string{"dependabot[bot]:commented"}; !slices.Equal(got, want) {
		t.Errorf("reviewers = %v, want %v: a bot is an account too", got, want)
	}
}

func TestPullRequestReviewersMarksAnApprovalOnAnotherCommitStale(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{
			reviewOnCommit(reviewerFixture(1, "mona", "APPROVED", "2026-11-20T09:00:00Z"), reviewedOlderSHA),
			reviewOnCommit(reviewerFixture(2, "lee", "APPROVED", "2026-11-20T09:00:00Z"), reviewedHeadSHA),
		}},
		nil,
		nil,
	)
	reviewers := listReviewers(t, handler)
	stale := make(map[string]bool, len(reviewers))
	for _, reviewer := range reviewers {
		stale[reviewer.Account()] = reviewer.Stale()
	}
	if !stale["mona"] || stale["lee"] {
		t.Errorf("stale = %v, want mona stale on the older commit and lee current on the head", stale)
	}
}

func TestPullRequestReviewersRefusesAMalformedReviewCommit(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{reviewOnCommit(reviewerFixture(1, "mona", "APPROVED", "2026-11-20T09:00:00Z"), "not-a-sha")}},
		nil,
		nil,
	)
	f, _ := newTestForge(t, handler)
	if _, err := f.PullRequestReviewers(t.Context(), mustPullRef(t, testRepo(t))); err == nil {
		t.Fatal("PullRequestReviewers accepted a review with a malformed commit")
	}
}

func TestPullRequestReviewersFollowsEveryReviewPage(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{
			{reviewerFixture(1, "ann", "APPROVED", "2026-11-20T09:00:00Z")},
			{reviewerFixture(2, "rae", "APPROVED", "2026-11-21T09:00:00Z")},
		},
		nil,
		nil,
	)
	got := reviewerStates(listReviewers(t, handler))
	if want := []string{"ann:approved", "rae:approved"}; !slices.Equal(got, want) {
		t.Errorf("reviewers = %v, want %v from both pages", got, want)
	}
}

func TestPullRequestReviewersListsEachAccountOnce(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{
			reviewerFixture(1, "sol", "COMMENTED", "2026-11-20T09:00:00Z"),
			reviewerFixture(2, "sol", "COMMENTED", "2026-11-21T09:00:00Z"),
		}},
		[]any{reviewerAccount("sol", "User")},
		nil,
	)
	got := reviewerStates(listReviewers(t, handler))
	if want := []string{"sol:pending"}; !slices.Equal(got, want) {
		t.Errorf("reviewers = %v, want %v: a request now makes the account pending once", got, want)
	}
}

func TestPullRequestReviewersFollowsEveryRequestedReviewerPage(t *testing.T) {
	inner := reviewersHandler(t, [][]any{{}}, nil, nil)
	requestedPages := []map[string]any{
		{"users": []any{reviewerAccount("alice", "User")}, "teams": []any{}},
		{"users": []any{reviewerAccount("bob", "User")}, "teams": []any{map[string]any{"slug": "core"}}},
		{"users": []any{reviewerAccount("carol", "User")}, "teams": []any{}},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/requested_reviewers") {
			inner.ServeHTTP(w, r)
			return
		}
		number, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil || number < 1 || number > len(requestedPages) {
			t.Errorf("unexpected requested reviewers page %q", r.URL.Query().Get("page"))
			writeJSON(t, w, http.StatusOK, map[string]any{"users": []any{}, "teams": []any{}})
			return
		}
		if number < len(requestedPages) {
			w.Header().Set(headerLink, fmt.Sprintf(`<https://api.github.com/repos/acme/widgets/pulls/5/requested_reviewers?page=%d>; rel="next"`, number+1))
		}
		writeJSON(t, w, http.StatusOK, requestedPages[number-1])
	})
	got := reviewerStates(listReviewers(t, handler))
	want := []string{"alice:pending", "bob:pending", "carol:pending"}
	if !slices.Equal(got, want) {
		t.Errorf("reviewers = %v, want every requested account across pages %v", got, want)
	}
}

func TestPullRequestReviewersIgnoresRequestedTeams(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{}},
		nil,
		[]any{map[string]any{"slug": "core", "name": "core"}},
	)
	if got := listReviewers(t, handler); len(got) != 0 {
		t.Errorf("reviewers = %v, want a requested team to name no account", reviewerStates(got))
	}
}

func TestPullRequestReviewersRefusesAnUnknownReviewState(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{reviewerFixture(1, "ann", "SURPRISED", "2026-11-20T09:00:00Z")}},
		nil,
		nil,
	)
	f, _ := newTestForge(t, handler)
	_, err := f.PullRequestReviewers(t.Context(), mustPullRef(t, testRepo(t)))
	if !errors.Is(err, errUnexpectedValue) {
		t.Errorf("error = %v, want errUnexpectedValue for a state the plugin cannot map", err)
	}
}

func TestPullRequestReviewersPropagatesAForbiddenReviewsListing(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(reviewersPullPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, openPullPayload(5, "Add widgets", "feat/widgets", false))
	})
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5/reviews", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusForbidden, map[string]any{"message": "forbidden"})
	})
	f, _ := newTestForge(t, mux)
	reviewers, err := f.PullRequestReviewers(t.Context(), mustPullRef(t, testRepo(t)))
	if !errors.Is(err, contracts.ErrForgeForbidden) {
		t.Errorf("error = %v, want ErrForgeForbidden: a reviewer list is not degraded to empty", err)
	}
	if reviewers != nil {
		t.Errorf("reviewers = %v, want none with an error", reviewerStates(reviewers))
	}
}

func TestPullRequestReviewersRefusesAListingOverTheReadLimit(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(reviewersPullPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, openPullPayload(5, "Add widgets", "feat/widgets", false))
	})
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5/reviews", func(w http.ResponseWriter, r *http.Request) {
		number, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil {
			t.Errorf("unexpected reviews page %q: %v", r.URL.Query().Get("page"), err)
			return
		}
		w.Header().Set(headerLink, fmt.Sprintf(`<https://api.github.com/repos/acme/widgets/pulls/5/reviews?page=%d>; rel="next"`, number+1))
		writeJSON(t, w, http.StatusOK, []any{reviewerFixture(1, "ann", "APPROVED", "2026-11-20T09:00:00Z")})
	})
	f, _ := newTestForge(t, mux)
	_, err := f.PullRequestReviewers(t.Context(), mustPullRef(t, testRepo(t)))
	if !errors.Is(err, errTooManyPages) {
		t.Errorf("error = %v, want errTooManyPages rather than a truncated list", err)
	}
}

func TestPullRequestReviewersOfAMissingPullRequestIsNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(reviewersPullPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusNotFound, map[string]any{"message": "Not Found"})
	})
	f, _ := newTestForge(t, mux)
	_, err := f.PullRequestReviewers(t.Context(), mustPullRef(t, testRepo(t)))
	if !errors.Is(err, contracts.ErrForgeNotFound) {
		t.Errorf("error = %v, want ErrForgeNotFound", err)
	}
}

func TestPullRequestReviewersPassesTheContractConformance(t *testing.T) {
	handler := reviewersHandler(t,
		[][]any{{reviewerFixture(1, "zed", "APPROVED", "2026-11-20T09:00:00Z"), reviewerFixture(2, "amy", "COMMENTED", "2026-11-20T09:00:00Z")}},
		[]any{reviewerAccount("mona", "User")},
		nil,
	)
	f, _ := newTestForge(t, handler)
	forgetest.CheckPullRequestReviewersSortedOnce(t, f, mustPullRef(t, testRepo(t)))
}
