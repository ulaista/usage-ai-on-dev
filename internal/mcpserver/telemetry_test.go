package mcpserver

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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

func TestDeveloperFlowIsCompactByDefault(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default(t.TempDir())
	cfg.SemanticProvider = ""
	svc, err := core.Open(ctx, cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := New(svc).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	compact, isErr := callText(t, s, "brain_developer_flow", map[string]any{"session_id": "s1", "task": "fix typo in the footer text"})
	if isErr {
		t.Fatalf("compact flow failed: %s", compact)
	}
	if !strings.Contains(compact, `"tier": "S"`) || strings.Contains(compact, `"mechanical_steps"`) {
		t.Fatalf("compact answer:\n%s", compact)
	}
	full, isErr := callText(t, s, "brain_developer_flow", map[string]any{"session_id": "s1", "task": "fix typo in the footer text", "detail": "full"})
	if isErr || !strings.Contains(full, `"mechanical_steps"`) || len(full) <= len(compact) {
		t.Fatalf("full answer (%d vs %d bytes, err=%v)", len(full), len(compact), isErr)
	}
	if msg, isErr := callText(t, s, "brain_developer_flow", map[string]any{"session_id": "s1", "task": "x", "detail": "everything"}); !isErr {
		t.Fatalf("bad detail accepted: %s", msg)
	}
}
