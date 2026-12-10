package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ulaista/usage-ai-on-dev/internal/domain"
)

// ErrRoleRunNotFound is returned when a verdict names no recorded run.
var ErrRoleRunNotFound = errors.New("role run not found")

// mergeWindow is how far apart an MCP self-report and a hook record of the same
// run may be and still be treated as one run.
const mergeWindow = 2 * time.Minute

const roleRunColumns = `id,role,client,project,session_id,agent_id,model,source,task,duration_ms,input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,cost_usd,findings,accepted,fixed,refused,outcome,summary,verdict_at,started_at,created_at,updated_at`

func newRunID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("RUN-%d", time.Now().UnixNano())
	}
	return "RUN-" + hex.EncodeToString(b[:])
}

// tsLayout has a fixed width, so stored times sort and compare correctly as
// strings (RFC3339Nano drops trailing zeros: "…:00Z" > "…:00.5Z").
const tsLayout = "2006-01-02T15:04:05.000000000Z07:00"

func ts(t time.Time) string { return t.UTC().Format(tsLayout) }

func tsOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

func nullInt(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

type rowScanner interface{ Scan(dest ...any) error }

func scanRoleRun(row rowScanner) (domain.RoleRun, error) {
	var r domain.RoleRun
	var findings, accepted, fixed, refused sql.NullInt64
	var verdict, started, created, updated string
	err := row.Scan(&r.ID, &r.Role, &r.Client, &r.Project, &r.SessionID, &r.AgentID, &r.Model, &r.Source, &r.Task, &r.DurationMS, &r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens, &r.CostUSD, &findings, &accepted, &fixed, &refused, &r.Outcome, &r.Summary, &verdict, &started, &created, &updated)
	if err != nil {
		return r, err
	}
	toPtr := func(v sql.NullInt64) *int {
		if !v.Valid {
			return nil
		}
		n := int(v.Int64)
		return &n
	}
	r.Findings, r.Accepted, r.Fixed, r.Refused = toPtr(findings), toPtr(accepted), toPtr(fixed), toPtr(refused)
	if verdict != "" {
		r.VerdictAt, _ = time.Parse(time.RFC3339Nano, verdict)
	}
	r.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
	r.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	r.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return r, nil
}

func (s *Store) writeRoleRun(ctx context.Context, r domain.RoleRun) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO role_runs (`+roleRunColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.Role, r.Client, r.Project, r.SessionID, r.AgentID, r.Model, r.Source, r.Task, r.DurationMS, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.CostUSD,
		nullInt(r.Findings), nullInt(r.Accepted), nullInt(r.Fixed), nullInt(r.Refused), r.Outcome, r.Summary, tsOrEmpty(r.VerdictAt), ts(r.StartedAt), ts(r.CreatedAt), ts(r.UpdatedAt))
	return err
}

// GetRoleRun loads one run by id.
func (s *Store) GetRoleRun(ctx context.Context, id string) (domain.RoleRun, error) {
	r, err := scanRoleRun(s.db.QueryRowContext(ctx, `SELECT `+roleRunColumns+` FROM role_runs WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrRoleRunNotFound
	}
	return r, err
}

// RecordRoleRun stores a role run, merging it into the record of the same run
// when one exists: the same run id, the same agent id, or an MCP self-report of
// the same role and client without an agent id made during the run (a role
// that called brain_role_report and was then also seen by the SubagentStop
// hook). Merging keeps known values and fills the unknown ones, so neither
// source double-counts the run.
//
// Accepted and Refused are kept only together with VerdictAt: a role cannot
// judge its own findings, so self-reports and hook trailers never count as a
// verdict. A run without a role is never inserted: an update of a run that is
// not recorded returns ErrRoleRunNotFound.
func (s *Store) RecordRoleRun(ctx context.Context, run domain.RoleRun) (domain.RoleRun, error) {
	now := time.Now().UTC()
	if run.VerdictAt.IsZero() {
		run.Accepted, run.Refused = nil, nil
	}
	existing, found, err := s.findSameRun(ctx, run, now)
	if err != nil {
		return domain.RoleRun{}, err
	}
	if found {
		merged := mergeRoleRun(existing, run)
		merged.UpdatedAt = now
		return merged, s.writeRoleRun(ctx, merged)
	}
	if strings.TrimSpace(run.Role) == "" {
		if run.ID != "" || run.AgentID != "" {
			return domain.RoleRun{}, ErrRoleRunNotFound
		}
		return domain.RoleRun{}, fmt.Errorf("role is required")
	}
	if run.Outcome == "" {
		run.Outcome = "done"
	}
	if run.ID == "" {
		run.ID = newRunID()
	}
	if run.CreatedAt.IsZero() {
		run.CreatedAt = now
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = run.CreatedAt.Add(-time.Duration(run.DurationMS) * time.Millisecond)
	}
	run.UpdatedAt = now
	return run, s.writeRoleRun(ctx, run)
}

