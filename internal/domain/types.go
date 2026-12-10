package domain

import "time"

type Intent struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Goal         string    `json:"goal"`
	Status       string    `json:"status"`
	Constraints  []string  `json:"constraints,omitempty"`
	Affected     []string  `json:"affected,omitempty"`
	Verification []string  `json:"verification,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type Batch struct {
	ID        string    `json:"id"`
	IntentID  string    `json:"intent_id"`
	Title     string    `json:"title"`
	Scope     []string  `json:"scope,omitempty"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Execution struct {
	ID            string    `json:"id"`
	Task          string    `json:"task"`
	TaskType      string    `json:"task_type"`
	Model         string    `json:"model"`
	Route         string    `json:"route"`
	LatencyMillis int64     `json:"latency_ms"`
	InputTokens   int       `json:"input_tokens"`
	OutputTokens  int       `json:"output_tokens"`
	Accepted      *bool     `json:"accepted,omitempty"`
	Fallback      bool      `json:"fallback"`
	Error         string    `json:"error,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

type TelemetrySummary struct {
	Samples          int     `json:"samples"`
	Reviewed         int     `json:"reviewed"`
	AcceptanceRate   float64 `json:"acceptance_rate"`
	AverageLatencyMS float64 `json:"avg_latency_ms"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	Fallbacks        int     `json:"fallbacks"`
	Errors           int     `json:"errors"`
}

type WorkloadStats struct {
	TaskType          string  `json:"task_type"`
	Model             string  `json:"model,omitempty"`
	Samples           int     `json:"samples"`
	Reviewed          int     `json:"reviewed"`
	Accepted          int     `json:"accepted"`
	AcceptanceRate    float64 `json:"acceptance_rate"`
	Fallbacks         int     `json:"fallbacks"`
	FallbackRate      float64 `json:"fallback_rate"`
	Errors            int     `json:"errors"`
	ErrorRate         float64 `json:"error_rate"`
	AverageLatencyMS  float64 `json:"avg_latency_ms"`
	AverageInputTokens float64 `json:"avg_input_tokens"`
	AverageOutputTokens float64 `json:"avg_output_tokens"`
}

type CacheSaving struct {
	Kind              string    `json:"kind"`
	Key               string    `json:"key"`
	SavedInputTokens  int       `json:"saved_input_tokens"`
	SavedOutputTokens int       `json:"saved_output_tokens"`
	CreatedAt         time.Time `json:"created_at"`
}

type EconomySummary struct {
	Hits              int   `json:"hits"`
	ContextHits       int   `json:"context_hits"`
	ExecutionHits     int   `json:"execution_hits"`
	AutotuneHits      int   `json:"autotune_hits"`
	SingleflightJoins int   `json:"singleflight_joins"`
	DeltaHits         int   `json:"delta_hits"`
	VerificationHits  int   `json:"verification_capsules"`
	SemanticHits      int   `json:"semantic_hits"`
	SavedInputTokens  int64 `json:"saved_input_tokens"`
	SavedOutputTokens int64 `json:"saved_output_tokens"`
	SavedTotalTokens  int64 `json:"saved_total_tokens"`
}

type SymbolQuery struct {
	Pattern      string `json:"pattern"`
	RelativePath string `json:"relative_path,omitempty"`
	IncludeBody  bool   `json:"include_body,omitempty"`
	Depth        int    `json:"depth,omitempty"`
}

type SemanticResult struct {
	Provider    string `json:"provider"`
	Raw         string `json:"raw"`
	CacheHit    bool   `json:"cache_hit,omitempty"`
	CacheKey    string `json:"cache_key,omitempty"`
	RepoStateID string `json:"repo_state_id,omitempty"`
}

// RoleRun is one run of a developer-agent role (planner, code-reviewer, ...)
// by any AI client. Counters are nil when unknown, so "0 findings" and "not
// reported" stay distinct.
type RoleRun struct {
	ID         string `json:"id"`
	Role       string `json:"role"`
	Client     string `json:"client"`
	Project    string `json:"project"`
	SessionID  string `json:"session_id,omitempty"`
	AgentID    string `json:"agent_id,omitempty"`
	Model      string `json:"model,omitempty"`
	Source     string `json:"source"`
	Task       string `json:"task,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	// InputTokens are uncached input tokens; cache reads and writes are kept
	// apart because they are priced differently.
	InputTokens      int64     `json:"input_tokens"`
	OutputTokens     int64     `json:"output_tokens"`
	CacheReadTokens  int64     `json:"cache_read_tokens"`
	CacheWriteTokens int64     `json:"cache_write_tokens"`
	CostUSD          float64   `json:"cost_usd"`
	Findings         *int      `json:"findings,omitempty"`
	Accepted         *int      `json:"accepted,omitempty"`
	Fixed            *int      `json:"fixed,omitempty"`
	Refused          *int      `json:"refused,omitempty"`
	Outcome          string    `json:"outcome,omitempty"`
	Summary          string    `json:"summary,omitempty"`
	// VerdictAt is when the orchestrator judged the findings. Accepted and
	// Refused are the orchestrator's numbers, never the role's own.
	VerdictAt        time.Time `json:"verdict_at,omitempty"`
	StartedAt        time.Time `json:"started_at"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// TotalTokens is every token the run consumed or produced.
func (r RoleRun) TotalTokens() int64 {
	return r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheWriteTokens
}

// RoleStats aggregates role runs for one role (or all roles when Role is "*").
type RoleStats struct {
	Role            string         `json:"role"`
	Runs            int            `json:"runs"`
	Clients         map[string]int `json:"clients,omitempty"`
	AvgDurationMS   float64        `json:"avg_duration_ms"`
	AvgTokens       float64        `json:"avg_tokens"`
	TotalCostUSD    float64        `json:"total_cost_usd"`
	AvgCostUSD      float64        `json:"avg_cost_usd"`
	CostedRuns      int            `json:"costed_runs"`
	Findings        int            `json:"findings"`
	Accepted        int            `json:"accepted"`
	Fixed           int            `json:"fixed"`
	Refused         int            `json:"refused"`
	JudgedFindings  int            `json:"judged_findings"`
	AcceptanceRate  float64        `json:"acceptance_rate"`
	RunsWithVerdict int            `json:"runs_with_verdict"`
	LastRunAt       time.Time      `json:"last_run_at"`
}
