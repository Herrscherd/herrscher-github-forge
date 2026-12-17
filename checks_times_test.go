package github

import (
	"strings"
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

func TestCheckRunTimesAreReadTolerantly(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(62 * time.Second)
	tests := []struct {
		name       string
		timestamps string
		wantStart  time.Time
		wantEnd    time.Time
	}{
		{name: "absent"},
		{name: "null", timestamps: `"started_at": null, "completed_at": null`},
		{name: "empty string", timestamps: `"started_at": "", "completed_at": ""`},
		{name: "unparsable text", timestamps: `"started_at": "hier", "completed_at": "2026-13-45T99:00:00Z"`},
		{name: "not a string", timestamps: `"started_at": 1785000000, "completed_at": {}`},
		{
			name:       "RFC 3339 offset",
			timestamps: `"started_at": "2026-12-01T12:00:00+02:00", "completed_at": "2026-12-01T12:01:02+02:00"`,
			wantStart:  start,
			wantEnd:    end,
		},
		{
			name:       "RFC 3339 fraction",
			timestamps: `"started_at": "2026-12-01T10:00:00.250Z", "completed_at": "2026-12-01T10:01:02.750Z"`,
			wantStart:  start.Add(250 * time.Millisecond),
			wantEnd:    end.Add(750 * time.Millisecond),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checks, err := checkRunChecks(testRepo(t), mustCommit(t))(strings.NewReader(checkRunsJSON(tc.timestamps)))
			if err != nil {
				t.Fatalf("reading the check runs failed: %v", err)
			}
			if len(checks) != 1 {
				t.Fatalf("got %d checks, want 1", len(checks))
			}
			if got := checks[0]; !got.StartedAt.Equal(tc.wantStart) || !got.CompletedAt.Equal(tc.wantEnd) {
				t.Errorf("StartedAt %v, CompletedAt %v; want %v and %v", got.StartedAt, got.CompletedAt, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func checkRunsJSON(timestamps string) string {
	fields := `"id": 88, "name": "build", "status": "completed", "conclusion": "success"`
	if timestamps != "" {
		fields += ", " + timestamps
	}
	return `{"check_runs": [{` + fields + `}]}`
}
