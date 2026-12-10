package mcpserver

import (
	"context"
	"errors"
	"testing"

	"github.com/ulaista/usage-ai-on-dev/internal/config"
	"github.com/ulaista/usage-ai-on-dev/internal/core"
	"github.com/ulaista/usage-ai-on-dev/internal/store"
)

func intp(n int) *int { return &n }

func TestRoleReportSelfReportThenVerdict(t *testing.T) {
	ctx := context.Background()
	svc, err := core.Open(ctx, config.Default(t.TempDir()), false)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	// A role's own accepted/refused are dropped; outcome defaults to done.
	run, err := RecordRoleReport(ctx, svc, roleReportArgs{Role: "code-reviewer", Client: "codex", Findings: intp(4), Refused: intp(0)})
	if err != nil {
		t.Fatal(err)
	}
	if run.Refused != nil || run.Outcome != "done" || !run.VerdictAt.IsZero() {
		t.Fatalf("self-report = %+v", run)
	}
	// The orchestrator's verdict by run_id.
	judged, err := RecordRoleReport(ctx, svc, roleReportArgs{RunID: run.ID, Accepted: intp(3), Refused: intp(1), Fixed: intp(3)})
	if err != nil {
		t.Fatal(err)
	}
	if judged.ID != run.ID || *judged.Accepted != 3 || judged.VerdictAt.IsZero() {
		t.Fatalf("verdict = %+v", judged)
	}
	// A verdict for an agent with no recorded run fails instead of creating
	// a run without a role.
	if _, err := RecordRoleReport(ctx, svc, roleReportArgs{AgentID: "missing", Accepted: intp(1)}); !errors.Is(err, store.ErrRoleRunNotFound) {
		t.Fatalf("unknown agent: err = %v", err)
	}
	if _, err := RecordRoleReport(ctx, svc, roleReportArgs{AgentID: "missing", Fixed: intp(1)}); !errors.Is(err, store.ErrRoleRunNotFound) {
		t.Fatalf("unknown agent update: err = %v", err)
	}
	if _, err := RecordRoleReport(ctx, svc, roleReportArgs{Role: "planner", Findings: intp(-2)}); err == nil {
		t.Fatal("negative findings accepted")
	}
	runs, _ := svc.Store.ListRoleRuns(ctx, "", 0)
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
}
