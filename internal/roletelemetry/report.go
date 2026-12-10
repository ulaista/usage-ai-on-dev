package roletelemetry

import (
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/ulaista/usage-ai-on-dev/internal/domain"
)

// RenderReport renders role stats as a plain-text table for `telemetry --roles`.
func RenderReport(project string, stats []domain.RoleStats) string {
	var b strings.Builder
	runs := 0
	for _, st := range stats {
		if st.Role != "*" {
			runs += st.Runs
		}
	}
	fmt.Fprintf(&b, "Role runs in %s: %d\n", project, runs)
	if runs == 0 {
		b.WriteString("No role runs recorded yet. Record them with the SubagentStop hook (`brain-core telemetry record --claude-hook`) or the brain_role_report MCP tool.\n")
		return b.String()
	}
	b.WriteString("\n")
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "role\truns\tavg time\tavg tokens\tavg cost\ttotal cost\tfindings\taccepted\taccept rate\tfixed\trefused\tclients\t")
	for _, st := range stats {
		role := st.Role
		if role == "*" {
			role = "all roles"
		}
		rate := "—"
		if st.JudgedFindings > 0 {
			rate = fmt.Sprintf("%.0f%%", st.AcceptanceRate*100)
		}
		avgCost, totalCost := "—", "—"
		if st.CostedRuns > 0 {
			avgCost = fmt.Sprintf("$%.2f", st.AvgCostUSD)
			totalCost = fmt.Sprintf("$%.2f", st.TotalCostUSD)
		}
		fmt.Fprintf(w, "%s\t%d\t%s\t%s\t%s\t%s\t%d\t%d\t%s\t%d\t%d\t%s\t\n",
			role, st.Runs, duration(st.AvgDurationMS), tokens(st.AvgTokens), avgCost, totalCost,
			st.Findings, st.Accepted, rate, st.Fixed, st.Refused, clients(st.Clients))
	}
	w.Flush()
	b.WriteString("\naccept rate = accepted / judged findings (runs with a verdict only); cost = estimate at Anthropic API list prices.\n")
	return b.String()
}

func duration(ms float64) string {
	s := ms / 1000
	if s < 90 {
		return fmt.Sprintf("%.0fs", s)
	}
	return fmt.Sprintf("%.1fm", s/60)
}

func tokens(n float64) string {
	switch {
	case n >= 1e6:
		return fmt.Sprintf("%.1fM", n/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1fk", n/1e3)
	default:
		return fmt.Sprintf("%.0f", n)
	}
}

func clients(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s:%d", k, m[k]))
	}
	return strings.Join(parts, " ")
}
