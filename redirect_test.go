package github

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestForgeRefusesARedirectToAnotherHost(t *testing.T) {
	var foreignCalls atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		foreignCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(foreign.Close)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, foreign.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(api.Close)

	apiOnLocalhost := strings.Replace(api.URL, "127.0.0.1", "localhost", 1)
	apiEndpoints, err := parseEndpoints(apiOnLocalhost, apiOnLocalhost+"/graphql")
	if err != nil {
		t.Fatal(err)
	}
	f := newForge(mustHost(t), &fakeCreds{token: mustToken(t)}, apiEndpoints, api.Client(), fixedClock)

	_, err = f.fetchPull(t.Context(), mustPullRef(t, testRepo(t)), "")
	if !errors.Is(err, errForeignRedirect) {
		t.Errorf("error = %v, want errForeignRedirect", err)
	}
	if calls := foreignCalls.Load(); calls != 0 {
		t.Errorf("the foreign host received %d requests, want none", calls)
	}
}
