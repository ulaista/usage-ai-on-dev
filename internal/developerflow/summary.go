package developerflow

import (
	"github.com/ulaista/usage-ai-on-dev/internal/router"
)

// Summary is the default developer-flow answer: what the orchestrator needs to
// decide and start working (route, tier, review, impact, context markdown),
// without the baseline, semantic evidence, packet JSON and mechanical steps
// that the full Plan carries. The full Plan is returned with detail=full.
type Summary struct {
	SessionID string         `json:"session_id"`
	Task      string         `json:"task"`
	Project   ProjectSummary `json:"project"`
	Route     RouteSummary   `json:"route"`
	Impact    ImpactSummary  `json:"impact"`
	Context   ContextSummary `json:"context"`
	Warnings  []string       `json:"warnings,omitempty"`
	// PlannedLocalAICalls and PlannedStrongAICalls are the expected model calls.
	PlannedLocalAICalls  int `json:"planned_local_ai_calls"`
	PlannedStrongAICalls int `json:"planned_strong_ai_calls"`
	// Next says what the tier implies for the rest of the task.
	Next   string `json:"next"`
	Detail string `json:"detail"`
}

type ProjectSummary struct {
	Mode       string   `json:"mode"`
	Languages  []string `json:"languages,omitempty"`
	Frameworks []string `json:"frameworks,omitempty"`
	TestTools  []string `json:"test_tools,omitempty"`
}

type RouteSummary struct {
	Route               string `json:"route"`
	Tier                string `json:"tier"`
	TierReason          string `json:"tier_reason"`
	TaskType            string `json:"task_type"`
	Risk                string `json:"risk"`
	Sensitive           string `json:"sensitive,omitempty"`
	Review              string `json:"review"`
	ReviewReason        string `json:"review_reason"`
	RequireStrongReview bool   `json:"require_strong_review"`
	DiscoveryRequired   bool   `json:"discovery_required,omitempty"`
	Reason              string `json:"reason"`
}

type ImpactSummary struct {
	AffectedFiles  []string `json:"affected_files,omitempty"`
	RelatedTests   []string `json:"related_tests,omitempty"`
	RelatedConfig  []string `json:"related_config,omitempty"`
	UserDirty      []string `json:"user_dirty,omitempty"`
	UserDirtyCount int      `json:"user_dirty_count,omitempty"`
	Conflicts      []string `json:"ownership_conflicts,omitempty"`
	DiscoveryReady bool     `json:"discovery_ready"`
	Missing        []string `json:"missing,omitempty"`
}

type ContextSummary struct {
	CacheHit        bool   `json:"cache_hit"`
	StateID         string `json:"state_id"`
	BudgetTokens    int    `json:"budget_tokens"`
	EstimatedTokens int    `json:"estimated_tokens"`
	Markdown        string `json:"markdown"`
}

// List caps in the summary; the full plan has everything.
const (
	summaryAffected = 8
	summaryTests    = 5
	summaryConfig   = 5
	summaryDirty    = 10
)

// Summary condenses the plan.
func (p Plan) Summary() Summary {
	r := p.Route
	return Summary{
		SessionID: p.SessionID,
		Task:      p.Task,
		Project:   ProjectSummary{Mode: p.Project.Mode, Languages: p.Project.Languages, Frameworks: p.Project.Frameworks, TestTools: p.Project.TestTools},
		Route: RouteSummary{
			Route: r.Route, Tier: r.Tier, TierReason: r.TierReason, TaskType: r.TaskType, Risk: r.Risk, Sensitive: r.Sensitive,
			Review: r.Review, ReviewReason: r.ReviewReason, RequireStrongReview: r.RequireStrongReview, DiscoveryRequired: r.DiscoveryRequired, Reason: r.Reason,
		},
		Impact: ImpactSummary{
			AffectedFiles:  head(p.Impact.AffectedFiles, summaryAffected),
			RelatedTests:   head(p.Impact.RelatedTests, summaryTests),
			RelatedConfig:  head(p.Impact.RelatedConfig, summaryConfig),
			UserDirty:      head(p.Impact.Ownership.UserDirty, summaryDirty),
			UserDirtyCount: len(p.Impact.Ownership.UserDirty),
			Conflicts:      p.Impact.Ownership.Conflicts,
			DiscoveryReady: p.Impact.DiscoveryReady,
			Missing:        p.Impact.Missing,
		},
		Context: ContextSummary{
			CacheHit: p.Context.Hit, StateID: p.Context.StateID, BudgetTokens: p.ContextBudget,
			EstimatedTokens: p.Context.Packet.EstimatedTokens, Markdown: p.Context.Packet.RenderMarkdown(),
		},
		Warnings:            p.Warnings,
		PlannedLocalAICalls: p.PlannedLocalAICalls, PlannedStrongAICalls: p.PlannedStrongAICalls,
		Next:   nextStep(r.Tier),
		Detail: "compact answer; pass detail=\"full\" (CLI: --full) for the baseline, semantic evidence, context packet and mechanical steps",
	}
}

func nextStep(tier string) string {
	switch tier {
	case router.TierS:
		return "Tier S: make the edit yourself and run the project's tests. No roles, and next time no developer flow for a task like this. If the diff grew past one file or ~20 lines, or touched logic, call brain_route(task, session_id) and follow its review flag."
	case router.TierL:
		return "Tier L: plan first (planner: intent and batches in Project Brain), then implement batch by batch; after the change call brain_route(task, session_id) and follow its review flag."
	default:
		return "Tier M: work in this session with this context; call roles only by their own rules; after the change call brain_route(task, session_id) and follow its review flag."
	}
}

func head(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return list[:n]
}
