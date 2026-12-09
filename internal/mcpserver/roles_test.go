package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ulaista/usage-ai-on-dev/internal/config"
	"github.com/ulaista/usage-ai-on-dev/internal/core"
	"github.com/ulaista/usage-ai-on-dev/internal/roles"
)

func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	server := NewDeveloper(&core.Service{Config: config.Default(t.TempDir())})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func callText(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

// Every Project Brain tool a role names must be served by the MCP server.
func TestRoleBrainToolsAreRegistered(t *testing.T) {
	s := connect(t)
	res, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	served := map[string]bool{}
	for _, tool := range res.Tools {
		served[tool.Name] = true
	}
	for name := range roles.KnownBrainTools {
		if !served[name] {
			t.Errorf("roles.KnownBrainTools lists %s, but the MCP server does not serve it", name)
		}
	}
}

func TestBrainRolesListAndRole(t *testing.T) {
	s := connect(t)
	out, isErr := callText(t, s, "brain_roles_list", map[string]any{})
	if isErr {
		t.Fatal(out)
	}
	var list struct {
		Roles []struct {
			Name string     `json:"name"`
			Tier roles.Tier `json:"tier"`
		} `json:"roles"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Roles) != 5 {
		t.Fatalf("got %d roles: %s", len(list.Roles), out)
	}

	out, isErr = callText(t, s, "brain_role", map[string]any{"name": "code-reviewer", "target": "codex"})
	if isErr {
		t.Fatal(out)
	}
	var one struct {
		Role     roles.Role `json:"role"`
		Rendered string     `json:"rendered"`
	}
	if err := json.Unmarshal([]byte(out), &one); err != nil {
		t.Fatal(err)
	}
	if one.Role.Tier != roles.TierStrong || !strings.Contains(one.Role.Instructions, "строгий ревьюер") || !strings.Contains(one.Rendered, "model_reasoning_effort = \"high\"") {
		t.Fatalf("unexpected brain_role output: %s", out)
	}

	out, isErr = callText(t, s, "brain_role", map[string]any{"name": "nope"})
	if !isErr || !strings.Contains(out, "planner") {
		t.Fatalf("unknown role must be an error listing known roles, got %v %s", isErr, out)
	}
}
