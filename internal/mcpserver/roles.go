package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ulaista/usage-ai-on-dev/internal/agentsync"
	"github.com/ulaista/usage-ai-on-dev/internal/roles"
)

// roleSummary is one entry of brain_roles_list.
type roleSummary struct {
	Name         string             `json:"name"`
	Description  string             `json:"description"`
	Tier         roles.Tier         `json:"tier"`
	Capabilities []roles.Capability `json:"capabilities"`
	BrainTools   []string           `json:"brain_tools"`
}

// addRoleTools registers brain_roles_list and brain_role, which serve the
// developer-agent roles to any MCP client (Claude, Codex, Kimi, ...). Roles
// are read on every call, so a $BRAIN_ROLES_DIR edit is visible at once.
func addRoleTools(server *mcp.Server) {
	type emptyArgs struct{}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "brain_roles_list",
		Description: "List the developer-agent roles (planner, designer, test-debugger, code-reviewer, deployer, ...) with when to use each, model tier (strong/medium/fast) and capabilities. Project Brain is the single source of these roles for every AI.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyArgs) (*mcp.CallToolResult, any, error) {
		list, err := roles.FromEnv()
		if err != nil {
			return nil, nil, err
		}
		out := make([]roleSummary, 0, len(list))
		for _, r := range list {
			out = append(out, roleSummary{Name: r.Name, Description: r.Description, Tier: r.Tier, Capabilities: r.Capabilities, BrainTools: r.BrainTools})
		}
		return text(map[string]any{"roles": out})
	})

	type roleArgs struct {
		Name   string `json:"name" jsonschema:"role name from brain_roles_list"`
		Target string `json:"target,omitempty" jsonschema:"optional AI to render the role for: claude or codex"`
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "brain_role",
		Description: "Return one developer-agent role: when to use it, model tier, capabilities, Project Brain tools and the full instructions to give a sub-agent. With target=claude|codex also returns the role rendered in that AI's native agent format.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args roleArgs) (*mcp.CallToolResult, any, error) {
		if args.Name == "" {
			return nil, nil, fmt.Errorf("name is required")
		}
		list, err := roles.FromEnv()
		if err != nil {
			return nil, nil, err
		}
		r, err := roles.Find(list, args.Name)
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{"role": r}
		if args.Target != "" {
			rendered, err := agentsync.RenderRole(args.Target, r)
			if err != nil {
				return nil, nil, err
			}
			out["target"] = args.Target
			out["rendered"] = rendered
		}
		return text(out)
	})
}
