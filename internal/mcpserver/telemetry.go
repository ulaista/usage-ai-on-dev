package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ulaista/usage-ai-on-dev/internal/core"
	"github.com/ulaista/usage-ai-on-dev/internal/domain"
	"github.com/ulaista/usage-ai-on-dev/internal/roletelemetry"
	"github.com/ulaista/usage-ai-on-dev/internal/store"
)

type roleReportArgs struct {
	Role         string  `json:"role,omitempty" jsonschema:"role name (planner, code-reviewer, ...); required for a new run"`
	Client       string  `json:"client,omitempty" jsonschema:"AI client running the role: claude-code, codex, kimi, ..."`
	RunID        string  `json:"run_id,omitempty" jsonschema:"run id returned by an earlier call: updates that run"`
	AgentID      string  `json:"agent_id,omitempty" jsonschema:"the client's own agent id, if known: updates the run recorded for it"`
	SessionID    string  `json:"session_id,omitempty" jsonschema:"PB session_id of the task"`
	Model        string  `json:"model,omitempty"`
	Task         string  `json:"task,omitempty" jsonschema:"short task description"`
	DurationMS   int64   `json:"duration_ms,omitempty"`
	InputTokens  int64   `json:"input_tokens,omitempty"`
	OutputTokens int64   `json:"output_tokens,omitempty"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
	Findings     *int    `json:"findings,omitempty" jsonschema:"findings/issues the role reported"`
	Accepted     *int    `json:"accepted,omitempty" jsonschema:"orchestrator only, with run_id or agent_id: findings it accepted"`
	Fixed        *int    `json:"fixed,omitempty" jsonschema:"findings that were fixed"`
	Refused      *int    `json:"refused,omitempty" jsonschema:"orchestrator only, with run_id or agent_id: findings it rejected"`
	Outcome      string  `json:"outcome,omitempty" jsonschema:"done, blocked or error"`
	Summary      string  `json:"summary,omitempty" jsonschema:"one-line result"`
}

// RecordRoleReport stores a role run reported over MCP. With run_id or
// agent_id it updates that run (an orchestrator's verdict, or the role's own
// report merging with the hook record); otherwise it starts a new run.
func RecordRoleReport(ctx context.Context, svc *core.Service, args roleReportArgs) (domain.RoleRun, error) {
	update := args.RunID != "" || args.AgentID != ""
	if !update && strings.TrimSpace(args.Role) == "" {
		return domain.RoleRun{}, fmt.Errorf("role is required (or run_id/agent_id to update a run)")
	}
	if args.Outcome != "" && args.Outcome != "done" && args.Outcome != "blocked" && args.Outcome != "error" {
		return domain.RoleRun{}, fmt.Errorf("outcome must be done, blocked or error")
	}
	for name, n := range map[string]*int{"findings": args.Findings, "accepted": args.Accepted, "fixed": args.Fixed, "refused": args.Refused} {
		if n != nil && *n < 0 {
			return domain.RoleRun{}, fmt.Errorf("%s must not be negative", name)
		}
	}
	if args.DurationMS < 0 || args.InputTokens < 0 || args.OutputTokens < 0 || args.CostUSD < 0 {
		return domain.RoleRun{}, fmt.Errorf("duration, tokens and cost must not be negative")
	}
	if update && (args.Accepted != nil || args.Refused != nil) {
		// The orchestrator's verdict on a recorded run.
		run, err := svc.Store.RecordRoleVerdict(ctx, store.RoleVerdict{RunID: args.RunID, AgentID: args.AgentID, Accepted: args.Accepted, Fixed: args.Fixed, Refused: args.Refused, Findings: args.Findings})
		if err != nil {
			return domain.RoleRun{}, fmt.Errorf("verdict for %s: %w", firstNonEmpty(args.RunID, args.AgentID), err)
		}
		return run, nil
	}
	client := args.Client
	if client == "" && !update {
		client = "mcp"
	}
	run := domain.RoleRun{
		ID: args.RunID, Role: args.Role, Client: client, Project: svc.Config.Root, SessionID: args.SessionID,
		AgentID: args.AgentID, Model: args.Model, Source: "mcp", Task: args.Task, DurationMS: args.DurationMS,
		InputTokens: args.InputTokens, OutputTokens: args.OutputTokens, CostUSD: args.CostUSD,
		Findings: args.Findings, Accepted: args.Accepted, Fixed: args.Fixed, Refused: args.Refused,
		Outcome: args.Outcome, Summary: args.Summary, CreatedAt: time.Now().UTC(),
	}
	if run.CostUSD == 0 && run.Model != "" {
		if cost, ok := roletelemetry.Cost(run.Model, roletelemetry.Usage{Input: run.InputTokens, Output: run.OutputTokens}); ok {
			run.CostUSD = cost
		}
	}
	saved, err := svc.Store.RecordRoleRun(ctx, run)
	if err != nil && update {
		return saved, fmt.Errorf("run %s: %w", firstNonEmpty(args.RunID, args.AgentID), err)
	}
	return saved, err
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func addTelemetryTools(server *mcp.Server, svc *core.Service) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "brain_role_report",
		Description: "Record one developer-agent role run (planner, code-reviewer, ...) for telemetry. A role calls it once at the end with role, client, session_id, findings, fixed and outcome; " +
			"the orchestrator calls it again with run_id (or agent_id) and accepted/fixed/refused after acting on the findings (its verdict; a role's own accepted/refused are ignored). Returns the run with its run_id.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args roleReportArgs) (*mcp.CallToolResult, any, error) {
		run, err := RecordRoleReport(ctx, svc, args)
		if err != nil {
			return nil, nil, err
		}
		return text(run)
	})
}

// roleTelemetry is the brain_telemetry answer with roles=true.
func roleTelemetry(ctx context.Context, svc *core.Service) (map[string]any, error) {
	stats, err := svc.Store.RoleSummary(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"project": svc.Config.Root, "roles": stats, "report": roletelemetry.RenderReport(svc.Config.Root, stats)}, nil
}