func (s *Store) findSameRun(ctx context.Context, run domain.RoleRun, now time.Time) (domain.RoleRun, bool, error) {
	if run.ID != "" {
		r, err := s.GetRoleRun(ctx, run.ID)
		if err == nil {
			return r, true, nil
		}
		if !errors.Is(err, ErrRoleRunNotFound) {
			return r, false, err
		}
	}
	if run.AgentID != "" {
		r, err := scanRoleRun(s.db.QueryRowContext(ctx, `SELECT `+roleRunColumns+` FROM role_runs WHERE agent_id=? ORDER BY created_at DESC LIMIT 1`, run.AgentID))
		if err == nil {
			return r, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return r, false, err
		}
		// A hook record may complete a self-report the role made during the
		// same run, before its agent id was known.
		start := run.StartedAt
		if start.IsZero() {
			start = now.Add(-time.Duration(run.DurationMS) * time.Millisecond)
		}
		end := run.CreatedAt
		if end.IsZero() {
			end = now
		}
		return s.findSelfReport(ctx, run, start, end)
	}
	return domain.RoleRun{}, false, nil
}

// findSelfReport looks for the MCP self-report a hook record completes: same
// role and client, no agent id yet, made during the run. Session ids that are
// both known must match. When several runs of the role overlap and the session
// cannot tell them apart, nothing is merged: two separate rows are better
// than findings attached to the wrong run.
func (s *Store) findSelfReport(ctx context.Context, run domain.RoleRun, start, end time.Time) (domain.RoleRun, bool, error) {
	if strings.TrimSpace(run.Role) == "" {
		return domain.RoleRun{}, false, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+roleRunColumns+` FROM role_runs WHERE role=? AND (client=? OR client IN ('','mcp')) AND agent_id='' AND created_at>=? AND created_at<=? ORDER BY created_at DESC LIMIT 20`,
		run.Role, run.Client, ts(start.Add(-mergeWindow)), ts(end.Add(mergeWindow)))
	if err != nil {
		return domain.RoleRun{}, false, err
	}
	defer rows.Close()
	var candidates, sameSession []domain.RoleRun
	for rows.Next() {
		r, err := scanRoleRun(rows)
		if err != nil {
			return domain.RoleRun{}, false, err
		}
		if run.SessionID != "" && r.SessionID != "" && r.SessionID != run.SessionID {
			continue
		}
		candidates = append(candidates, r)
		if run.SessionID != "" && r.SessionID == run.SessionID {
			sameSession = append(sameSession, r)
		}
	}
	if err := rows.Err(); err != nil {
		return domain.RoleRun{}, false, err
	}
	switch {
	case len(candidates) == 1:
		return candidates[0], true, nil
	case len(sameSession) == 1:
		return sameSession[0], true, nil
	}
	return domain.RoleRun{}, false, nil
}

func mergeRoleRun(base, in domain.RoleRun) domain.RoleRun {
	str := func(dst *string, v string) {
		if strings.TrimSpace(v) != "" {
			*dst = v
		}
	}
	num := func(dst *int64, v int64) {
		if v > 0 {
			*dst = v
		}
	}
	ptr := func(dst **int, v *int) {
		if v != nil {
			n := *v
			*dst = &n
		}
	}
	str(&base.Role, in.Role)
	str(&base.Client, in.Client)
	str(&base.Project, in.Project)
	str(&base.SessionID, in.SessionID)
	str(&base.AgentID, in.AgentID)
	str(&base.Model, in.Model)
	str(&base.Task, in.Task)
	str(&base.Outcome, in.Outcome)
	str(&base.Summary, in.Summary)
	if in.Source != "" && !strings.Contains(base.Source, in.Source) {
		if base.Source == "" {
			base.Source = in.Source
		} else {
			base.Source += "+" + in.Source
		}
	}
	num(&base.DurationMS, in.DurationMS)
	num(&base.InputTokens, in.InputTokens)
	num(&base.OutputTokens, in.OutputTokens)
	num(&base.CacheReadTokens, in.CacheReadTokens)
	num(&base.CacheWriteTokens, in.CacheWriteTokens)
	if in.CostUSD > 0 {
		base.CostUSD = in.CostUSD
	}
	ptr(&base.Findings, in.Findings)
	ptr(&base.Accepted, in.Accepted)
	ptr(&base.Fixed, in.Fixed)
	ptr(&base.Refused, in.Refused)
	if !in.VerdictAt.IsZero() {
		base.VerdictAt = in.VerdictAt
	}
	if !in.StartedAt.IsZero() && (base.StartedAt.IsZero() || in.StartedAt.Before(base.StartedAt)) {
		base.StartedAt = in.StartedAt
	}
	return base
}

// RoleVerdict is the orchestrator's judgement of a role run's findings.
type RoleVerdict struct {
	RunID    string
	AgentID  string
	Role     string
	Accepted *int
	Fixed    *int
	Refused  *int
	Findings *int
}

