package developerflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ulaista/usage-ai-on-dev/internal/config"
	"github.com/ulaista/usage-ai-on-dev/internal/core"
	"github.com/ulaista/usage-ai-on-dev/internal/router"
)

func TestSummaryIsCompactAndKeepsTheDecision(t *testing.T) {
	root := existingProject(t)
	cfg := config.Default(root)
	cfg.SemanticProvider = ""
	svc, err := core.Open(context.Background(), cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	plan, err := (Engine{Service: svc}).Prepare(context.Background(), "typo-session", "поправить опечатку в тексте парсера")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Route.Tier != router.TierS || plan.Route.Review != router.ReviewSkip {
		t.Fatalf("typo route: tier=%s review=%s (%s)", plan.Route.Tier, plan.Route.Review, plan.Route.ReviewReason)
	}
	if plan.ContextBudget != cfg.RoleContextTokens {
		t.Fatalf("tier S context budget = %d, want the role budget %d", plan.ContextBudget, cfg.RoleContextTokens)
	}
	if !has(plan.MechanicalSteps, "tier_s_skip_semantic") {
		t.Fatalf("tier S should skip semantic lookups: %v", plan.MechanicalSteps)
	}

	sum := plan.Summary()
	full, _ := json.Marshal(plan)
	compact, _ := json.Marshal(sum)
	if len(compact) >= len(full) {
		t.Fatalf("summary %d bytes is not smaller than the plan %d bytes", len(compact), len(full))
	}
	if strings.Contains(string(compact), `"packet"`) || strings.Contains(string(compact), `"baseline"`) || strings.Contains(string(compact), `"mechanical_steps"`) {
		t.Fatalf("summary leaks full-plan fields: %s", compact)
	}
	if sum.Route.Tier != router.TierS || sum.Context.Markdown == "" || sum.Context.BudgetTokens != cfg.RoleContextTokens || !strings.Contains(sum.Next, "Tier S") {
		t.Fatalf("summary = %+v", sum)
	}
	if sum.Impact.UserDirtyCount != 1 || !has(sum.Impact.UserDirty, "README.md") {
		t.Fatalf("user-dirty summary = %+v", sum.Impact)
	}
}

func TestHeadCapsLists(t *testing.T) {
	list := []string{"a", "b", "c"}
	if got := head(list, 2); len(got) != 2 || got[1] != "b" {
		t.Fatalf("head = %v", got)
	}
	if got := head(list, 5); len(got) != 3 {
		t.Fatalf("head = %v", got)
	}
}
