package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ulaista/usage-ai-on-dev/internal/config"
	"github.com/ulaista/usage-ai-on-dev/internal/domain"
	"github.com/ulaista/usage-ai-on-dev/internal/roles"
	"github.com/ulaista/usage-ai-on-dev/internal/roletelemetry"
	"github.com/ulaista/usage-ai-on-dev/internal/store"
)

const telemetryUsage = `usage:
  brain-core [--root PATH] telemetry [model]          model latency/token summary (local worker)
  brain-core [--root PATH] telemetry --roles [--json] [--global]
                                                      role runs: count, accept rate, avg time/tokens/cost
  brain-core [--root PATH] telemetry record --claude-hook
                                                      record a role run from Claude Code SubagentStop hook JSON on stdin
  brain-core [--root PATH] telemetry record --role NAME [--client C] [--agent-id ID] [--model M]
                     [--duration-ms N] [--input-tokens N] [--output-tokens N] [--cost-usd X]
                     [--findings N] [--accepted N] [--fixed N] [--refused N] [--outcome done|blocked|error]
  brain-core [--root PATH] telemetry verdict (--run ID | --agent-id ID | --role NAME)
                     [--findings N] [--accepted N] [--fixed N] [--refused N]

The hook writes into the store the project-brain MCP server of that session
uses: the hook cwd when it has .project-brain, else the git top level of the
cwd, else the nearest parent with .project-brain, else the global telemetry
store ($BRAIN_TELEMETRY_HOME, default ~/.local/state/project-brain), which
"telemetry --roles --global" reads. Only subagents that are Project Brain roles
are recorded. Hook mode always exits 0 so a telemetry problem never blocks
Claude Code.`

// optInt is an int flag that remembers whether it was set.
type optInt struct{ v *int }

func (o *optInt) String() string {
	if o.v == nil {
		return ""
	}
	return fmt.Sprint(*o.v)
}
func (o *optInt) Set(s string) error {
	var n int
	if _, err := fmt.Sscan(s, &n); err != nil || n < 0 {
		return fmt.Errorf("want a non-negative integer, got %q", s)
	}
	o.v = &n
	return nil
}

// globalStateDir is where runs outside any git repository are recorded.
func globalStateDir() string {
	if dir := os.Getenv("BRAIN_TELEMETRY_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "project-brain")
	}
	return filepath.Join(home, ".local", "state", "project-brain")
}

func gitTopLevel(dir string) (string, bool) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", false
	}
	top := strings.TrimSpace(string(out))
	return top, top != ""
}

// telemetryTarget is the store a telemetry command reads or writes.
type telemetryTarget struct {
	project string // project root, or "global"
	dbPath  string
}

func projectTarget(root string) (telemetryTarget, error) {
	cfg, err := config.Load(root)
	if err != nil {
		return telemetryTarget{}, err
	}
	return telemetryTarget{project: cfg.Root, dbPath: cfg.DatabasePath}, nil
}

func hasState(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".project-brain"))
	return err == nil && info.IsDir()
}

// hookTarget picks the store for a SubagentStop hook fired in dir. The
// project-brain MCP server runs with the session's cwd as root, so the hook
// must land in the same store for the role's self-report and the hook record
// to merge into one run.
func hookTarget(dir string) (telemetryTarget, error) {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if hasState(dir) {
		return projectTarget(dir)
	}
	if top, ok := gitTopLevel(dir); ok {
		return projectTarget(top)
	}
	for p := filepath.Dir(dir); p != filepath.Dir(p); p = filepath.Dir(p) {
		if hasState(p) {
			return projectTarget(p)
		}
	}
	return globalTarget(), nil
}

// isRole reports whether a subagent type is a Project Brain role. Built-in or
// unrelated subagents (Explore, general-purpose, ...) are not recorded. If the
// roles cannot be loaded, every subagent is accepted.
func isRole(name string) bool {
	list, err := roles.FromEnv()
	if err != nil {
		return true
	}
	_, err = roles.Find(list, name)
	return err == nil
}

func globalTarget() telemetryTarget {
	dir := globalStateDir()
	return telemetryTarget{project: "global", dbPath: filepath.Join(dir, "brain.db")}
}

