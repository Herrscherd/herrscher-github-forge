package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Herrscherd/herrscher-contracts/forge"
)

const (
	requiredStatusChecksRule  = "required_status_checks"
	branchNotProtectedMessage = "Branch not protected"
	anyAppID                  = -1
)

type ruleWire struct {
	Type       string         `json:"type"`
	Parameters ruleParamsWire `json:"parameters"`
}

type ruleParamsWire struct {
	RequiredStatusChecks []ruleCheckWire `json:"required_status_checks"`
}

type ruleCheckWire struct {
	Context       string `json:"context"`
	IntegrationID int64  `json:"integration_id"`
}

type protectionWire struct {
	Contexts []string              `json:"contexts"`
	Checks   []protectionCheckWire `json:"checks"`
}

type protectionCheckWire struct {
	Context string `json:"context"`
	AppID   int64  `json:"app_id"`
}

type branchProtectionWire struct {
	Protected bool `json:"protected"`
}

type protectionAnswer struct {
	Message string `json:"message"`
}

type requirementKey struct {
	name  string
	appID int64
}

func (f *githubForge) RequiredChecks(ctx context.Context, repo forge.RepoRef, branch forge.BranchName) ([]forge.RequiredCheck, error) {
	if err := f.checkRepo(repo); err != nil {
		return nil, err
	}
	if branch.IsZero() {
		return nil, errMissingBranch
	}
	fromRules, _, err := readListing(ctx, f, f.rulesListing(repo, branch), ruleRequirements)
	if err != nil {
		return nil, unknownRequirements(branch, err)
	}
	fromProtection, err := f.protectionRequirements(ctx, repo, branch)
	if err != nil {
		return nil, unknownRequirements(branch, err)
	}
	return mergeRequirements(fromRules, fromProtection), nil
}

func (f *githubForge) rulesListing(repo forge.RepoRef, branch forge.BranchName) func(int) *url.URL {
	return func(number int) *url.URL {
		return f.pagedRepoURL(repo, url.Values{}, number, branchElements(branch, "rules", "branches")...)
	}
}

func (f *githubForge) protectionRequirements(ctx context.Context, repo forge.RepoRef, branch forge.BranchName) ([]forge.RequiredCheck, error) {
	spec := request{method: http.MethodGet, target: f.repoURL(repo, nil, protectionElements(branch)...)}
	var wire protectionWire
	check := func(resp *http.Response) error {
		return f.protectionStatus(ctx, resp)
	}
	err := f.exchangeChecked(ctx, spec, check, func(_ forge.Token, resp *http.Response) error {
		return decodeJSON(resp.Body, &wire)
	})
	if errors.Is(err, errBranchNotProtected) {
		return nil, nil
	}
	if errors.Is(err, forge.ErrNotFound) {
		return f.unprotectedRequirements(ctx, repo, branch)
	}
	if err != nil {
		return nil, err
	}
	return requirementsOfProtection(wire)
}

func (f *githubForge) protectionStatus(ctx context.Context, resp *http.Response) error {
	if resp.StatusCode != http.StatusNotFound {
		return f.statusError(ctx, resp, nil)
	}
	err := f.statusError(ctx, resp, nil)
	if notProtectedAnswer(resp.Body) {
		return fmt.Errorf("%w: %w", err, errBranchNotProtected)
	}
	return err
}

func notProtectedAnswer(body io.Reader) bool {
	var answer protectionAnswer
	return decodeJSON(body, &answer) == nil && answer.Message == branchNotProtectedMessage
}

func (f *githubForge) unprotectedRequirements(ctx context.Context, repo forge.RepoRef, branch forge.BranchName) ([]forge.RequiredCheck, error) {
	var wire branchProtectionWire
	if err := f.getJSON(ctx, f.repoURL(repo, nil, branchElements(branch, "branches")...), &wire); err != nil {
		return nil, err
	}
	if !wire.Protected {
		return nil, nil
	}
	return nil, fmt.Errorf("%w: %w", forge.ErrNotFound, errProtectionUnread)
}

func branchElements(branch forge.BranchName, prefix ...string) []string {
	return append(prefix, strings.Split(branch.String(), "/")...)
}

func protectionElements(branch forge.BranchName) []string {
	elements := branchElements(branch, "branches")
	return append(elements, "protection", "required_status_checks")
}

func ruleRequirements(body io.Reader) ([]forge.RequiredCheck, error) {
	var rules []ruleWire
	if err := decodeJSON(body, &rules); err != nil {
		return nil, err
	}
	var required []forge.RequiredCheck
	for _, rule := range rules {
		if rule.Type != requiredStatusChecksRule {
			continue
		}
		for _, check := range rule.Parameters.RequiredStatusChecks {
			requirement, err := forge.NewRequiredCheck(check.Context, appIDOf(check.IntegrationID))
			if err != nil {
				return nil, err
			}
			required = append(required, requirement)
		}
	}
	return required, nil
}

func requirementsOfProtection(wire protectionWire) ([]forge.RequiredCheck, error) {
	entries := make([]protectionCheckWire, 0, len(wire.Contexts)+len(wire.Checks))
	for _, name := range wire.Contexts {
		entries = append(entries, protectionCheckWire{Context: name})
	}
	entries = append(entries, wire.Checks...)
	required := make([]forge.RequiredCheck, 0, len(entries))
	for _, entry := range entries {
		requirement, err := forge.NewRequiredCheck(entry.Context, appIDOf(entry.AppID))
		if err != nil {
			return nil, err
		}
		required = append(required, requirement)
	}
	return required, nil
}

func appIDOf(wire int64) int64 {
	if wire == anyAppID {
		return 0
	}
	return wire
}

func mergeRequirements(groups ...[]forge.RequiredCheck) []forge.RequiredCheck {
	seen := make(map[requirementKey]bool)
	var merged []forge.RequiredCheck
	for _, group := range groups {
		for _, requirement := range group {
			key := requirementKey{name: requirement.Name(), appID: requirement.AppID()}
			if !seen[key] {
				seen[key] = true
				merged = append(merged, requirement)
			}
		}
	}
	return merged
}

func unknownRequirements(branch forge.BranchName, cause error) error {
	return fmt.Errorf("required checks of branch %s: %w: %w", branch, forge.ErrRequiredChecksUnknown, cause)
}
