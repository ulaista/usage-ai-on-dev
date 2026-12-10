package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const hookTranscript = `{"type":"user","timestamp":"2026-12-10T14:05:00Z","message":{"role":"user","content":"Review the diff"}}
{"type":"assistant","timestamp":"2026-12-10T14:05:30Z","message":{"id":"m1","role":"assistant","model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":500,"cache_read_input_tokens":4000,"cache_creation_input_tokens":2000}}}
{"type":"assistant","timestamp":"2026-12-10T14:05:45Z","message":{"id":"m2","role":"assistant","model":"claude-opus-5-5","usage":{"input_tokens":5,"output_tokens":300,"cache_read_input_tokens":6000,"cache_creation_input_tokens":100}}}
`

func TestTelemetryHookRecordAndRolesReport(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	sub := filepath.Join(repo, "src")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	transcripts := t.TempDir()
	agentFile := filepath.Join(transcripts, "agent-a1.jsonl")
	if err := os.WriteFile(agentFile, []byte(hookTranscript), 0o644); err != nil {
		t.Fatal(err)
	}
	hook, _ := json.Marshal(map[string]string{
		"session_id": "s1", "transcript_path": filepath.Join(transcripts, "s1.jsonl"), "cwd": sub,
		"hook_event_name": "SubagentStop", "agent_id": "a1", "agent_type": "code-reviewer",
		"agent_transcript_path": agentFile, "last_assistant_message": "Two findings.\nPB-REPORT: findings=2 fixed=0 refused=0",
	})
	var stdout, stderr bytes.Buffer
	// --root is not set: the hook's cwd (a subdirectory) decides the project.
	if code := runTelemetry([]string{"record", "--claude-hook"}, ".", false, bytes.NewReader(hook), &stdout, &stderr); code != 0 {
		t.Fatalf("record exit %d: %s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("record stderr: %s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(repo, ".project-brain", ".gitignore")); err != nil {
		t.Fatalf("hook did not record into the repo state dir: %v", err)
	}

	stdout.Reset()
	if code := runTelemetry([]string{"verdict", "--agent-id", "a1", "--accepted", "1", "--refused", "1", "--fixed", "1"}, repo, true, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("verdict exit %d: %s", code, stderr.String())
	}

	stdout.Reset()
	if code := runTelemetry([]string{"--roles"}, repo, true, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("--roles exit %d: %s", code, stderr.String())
	}
	report := stdout.String()
	for _, want := range []string{"Role runs in", ": 1", "code-reviewer", "45s", "12.9k", "50%", "claude-code:1"} {
		if !strings.Contains(report, want) {
			t.Fatalf("report lacks %q:\n%s", want, report)
		}
	}

	stdout.Reset()
	if code := runTelemetry([]string{"--roles", "--json"}, repo, true, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("--roles --json exit %d", code)
	}
	var parsed struct {
		Roles []struct {
			Role           string  `json:"role"`
			Runs           int     `json:"runs"`
			AcceptanceRate float64 `json:"acceptance_rate"`
			AvgCostUSD     float64 `json:"avg_cost_usd"`
		} `json:"roles"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Roles) != 2 || parsed.Roles[0].Role != "code-reviewer" || parsed.Roles[0].AcceptanceRate != 0.5 || parsed.Roles[0].AvgCostUSD <= 0 {
		t.Fatalf("json = %s", stdout.String())
	}
}

func TestTelemetryHookNeverFails(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runTelemetry([]string{"record", "--claude-hook"}, ".", false, strings.NewReader("not json"), &stdout, &stderr); code != 0 {
		t.Fatalf("hook mode returned %d", code)
	}
	if !strings.Contains(stderr.String(), "decode hook input") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestTelemetryRecordOutsideGitGoesGlobal(t *testing.T) {
	global := t.TempDir()
	t.Setenv("BRAIN_TELEMETRY_HOME", global)
	plain := t.TempDir()
	hook := `{"hook_event_name":"SubagentStop","agent_type":"planner","agent_id":"p1","cwd":"` + plain + `"}`
	var stdout, stderr bytes.Buffer
	if code := runTelemetry([]string{"record", "--claude-hook"}, ".", false, strings.NewReader(hook), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(plain, ".project-brain")); !os.IsNotExist(err) {
		t.Fatal("hook created state in a non-git directory")
	}
	stdout.Reset()
	if code := runTelemetry([]string{"--roles", "--global"}, ".", false, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "planner") {
		t.Fatalf("global report:\n%s", stdout.String())
	}
}

// The MCP server runs with the session cwd as root; outside git the hook must
// write to the same .project-brain (here a parent such as ~/dev), not to the
// global store.
func TestTelemetryHookUsesTheMCPStore(t *testing.T) {
	global := t.TempDir()
	t.Setenv("BRAIN_TELEMETRY_HOME", global)
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, ".project-brain"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(workspace, "notes")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{workspace, sub} {
		target, err := hookTarget(cwd)
		if err != nil {
			t.Fatal(err)
		}
		if target.project != workspace {
			t.Fatalf("hookTarget(%s) = %s, want %s", cwd, target.project, workspace)
		}
	}
}

func TestTelemetryHookSkipsNonRoleSubagents(t *testing.T) {
	global := t.TempDir()
	t.Setenv("BRAIN_TELEMETRY_HOME", global)
	plain := t.TempDir()
	hook := `{"hook_event_name":"SubagentStop","agent_type":"Explore","agent_id":"e1","cwd":"` + plain + `"}`
	var stdout, stderr bytes.Buffer
	if code := runTelemetry([]string{"record", "--claude-hook"}, ".", false, strings.NewReader(hook), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(global, "brain.db")); !os.IsNotExist(err) {
		t.Fatalf("a built-in subagent was recorded (stderr %q)", stderr.String())
	}
}
