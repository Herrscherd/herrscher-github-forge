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

type githubForge struct {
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

func newForge(host contracts.ForgeHost, creds forge.Credentials, api endpoints, client *http.Client, now func() time.Time) *githubForge {
	policed := *client
	policed.CheckRedirect = dropAuthorizationAcrossOrigins
	return &githubForge{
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

func (f *githubForge) Manifest() contracts.Manifest {
	return manifest()
}

func (f *githubForge) checkRepo(repo forge.RepoRef) error {
	if err := forge.RequireRepoHost(f.host, repo); err != nil {
		return err
	}
	if strings.Contains(repo.Namespace(), "/") {
		return fmt.Errorf("%s: namespace has more than one segment: %w", repo, forge.ErrInvalidRepoRef)
	}
	return nil
}

func (f *githubForge) restURL(query url.Values, elements ...string) *url.URL {
	target := f.api.rest.JoinPath(elements...)
	target.RawQuery = query.Encode()
	return target
}

func (f *githubForge) repoURL(repo forge.RepoRef, query url.Values, elements ...string) *url.URL {
	path := slices.Concat([]string{"repos", repo.Namespace(), repo.Name()}, elements)
	return f.restURL(query, path...)
}

var (
	_ forge.Forge                     = (*githubForge)(nil)
	_ forge.ConditionalIssues         = (*githubForge)(nil)
	_ forge.IssueWriter               = (*githubForge)(nil)
	_ forge.RequiredChecksSource      = (*githubForge)(nil)
	_ forge.Reviewer                  = (*githubForge)(nil)
	_ forge.PullRequestLister         = (*githubForge)(nil)
	_ forge.PullRequestReviewerLister = (*githubForge)(nil)
	_ forge.PullRequestCommitLister   = (*githubForge)(nil)
)