// runTelemetry implements "brain-core telemetry ..." and returns the exit code.
// root is the --root value and rootSet says whether it was given explicitly.
func runTelemetry(args []string, root string, rootSet bool, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx := context.Background()
	abs, err := filepath.Abs(root)
	if err != nil {
		fmt.Fprintln(stderr, "brain-core telemetry:", err)
		return 1
	}
	if len(args) > 0 {
		switch args[0] {
		case "record":
			return telemetryRecord(ctx, args[1:], abs, rootSet, stdin, stdout, stderr)
		case "verdict":
			return telemetryVerdict(ctx, args[1:], abs, stdout, stderr)
		case "-h", "--help", "help":
			fmt.Fprintln(stdout, telemetryUsage)
			return 0
		}
	}
	fs := flag.NewFlagSet("telemetry", flag.ContinueOnError)
	fs.SetOutput(stderr)
	byRole := fs.Bool("roles", false, "summarize developer-agent role runs")
	asJSON := fs.Bool("json", false, "print JSON")
	global := fs.Bool("global", false, "read the global telemetry store")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(stderr, telemetryUsage)
		return 2
	}
	target := globalTarget()
	if !*global {
		if target, err = projectTarget(abs); err != nil {
			fmt.Fprintln(stderr, "brain-core telemetry:", err)
			return 1
		}
	}
	st, err := store.Open(target.dbPath)
	if err != nil {
		fmt.Fprintln(stderr, "brain-core telemetry:", err)
		return 1
	}
	defer st.Close()
	if !*byRole {
		model := ""
		if fs.NArg() > 0 {
			model = fs.Arg(0)
		}
		stats, err := st.TelemetrySummary(ctx, model)
		if err != nil {
			fmt.Fprintln(stderr, "brain-core telemetry:", err)
			return 1
		}
		return printJSONTo(stdout, stats)
	}
	stats, err := st.RoleSummary(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "brain-core telemetry:", err)
		return 1
	}
	if *asJSON {
		return printJSONTo(stdout, map[string]any{"project": target.project, "roles": stats})
	}
	fmt.Fprint(stdout, roletelemetry.RenderReport(target.project, stats))
	return 0
}