// RecordRoleVerdict attaches accepted/fixed/refused counts to a run, found by
// run id, by agent id, or, with only a role, the latest run of that role still
// without a verdict. Counts must not be negative.
func (s *Store) RecordRoleVerdict(ctx context.Context, v RoleVerdict) (domain.RoleRun, error) {
	var row *sql.Row
	for _, n := range []*int{v.Accepted, v.Fixed, v.Refused, v.Findings} {
		if n != nil && *n < 0 {
			return domain.RoleRun{}, fmt.Errorf("verdict counts must not be negative")
		}
	}
	switch {
	case v.RunID != "":
		row = s.db.QueryRowContext(ctx, `SELECT `+roleRunColumns+` FROM role_runs WHERE id=?`, v.RunID)
	case v.AgentID != "":
		row = s.db.QueryRowContext(ctx, `SELECT `+roleRunColumns+` FROM role_runs WHERE agent_id=? ORDER BY created_at DESC LIMIT 1`, v.AgentID)
	case v.Role != "":
		row = s.db.QueryRowContext(ctx, `SELECT `+roleRunColumns+` FROM role_runs WHERE role=? AND verdict_at='' ORDER BY created_at DESC LIMIT 1`, v.Role)
	default:
		return domain.RoleRun{}, fmt.Errorf("run_id, agent_id or role is required")
	}
	run, err := scanRoleRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return run, ErrRoleRunNotFound
	}
	if err != nil {
		return run, err
	}
	now := time.Now().UTC()
	run = mergeRoleRun(run, domain.RoleRun{Accepted: v.Accepted, Fixed: v.Fixed, Refused: v.Refused, Findings: v.Findings, VerdictAt: now})
	run.UpdatedAt = now
	return run, s.writeRoleRun(ctx, run)
}

// ListRoleRuns returns runs newest first; role "" means every role.
func (s *Store) ListRoleRuns(ctx context.Context, role string, limit int) ([]domain.RoleRun, error) {
	if limit <= 0 {
		limit = 1000
	}
	query := `SELECT ` + roleRunColumns + ` FROM role_runs`
	args := []any{}
	if role != "" {
		query += ` WHERE role=?`
		args = append(args, role)
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.RoleRun
	for rows.Next() {
		r, err := scanRoleRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RoleSummary aggregates runs per role, sorted by run count, followed by a
// "*" row for all roles together.
func (s *Store) RoleSummary(ctx context.Context) ([]domain.RoleStats, error) {
	runs, err := s.ListRoleRuns(ctx, "", 1<<30)
	if err != nil {
		return nil, err
	}
	return SummarizeRoleRuns(runs), nil
}

// SummarizeRoleRuns is RoleSummary over an in-memory list.
func SummarizeRoleRuns(runs []domain.RoleRun) []domain.RoleStats {
	byRole := map[string]*domain.RoleStats{}
	total := &domain.RoleStats{Role: "*", Clients: map[string]int{}}
	add := func(st *domain.RoleStats, r domain.RoleRun) {
		st.Runs++
		client := r.Client
		if client == "" {
			client = "unknown"
		}
		st.Clients[client]++
		st.AvgDurationMS += float64(r.DurationMS)
		st.AvgTokens += float64(r.TotalTokens())
		if r.CostUSD > 0 {
			st.TotalCostUSD += r.CostUSD
			st.CostedRuns++
		}
		if r.Findings != nil {
			st.Findings += *r.Findings
		}
		if !r.VerdictAt.IsZero() {
			st.RunsWithVerdict++
			accepted, refused := 0, 0
			if r.Accepted != nil {
				accepted = *r.Accepted
			}
			if r.Refused != nil {
				refused = *r.Refused
			}
			st.Accepted += accepted
			st.Refused += refused
			judged := accepted + refused
			if r.Findings != nil && *r.Findings > judged {
				judged = *r.Findings
			}
			st.JudgedFindings += judged
		}
		if r.Fixed != nil {
			st.Fixed += *r.Fixed
		}
		if r.CreatedAt.After(st.LastRunAt) {
			st.LastRunAt = r.CreatedAt
		}
	}
	for _, r := range runs {
		st := byRole[r.Role]
		if st == nil {
			st = &domain.RoleStats{Role: r.Role, Clients: map[string]int{}}
			byRole[r.Role] = st
		}
		add(st, r)
		add(total, r)
	}
	finish := func(st *domain.RoleStats) domain.RoleStats {
		if st.Runs > 0 {
			st.AvgDurationMS /= float64(st.Runs)
			st.AvgTokens /= float64(st.Runs)
		}
		if st.CostedRuns > 0 {
			st.AvgCostUSD = st.TotalCostUSD / float64(st.CostedRuns)
		}
		if st.JudgedFindings > 0 {
			st.AcceptanceRate = float64(st.Accepted) / float64(st.JudgedFindings)
		}
		return *st
	}
	out := make([]domain.RoleStats, 0, len(byRole)+1)
	for _, st := range byRole {
		out = append(out, finish(st))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Runs != out[j].Runs {
			return out[i].Runs > out[j].Runs
		}
		return out[i].Role < out[j].Role
	})
	if total.Runs > 0 {
		out = append(out, finish(total))
	}
	return out
}
