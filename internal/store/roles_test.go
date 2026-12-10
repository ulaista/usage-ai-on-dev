package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ulaista/usage-ai-on-dev/internal/domain"
)

func intp(n int) *int { return &n }

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), ".project-brain", "brain.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestRoleRunSelfReportMergesWithHookRecord(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	start := time.Now().UTC().Add(-time.Minute)
	// The role reports itself over MCP near the end of its run...
	self, err := st.RecordRoleRun(ctx, domain.RoleRun{Role: "code-reviewer", Client: "claude-code", Source: "mcp", Findings: intp(3), CreatedAt: start.Add(50 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	// ...then the SubagentStop hook records the same run with usage.
	hook, err := st.RecordRoleRun(ctx, domain.RoleRun{Role: "code-reviewer", Client: "claude-code", Source: "hook", AgentID: "a1", DurationMS: 60000, OutputTokens: 900, CostUSD: 0.12, StartedAt: start, CreatedAt: start.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if hook.ID != self.ID {
		t.Fatalf("hook record did not merge: %s vs %s", hook.ID, self.ID)
	}
	if hook.Findings == nil || *hook.Findings != 3 || hook.OutputTokens != 900 || hook.AgentID != "a1" || hook.Source != "mcp+hook" {
		t.Fatalf("merged = %+v", hook)
	}
	runs, _ := st.ListRoleRuns(ctx, "", 0)
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
}

func TestRoleVerdictAndSummary(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	r1, _ := st.RecordRoleRun(ctx, domain.RoleRun{Role: "code-reviewer", Client: "claude-code", AgentID: "a1", DurationMS: 40000, InputTokens: 1000, OutputTokens: 1000, CostUSD: 0.20, Findings: intp(4)})
	_, _ = st.RecordRoleRun(ctx, domain.RoleRun{Role: "code-reviewer", Client: "codex", DurationMS: 20000, CostUSD: 0.10, Findings: intp(0)})
	_, _ = st.RecordRoleRun(ctx, domain.RoleRun{Role: "planner", Client: "claude-code", DurationMS: 30000})

	if _, err := st.RecordRoleVerdict(ctx, RoleVerdict{AgentID: "a1", Accepted: intp(3), Fixed: intp(3), Refused: intp(1)}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetRoleRun(ctx, r1.ID)
	if *got.Accepted != 3 || *got.Refused != 1 || *got.Findings != 4 {
		t.Fatalf("verdict not stored: %+v", got)
	}
	if _, err := st.RecordRoleVerdict(ctx, RoleVerdict{RunID: "RUN-missing", Accepted: intp(1)}); err != ErrRoleRunNotFound {
		t.Fatalf("err = %v", err)
	}

	stats, err := st.RoleSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 3 || stats[0].Role != "code-reviewer" || stats[2].Role != "*" {
		t.Fatalf("stats order = %+v", stats)
	}
	cr := stats[0]
	if cr.Runs != 2 || cr.Findings != 4 || cr.Accepted != 3 || cr.JudgedFindings != 4 || cr.AcceptanceRate != 0.75 || cr.AvgDurationMS != 30000 || cr.CostedRuns != 2 {
		t.Fatalf("code-reviewer stats = %+v", cr)
	}
	if cr.Clients["claude-code"] != 1 || cr.Clients["codex"] != 1 {
		t.Fatalf("clients = %v", cr.Clients)
	}
	if stats[2].Runs != 3 {
		t.Fatalf("total = %+v", stats[2])
	}
}

// A role's own refused=0 (old PB-REPORT lines, or a self-report) is not a
// verdict: the run still waits for the orchestrator and does not count in the
// accept rate.
func TestRoleSelfReportIsNotAVerdict(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	run, err := st.RecordRoleRun(ctx, domain.RoleRun{Role: "code-reviewer", Client: "claude-code", AgentID: "a1", Findings: intp(3), Accepted: intp(0), Refused: intp(0)})
	if err != nil {
		t.Fatal(err)
	}
	if run.Accepted != nil || run.Refused != nil || !run.VerdictAt.IsZero() {
		t.Fatalf("self-report kept a verdict: %+v", run)
	}
	if stats := SummarizeRoleRuns([]domain.RoleRun{run}); stats[0].RunsWithVerdict != 0 || stats[0].JudgedFindings != 0 {
		t.Fatalf("stats = %+v", stats[0])
	}
	judged, err := st.RecordRoleVerdict(ctx, RoleVerdict{Role: "code-reviewer", Accepted: intp(2), Refused: intp(1)})
	if err != nil {
		t.Fatal(err)
	}
	if judged.ID != run.ID || judged.VerdictAt.IsZero() || *judged.Accepted != 2 {
		t.Fatalf("verdict went to %+v", judged)
	}
	if _, err := st.RecordRoleVerdict(ctx, RoleVerdict{Role: "code-reviewer", Accepted: intp(1)}); err != ErrRoleRunNotFound {
		t.Fatalf("second verdict by role: err = %v, want not found", err)
	}
	if _, err := st.RecordRoleVerdict(ctx, RoleVerdict{RunID: run.ID, Accepted: intp(-1)}); err == nil {
		t.Fatal("negative verdict accepted")
	}
}

// Two overlapping runs of one role: the hook must not take the other run's
// self-report. The PB session id tells them apart; without it nothing merges.
func TestHookDoesNotMergeWithAParallelRun(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	start := time.Now().UTC().Add(-time.Minute)
	a, _ := st.RecordRoleRun(ctx, domain.RoleRun{Role: "test-debugger", Client: "claude-code", SessionID: "pb-a", Summary: "A", CreatedAt: start.Add(40 * time.Second)})
	b, _ := st.RecordRoleRun(ctx, domain.RoleRun{Role: "test-debugger", Client: "claude-code", SessionID: "pb-b", Summary: "B", CreatedAt: start.Add(50 * time.Second)})

	hookA, err := st.RecordRoleRun(ctx, domain.RoleRun{Role: "test-debugger", Client: "claude-code", Source: "hook", AgentID: "agent-a", SessionID: "pb-a", StartedAt: start, CreatedAt: start.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if hookA.ID != a.ID || hookA.Summary != "A" {
		t.Fatalf("hook A merged into %s (%q), want %s", hookA.ID, hookA.Summary, a.ID)
	}
	// No session id: run B's self-report is the only candidate left, but a
	// second hook without a session id over two candidates must not guess.
	_, _ = st.RecordRoleRun(ctx, domain.RoleRun{Role: "test-debugger", Client: "claude-code", Summary: "C", CreatedAt: start.Add(55 * time.Second)})
	hookX, err := st.RecordRoleRun(ctx, domain.RoleRun{Role: "test-debugger", Client: "claude-code", Source: "hook", AgentID: "agent-x", StartedAt: start, CreatedAt: start.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if hookX.ID == b.ID || hookX.Summary != "" {
		t.Fatalf("ambiguous hook merged into %+v", hookX)
	}
}

func TestRoleRunUpdateOfUnknownAgentFails(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	if _, err := st.RecordRoleRun(ctx, domain.RoleRun{AgentID: "nope", Fixed: intp(1)}); err != ErrRoleRunNotFound {
		t.Fatalf("err = %v, want ErrRoleRunNotFound", err)
	}
	if runs, _ := st.ListRoleRuns(ctx, "", 0); len(runs) != 0 {
		t.Fatalf("created %d runs without a role", len(runs))
	}
}

// Stored times have a fixed width, so runs within one second sort correctly.
func TestRoleRunsSortWithinOneSecond(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	_, _ = st.RecordRoleRun(ctx, domain.RoleRun{Role: "planner", Summary: "first", CreatedAt: base})
	_, _ = st.RecordRoleRun(ctx, domain.RoleRun{Role: "planner", Summary: "second", CreatedAt: base.Add(500 * time.Millisecond)})
	runs, _ := st.ListRoleRuns(ctx, "planner", 0)
	if len(runs) != 2 || runs[0].Summary != "second" {
		t.Fatalf("order = %q, %q", runs[0].Summary, runs[1].Summary)
	}
}
