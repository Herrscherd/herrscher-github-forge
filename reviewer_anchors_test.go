package github

import (
	"testing"

	"github.com/Herrscherd/herrscher-contracts/forgetest"
)

func TestReviewerAnchorsOnHeadAgainstFakeGitHub(t *testing.T) {
	fake := newFakeGitHub(t, pullPayload(testPullNumber, "open", "", "clean"))
	f := newFakeForge(t, fake)
	target := forgetest.ReviewTarget{Pull: mustPullRef(t, testRepo(t)), Path: "main.go", Line: 12}
	forgetest.CheckReviewerAnchorsOnHead(t, f, f, target)
}