func telemetryRecord(ctx context.Context, args []string, root string, rootSet bool, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	fs := flag.NewFlagSet("telemetry record", flag.ContinueOnError)
	fs.SetOutput(stderr)
	hook := fs.Bool("claude-hook", false, "read Claude Code SubagentStop hook JSON from stdin")
	quiet := fs.Bool("quiet", false, "print nothing on success")
	var run domain.RoleRun
	fs.StringVar(&run.Role, "role", "", "role name")
	fs.StringVar(&run.Client, "client", "cli", "AI client (claude-code, codex, kimi, ...)")
	fs.StringVar(&run.AgentID, "agent-id", "", "client's agent/run id")
	fs.StringVar(&run.SessionID, "session-id", "", "PB or client session id")
	fs.StringVar(&run.Model, "model", "", "model id")
	fs.StringVar(&run.Task, "task", "", "short task description")
	fs.StringVar(&run.Outcome, "outcome", "done", "done, blocked or error")
	fs.StringVar(&run.Summary, "summary", "", "one-line result")
	fs.Int64Var(&run.DurationMS, "duration-ms", 0, "wall time in ms")
	fs.Int64Var(&run.InputTokens, "input-tokens", 0, "uncached input tokens")
	fs.Int64Var(&run.OutputTokens, "output-tokens", 0, "output tokens")
	fs.Int64Var(&run.CacheReadTokens, "cache-read-tokens", 0, "cache-read input tokens")
	fs.Int64Var(&run.CacheWriteTokens, "cache-write-tokens", 0, "cache-write input tokens")
	fs.Float64Var(&run.CostUSD, "cost-usd", 0, "cost in USD (estimated from tokens and model when 0)")
	var findings, accepted, fixed, refused optInt
	fs.Var(&findings, "findings", "findings reported")
	fs.Var(&accepted, "accepted", "findings accepted")
	fs.Var(&fixed, "fixed", "findings fixed")
	fs.Var(&refused, "refused", "findings refused")
	if err := fs.Parse(args); err != nil {
		if *hook {
			return 0
		}
		return 2
	}
	if *hook {
		// A panic exits with status 2, which would block the subagent.
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintln(stderr, "brain-core telemetry record: internal error:", r)
				code = 0
			}
		}()
	}
	now := time.Now().UTC()
	var target telemetryTarget
	var err error
	if *hook {
		// Hook mode: never fail the subagent; report problems on stderr only.
		in, perr := roletelemetry.ParseHookInput(stdin)
		if perr != nil {
			fmt.Fprintln(stderr, "brain-core telemetry record:", perr)
			return 0
		}
		if !isRole(in.AgentType) {
			return 0
		}
		if rootSet || in.Cwd == "" {
			target, err = projectTarget(root)
		} else {
			target, err = hookTarget(in.Cwd)
		}
		if err != nil {
			fmt.Fprintln(stderr, "brain-core telemetry record:", err)
			return 0
		}
		hookRun, rerr := roletelemetry.RunFromHook(in, target.project, now)
		if rerr != nil {
			fmt.Fprintln(stderr, "brain-core telemetry record: usage unavailable:", rerr)
		}
		run = hookRun
	} else {
		if strings.TrimSpace(run.Role) == "" {
			fmt.Fprintln(stderr, "brain-core telemetry record: --role is required (or --claude-hook)")
			return 2
		}
		if target, err = projectTarget(root); err != nil {
			fmt.Fprintln(stderr, "brain-core telemetry record:", err)
			return 1
		}
		run.Project, run.Source, run.CreatedAt = target.project, "cli", now
		run.Findings, run.Accepted, run.Fixed, run.Refused = findings.v, accepted.v, fixed.v, refused.v
		if accepted.v != nil || refused.v != nil {
			// Recording accepted/refused by hand is the orchestrator's verdict.
			run.VerdictAt = now
		}
		if run.CostUSD == 0 && run.Model != "" {
			u := roletelemetry.Usage{Input: run.InputTokens, Output: run.OutputTokens, CacheRead: run.CacheReadTokens, CacheWrite5m: run.CacheWriteTokens}
			if cost, ok := roletelemetry.Cost(run.Model, u); ok {
				run.CostUSD = cost
			}
		}
	}
	exit := func(code int) int {
		if *hook {
			return 0
		}
		return code
	}
	st, err := store.Open(target.dbPath)
	if err != nil {
		fmt.Fprintln(stderr, "brain-core telemetry record:", err)
		return exit(1)
	}
	defer st.Close()
	saved, err := st.RecordRoleRun(ctx, run)
	if err != nil {
		fmt.Fprintln(stderr, "brain-core telemetry record:", err)
		return exit(1)
	}
	if !*quiet && !*hook {
		return printJSONTo(stdout, saved)
	}
	return 0
}

func telemetryVerdict(ctx context.Context, args []string, root string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("telemetry verdict", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var v store.RoleVerdict
	fs.StringVar(&v.RunID, "run", "", "role run id")
	fs.StringVar(&v.AgentID, "agent-id", "", "client agent id")
	fs.StringVar(&v.Role, "role", "", "latest run of this role without a verdict")
	var findings, accepted, fixed, refused optInt
	fs.Var(&findings, "findings", "findings reported")
	fs.Var(&accepted, "accepted", "findings accepted")
	fs.Var(&fixed, "fixed", "findings fixed")
	fs.Var(&refused, "refused", "findings refused")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	v.Findings, v.Accepted, v.Fixed, v.Refused = findings.v, accepted.v, fixed.v, refused.v
	target, err := projectTarget(root)
	if err != nil {
		fmt.Fprintln(stderr, "brain-core telemetry verdict:", err)
		return 1
	}
	st, err := store.Open(target.dbPath)
	if err != nil {
		fmt.Fprintln(stderr, "brain-core telemetry verdict:", err)
		return 1
	}
	defer st.Close()
	run, err := st.RecordRoleVerdict(ctx, v)
	if errors.Is(err, store.ErrRoleRunNotFound) {
		fmt.Fprintln(stderr, "brain-core telemetry verdict: no matching role run")
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, "brain-core telemetry verdict:", err)
		return 1
	}
	return printJSONTo(stdout, run)
}
