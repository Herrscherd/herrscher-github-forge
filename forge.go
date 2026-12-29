package github

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/forge"
)

type account struct {
	host             contracts.ForgeHost
	creds            forge.Credentials
	api              endpoints
	client           *http.Client
	now              func() time.Time
	quota            quota
	slots            chan struct{}
	pageSize         int
	feedSilence      time.Duration
	startHeaderTimer func(time.Duration, func()) headerTimer
	newSilenceTimer  func(time.Duration) silenceTimer
}

func newForge(host contracts.ForgeHost, creds forge.Credentials, api endpoints, client *http.Client, now func() time.Time) *account {
	policed := *client
	policed.CheckRedirect = dropAuthorizationAcrossOrigins
	return &account{
		host:             host,
		creds:            creds,
		api:              api,
		client:           &policed,
		now:              now,
		slots:            make(chan struct{}, maxInFlight),
		pageSize:         listingPageSize,
		feedSilence:      feedHeartbeat * feedMissedBeats,
		startHeaderTimer: newHeaderTimer,
		newSilenceTimer:  newStdSilenceTimer,
	}
}

func (f *account) Manifest() contracts.Manifest {
	return manifest()
}

func (f *account) checkRepo(repo forge.RepoRef) error {
	if err := forge.RequireRepoHost(f.host, repo); err != nil {
		return err
	}
	if strings.Contains(repo.Namespace(), "/") {
		return fmt.Errorf("%s: namespace has more than one segment: %w", repo, forge.ErrInvalidRepoRef)
	}
	return nil
}

func (f *account) restURL(query url.Values, elements ...string) *url.URL {
	target := f.api.rest.JoinPath(elements...)
	target.RawQuery = query.Encode()
	return target
}

func (f *account) repoURL(repo forge.RepoRef, query url.Values, elements ...string) *url.URL {
	path := slices.Concat([]string{"repos", repo.Namespace(), repo.Name()}, elements)
	return f.restURL(query, path...)
}

var (
	_ forge.Forge                     = (*account)(nil)
	_ forge.ConditionalIssues         = (*account)(nil)
	_ forge.IssueWriter               = (*account)(nil)
	_ forge.RequiredChecksSource      = (*account)(nil)
	_ forge.Reviewer                  = (*account)(nil)
	_ forge.PullRequestLister         = (*account)(nil)
	_ forge.PullRequestReviewerLister = (*account)(nil)
	_ forge.PullRequestCommitLister   = (*account)(nil)
)
