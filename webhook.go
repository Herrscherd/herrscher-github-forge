package github

import (
	"encoding/json"
	"fmt"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	webhookRoute           = "/webhooks/github"
	webhookSignatureHeader = "X-Hub-Signature-256"
	webhookSignaturePrefix = "sha256="
	webhookEventHeader     = "X-Github-Event"
	webhookDeliveryHeader  = "X-Github-Delivery"
	eventIssues            = "issues"
	eventIssueComment      = "issue_comment"
)

type announcement struct {
	opens   func(action string) bool
	texts   func(delivery) []string
	stamp   func(delivery) time.Time
	trusted func(delivery) bool
}

func issueWebhook() *contracts.IssueWebhook {
	return &contracts.IssueWebhook{
		Route:           webhookRoute,
		EventHeader:     webhookEventHeader,
		DeliveryHeader:  webhookDeliveryHeader,
		SignatureHeader: webhookSignatureHeader,
		SignaturePrefix: webhookSignaturePrefix,
		Parse:           parseDelivery,
	}
}

func parseDelivery(event string, body []byte) (contracts.IssueAnnouncement, bool, error) {
	kind, known := announcementOf(event)
	if !known {
		return contracts.IssueAnnouncement{}, false, nil
	}
	var received delivery
	if err := json.Unmarshal(body, &received); err != nil {
		return contracts.IssueAnnouncement{}, false, fmt.Errorf("issue delivery: %w", err)
	}
	if !kind.opens(received.Action) || received.Issue.State != issueStateOpen || received.Issue.isPullRequest() || !kind.trusted(received) {
		return contracts.IssueAnnouncement{}, false, nil
	}
	repo, err := contracts.ParseRepoRef(received.Repository.HTMLURL)
	if err != nil {
		return contracts.IssueAnnouncement{}, false, err
	}
	ref, err := contracts.NewIssueRef(repo, received.Issue.Number)
	if err != nil {
		return contracts.IssueAnnouncement{}, false, err
	}
	return contracts.IssueAnnouncement{
		Repo:  repo,
		Issue: received.issue(ref),
		Texts: kind.texts(received),
		Stamp: kind.stamp(received),
	}, true, nil
}

func announcementOf(event string) (announcement, bool) {
	switch event {
	case eventIssues:
		return issueAnnouncement(), true
	case eventIssueComment:
		return commentAnnouncement(), true
	}
	return announcement{}, false
}

func issueAnnouncement() announcement {
	return announcement{
		opens:   opensOnIssueAction,
		texts:   issueTexts,
		stamp:   func(received delivery) time.Time { return received.Issue.UpdatedAt },
		trusted: func(delivery) bool { return true },
	}
}

func commentAnnouncement() announcement {
	return announcement{
		opens: opensOnCommentAction,
		texts: commentTexts,
		stamp: func(received delivery) time.Time { return received.Comment.CreatedAt },
		trusted: func(received delivery) bool {
			return trustedAssociation(associationOf(received.Comment.AuthorAssociation))
		},
	}
}

func trustedAssociation(association contracts.AuthorAssociation) bool {
	return association == contracts.AssociationOwner ||
		association == contracts.AssociationMember ||
		association == contracts.AssociationCollaborator
}

func opensOnIssueAction(action string) bool {
	switch action {
	case "opened", "labeled", "edited", "reopened":
		return true
	}
	return false
}

func opensOnCommentAction(action string) bool {
	return action == "created"
}

func issueTexts(received delivery) []string {
	return []string{received.Issue.Body}
}

func commentTexts(received delivery) []string {
	return []string{received.Comment.Body, received.Issue.Body}
}

type delivery struct {
	Action     string      `json:"action"`
	Issue      wireIssue   `json:"issue"`
	Comment    wireComment `json:"comment"`
	Repository struct {
		HTMLURL string `json:"html_url"`
	} `json:"repository"`
}

type wireIssue struct {
	Number            int             `json:"number"`
	Title             string          `json:"title"`
	Body              string          `json:"body"`
	HTMLURL           string          `json:"html_url"`
	State             string          `json:"state"`
	User              actorWire       `json:"user"`
	AuthorAssociation string          `json:"author_association"`
	Labels            []wireLabel     `json:"labels"`
	PullRequest       json.RawMessage `json:"pull_request"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

type wireLabel struct {
	Name string `json:"name"`
}

type wireComment struct {
	Body              string    `json:"body"`
	AuthorAssociation string    `json:"author_association"`
	CreatedAt         time.Time `json:"created_at"`
}

func (i wireIssue) isPullRequest() bool {
	return len(i.PullRequest) > 0 && string(i.PullRequest) != "null"
}

func (d delivery) issue(ref contracts.IssueRef) contracts.Issue {
	labels := make([]string, 0, len(d.Issue.Labels))
	for _, label := range d.Issue.Labels {
		labels = append(labels, label.Name)
	}
	return contracts.Issue{
		Ref:       ref,
		Title:     d.Issue.Title,
		Body:      d.Issue.Body,
		URL:       d.Issue.HTMLURL,
		Author:    d.Issue.User.forgeActor(d.Issue.AuthorAssociation),
		Labels:    labels,
		CreatedAt: d.Issue.CreatedAt,
		UpdatedAt: d.Issue.UpdatedAt,
	}
}
