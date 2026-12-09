package github

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	issueOpenedBody = `{"action":"opened","repository":{"html_url":"https://github.com/acme/tools"},"issue":{"number":7,"title":"Fix","body":"Please look","html_url":"https://github.com/acme/tools/issues/7","state":"open","user":{"login":"alice","id":3,"type":"User"},"author_association":"MEMBER","updated_at":"2026-12-09T10:00:00Z","created_at":"2026-12-09T09:00:00Z"}}`
	commentBody     = `{"action":"created","repository":{"html_url":"https://github.com/acme/tools"},"comment":{"body":"@bot go","author_association":"OWNER","created_at":"2026-12-09T10:05:00Z"},"issue":{"number":7,"title":"Fix","body":"Issue text","html_url":"https://github.com/acme/tools/issues/7","state":"open","user":{"login":"alice","id":3,"type":"User"},"author_association":"MEMBER","updated_at":"2026-12-09T10:00:00Z","created_at":"2026-12-09T09:00:00Z"}}`
)

func TestIssueWebhookDeclarationIsComplete(t *testing.T) {
	webhook := issueWebhook()
	if err := webhook.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if webhook.Route != "/webhooks/github" || webhook.SignatureHeader != "X-Hub-Signature-256" || webhook.SignaturePrefix != "sha256=" {
		t.Fatalf("declaration = %+v, want the GitHub route and signature", webhook)
	}
	if webhook.EventHeader != "X-Github-Event" || webhook.DeliveryHeader != "X-Github-Delivery" {
		t.Fatalf("headers = %q %q, want the X-Github-* pair", webhook.EventHeader, webhook.DeliveryHeader)
	}
}

func TestDeclarationNamesTheIdentityKeyAndTheWebhook(t *testing.T) {
	declared := declaration()
	if declared.IdentityKey != "github.user" {
		t.Fatalf("IdentityKey = %q, want github.user", declared.IdentityKey)
	}
	if declared.Webhook == nil {
		t.Fatal("Webhook = nil, want the issue webhook")
	}
}

func TestOpenedIssueIsAnnouncedWithItsBodyAndUpdateTime(t *testing.T) {
	announced, ok, err := parseDelivery("issues", []byte(issueOpenedBody))
	if err != nil || !ok {
		t.Fatalf("parseDelivery = ok %v, err %v; want announced", ok, err)
	}
	if announced.Repo.String() != "github.com/acme/tools" || announced.Issue.Ref.Number() != 7 {
		t.Errorf("announced %s #%d, want acme/tools #7", announced.Repo, announced.Issue.Ref.Number())
	}
	if len(announced.Texts) != 1 || announced.Texts[0] != "Please look" {
		t.Errorf("Texts = %q, want the issue body", announced.Texts)
	}
	if !announced.Stamp.Equal(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("Stamp = %v, want the issue update time", announced.Stamp)
	}
}

func TestIssueActionsThatOpenAnIssueAreAnnounced(t *testing.T) {
	for _, action := range []string{"opened", "labeled", "edited", "reopened"} {
		body := replaceAction(issueOpenedBody, action)
		if _, ok, err := parseDelivery("issues", []byte(body)); err != nil || !ok {
			t.Errorf("action %q: ok %v, err %v; want announced", action, ok, err)
		}
	}
}

func TestIssueActionsThatDoNotOpenAnIssueAreIgnored(t *testing.T) {
	for _, action := range []string{"closed", "deleted", "assigned"} {
		body := replaceAction(issueOpenedBody, action)
		if _, ok, err := parseDelivery("issues", []byte(body)); err != nil || ok {
			t.Errorf("action %q: ok %v, err %v; want ignored without error", action, ok, err)
		}
	}
}

func TestClosedIssueIsIgnored(t *testing.T) {
	body := replaceState(issueOpenedBody, "closed")
	if _, ok, err := parseDelivery("issues", []byte(body)); err != nil || ok {
		t.Fatalf("closed issue: ok %v, err %v; want ignored", ok, err)
	}
}

func TestPullRequestDeliveryIsIgnored(t *testing.T) {
	body := replacePullRequest(issueOpenedBody)
	if _, ok, err := parseDelivery("issues", []byte(body)); err != nil || ok {
		t.Fatalf("pull request: ok %v, err %v; want ignored", ok, err)
	}
}

func TestCommentFromTrustedAssociationIsAnnouncedWithBothTexts(t *testing.T) {
	announced, ok, err := parseDelivery("issue_comment", []byte(commentBody))
	if err != nil || !ok {
		t.Fatalf("parseDelivery = ok %v, err %v; want announced", ok, err)
	}
	if len(announced.Texts) != 2 || announced.Texts[0] != "@bot go" || announced.Texts[1] != "Issue text" {
		t.Errorf("Texts = %q, want the comment then the issue body", announced.Texts)
	}
	if !announced.Stamp.Equal(time.Date(2026, 12, 9, 10, 5, 0, 0, time.UTC)) {
		t.Errorf("Stamp = %v, want the comment time", announced.Stamp)
	}
}

func TestCommentFromUntrustedAssociationIsIgnored(t *testing.T) {
	body := replaceCommentAssociation(commentBody, "NONE")
	if _, ok, err := parseDelivery("issue_comment", []byte(body)); err != nil || ok {
		t.Fatalf("untrusted comment: ok %v, err %v; want ignored", ok, err)
	}
}

func TestCommentActionOtherThanCreatedIsIgnored(t *testing.T) {
	body := replaceAction(commentBody, "edited")
	if _, ok, err := parseDelivery("issue_comment", []byte(body)); err != nil || ok {
		t.Fatalf("edited comment: ok %v, err %v; want ignored", ok, err)
	}
}

func TestUnknownEventIsIgnoredWithoutReadingItsBody(t *testing.T) {
	if _, ok, err := parseDelivery("push", []byte("not json")); err != nil || ok {
		t.Fatalf("unknown event: ok %v, err %v; want ignored without error", ok, err)
	}
}

func TestMalformedBodyOfAKnownEventIsAnError(t *testing.T) {
	if _, _, err := parseDelivery("issues", []byte("not json")); err == nil {
		t.Fatal("malformed body: err = nil, want a parse error")
	}
}

func TestDeliveryWithoutRepositoryIsAnError(t *testing.T) {
	body := replaceRepository(issueOpenedBody, "")
	if _, _, err := parseDelivery("issues", []byte(body)); !errors.Is(err, contracts.ErrInvalidRepoRef) {
		t.Fatalf("empty repository: err = %v, want ErrInvalidRepoRef", err)
	}
}

var actionField = regexp.MustCompile(`"action":"[a-z]+"`)

func replaceAction(body, action string) string {
	return actionField.ReplaceAllString(body, `"action":"`+action+`"`)
}

func replaceState(body, state string) string {
	return strings.Replace(body, `"state":"open"`, `"state":"`+state+`"`, 1)
}

func replacePullRequest(body string) string {
	return strings.Replace(body, `"state":"open"`, `"state":"open","pull_request":{"url":"x"}`, 1)
}

func replaceCommentAssociation(body, association string) string {
	return strings.Replace(body, `"author_association":"OWNER"`, `"author_association":"`+association+`"`, 1)
}

func replaceRepository(body, htmlURL string) string {
	return strings.Replace(body, `"html_url":"https://github.com/acme/tools"}`, `"html_url":"`+htmlURL+`"}`, 1)
}
