package github

import (
	"errors"
	"testing"

	"github.com/Herrscherd/herrscher-contracts/forge"
)

func TestPageLimitRange(t *testing.T) {
	tests := []struct {
		limit   int
		want    int
		wantErr bool
	}{
		{limit: 0, want: defaultPageSize},
		{limit: 1, want: 1},
		{limit: forge.MaxPageLimit, want: forge.MaxPageLimit},
		{limit: forge.MaxPageLimit + 1, wantErr: true},
		{limit: -1, wantErr: true},
	}
	for _, test := range tests {
		got, err := pageLimit(forge.PageRequest{Limit: test.limit})
		if test.wantErr {
			if !errors.Is(err, forge.ErrInvalidPageLimit) {
				t.Errorf("limit %d: err = %v, want ErrInvalidPageLimit", test.limit, err)
			}
			continue
		}
		if err != nil || got != test.want {
			t.Errorf("limit %d = %d, %v; want %d", test.limit, got, err, test.want)
		}
	}
}

func TestCursorVariable(t *testing.T) {
	if cursorVariable("") != nil {
		t.Error("empty cursor should be sent as null")
	}
	if cursorVariable("abc") != "abc" {
		t.Error("cursor value not passed through")
	}
}

func TestNextPageCursorRejectsMalformedTarget(t *testing.T) {
	if _, err := nextPageCursor(`<http://[::1>; rel="next"`); !errors.Is(err, errUnexpectedValue) {
		t.Fatalf("err = %v, want errUnexpectedValue", err)
	}
}

func TestNextPageCursorRefusesNextPageThatIsNotANumber(t *testing.T) {
	links := []string{
		`<https://api.github.com/x?page=abc>; rel="next"`,
		`<https://api.github.com/x?page=0>; rel="next"`,
		`<https://api.github.com/x?page=-1>; rel="next"`,
		`<https://api.github.com/x>; rel="next"`,
	}
	for _, link := range links {
		if _, err := nextPageCursor(link); !errors.Is(err, errUnexpectedValue) {
			t.Errorf("link %q: err = %v, want errUnexpectedValue", link, err)
		}
	}
}

func TestAssociationOf(t *testing.T) {
	tests := map[string]forge.AuthorAssociation{
		"":                       forge.AssociationNone,
		"NONE":                   forge.AssociationNone,
		"OWNER":                  forge.AssociationOwner,
		"MEMBER":                 forge.AssociationMember,
		"COLLABORATOR":           forge.AssociationCollaborator,
		"CONTRIBUTOR":            forge.AssociationContributor,
		"FIRST_TIMER":            forge.AssociationFirstTimer,
		"FIRST_TIME_CONTRIBUTOR": forge.AssociationFirstTimer,
		"MANNEQUIN":              forge.AssociationOther,
	}
	for text, want := range tests {
		if got := associationOf(text); got != want {
			t.Errorf("associationOf(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestActorBotFlagFromType(t *testing.T) {
	if !(actorWire{Login: "dependabot", Type: botType}).forgeActor("").Bot {
		t.Error("a Bot account is not flagged as a bot")
	}
	if (actorWire{Login: "octocat", Type: "User"}).forgeActor("").Bot {
		t.Error("a User account is flagged as a bot")
	}
}
