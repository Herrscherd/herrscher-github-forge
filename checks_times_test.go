package github

import (
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func TestChecksCarryTheStartAndTheCompletionOfACheckRun(t *testing.T) {
	fake := openFake(t)
	build := checkRunFixture(88, "build", "completed", "success")
	build["started_at"] = "2026-12-01T10:00:00Z"
	build["completed_at"] = "2026-12-01T10:01:02Z"
	deploy := checkRunFixture(89, "deploy", "queued", "")
	deploy["started_at"] = "2026-12-01T10:00:00Z"
	deploy["completed_at"] = nil
	fake.checkRuns = []map[string]any{build, deploy}
	fake.statuses = []map[string]any{statusFixture("ci/ok", "success")}
	f := newFakeForge(t, fake)
	page, err := f.Checks(t.Context(), testRepo(t), mustCommit(t), contracts.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("got %d checks, want 3", len(page.Items))
	}
	start := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	done, waiting, status := page.Items[0], page.Items[1], page.Items[2]
	if !done.StartedAt.Equal(start) || done.CompletedAt.Sub(start) != 62*time.Second {
		t.Errorf("completed run: StartedAt %v, CompletedAt %v; want %v and 62 s later", done.StartedAt, done.CompletedAt, start)
	}
	if got, known := done.Duration(); !known || got != 62*time.Second {
		t.Errorf("completed run Duration() = %v, %v; want 62s, true", got, known)
	}
	if !waiting.StartedAt.Equal(start) || !waiting.CompletedAt.IsZero() {
		t.Errorf("queued run: StartedAt %v, CompletedAt %v; want %v and unknown", waiting.StartedAt, waiting.CompletedAt, start)
	}
	if _, known := waiting.Duration(); known {
		t.Error("queued run reports a known duration")
	}
	if !status.StartedAt.IsZero() || !status.CompletedAt.IsZero() {
		t.Errorf("commit status: StartedAt %v, CompletedAt %v; want both unknown", status.StartedAt, status.CompletedAt)
	}
}
