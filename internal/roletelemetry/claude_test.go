package roletelemetry

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two content blocks of one assistant message repeat the same usage; a second
// message adds more. Usage must be counted once per message id.
const transcript = `{"type":"user","timestamp":"2026-12-10T14:05:34.399Z","message":{"role":"user","content":"Review the cart diff"}}
{"type":"attachment","timestamp":"2026-12-10T14:05:34.415Z"}
{"type":"assistant","timestamp":"2026-12-10T14:05:35.671Z","message":{"id":"msg_1","role":"assistant","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":8000,"cache_read_input_tokens":0,"output_tokens":200,"cache_creation":{"ephemeral_5m_input_tokens":8000,"ephemeral_1h_input_tokens":0}}}}
{"type":"assistant","timestamp":"2026-12-10T14:05:36.619Z","message":{"id":"msg_1","role":"assistant","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":8000,"cache_read_input_tokens":0,"output_tokens":200,"cache_creation":{"ephemeral_5m_input_tokens":8000,"ephemeral_1h_input_tokens":0}}}}
{"type":"user","timestamp":"2026-12-10T14:05:36.661Z","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}
{"type":"assistant","timestamp":"2026-12-10T14:06:14.399Z","message":{"id":"msg_2","role":"assistant","model":"claude-opus-5-5","usage":{"input_tokens":3,"cache_creation_input_tokens":1000,"cache_read_input_tokens":8000,"output_tokens":800}}}
`

func TestReadTranscriptDedupesUsagePerMessage(t *testing.T) {
	st, err := readTranscript(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	u := st.Usage
	if u.Messages != 2 || u.Input != 5 || u.Output != 1000 || u.CacheRead != 8000 || u.CacheWrite() != 9000 {
		t.Fatalf("usage = %+v", u)
	}
	if u.Model != "claude-opus-5-5" || !st.Priced {
		t.Fatalf("model/priced = %q/%v", u.Model, st.Priced)
	}
	// opus 5.5: $4 in, $20 out, $0.20 cache read, 5m write 1.25x input.
	want := (5*4 + 1000*20 + 8000*0.20 + 9000*4*1.25) / 1e6
	if math.Abs(st.CostUSD-want) > 1e-9 {
		t.Fatalf("cost = %v, want %v", st.CostUSD, want)
	}
	if got := st.EndedAt.Sub(st.StartedAt); got != 40*time.Second {
		t.Fatalf("duration = %v", got)
	}
	if st.Task != "Review the cart diff" {
		t.Fatalf("task = %q", st.Task)
	}
}

func TestParseTrailerTakesLastReportLine(t *testing.T) {
	text := "Findings...\nPB-REPORT: findings=9\n\nmore\n**PB-REPORT: findings=3 fixed=1 refused=0 outcome=blocked**"
	tr := ParseTrailer(text)
	if !tr.Found || tr.Findings == nil || *tr.Findings != 3 || *tr.Fixed != 1 || *tr.Refused != 0 || tr.Accepted != nil || tr.Outcome != "blocked" {
		t.Fatalf("trailer = %+v", tr)
	}
	if ParseTrailer("no trailer here").Found {
		t.Fatal("found a trailer in plain text")
	}
}

func TestLookupPriceToleratesPrefixesAndSuffixes(t *testing.T) {
	for _, model := range []string{"claude-opus-5-5", "us.anthropic.claude-opus-5-5", "claude-opus-5-5-20260101", "claude-opus-5-5[1m]"} {
		p, ok := LookupPrice(model)
		if !ok || p.Input != 4 {
			t.Fatalf("%s: %+v %v", model, p, ok)
		}
	}
	if p, ok := LookupPrice("claude-opus-5"); !ok || p.Input != 5 {
		t.Fatalf("opus 5 matched %+v", p)
	}
	if _, ok := LookupPrice("gpt-5"); ok {
		t.Fatal("priced a non-Claude model")
	}
}

func TestRunFromHookDerivesTranscriptPath(t *testing.T) {
	dir := t.TempDir()
	session := filepath.Join(dir, "sess.jsonl")
	sub := filepath.Join(dir, "sess", "subagents")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "agent-abc.jsonl"), []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := ParseHookInput(strings.NewReader(`{"session_id":"s1","transcript_path":"` + session + `","cwd":"/x","hook_event_name":"SubagentStop","agent_id":"abc","agent_type":"code-reviewer","agent_transcript_path":"","last_assistant_message":"done\nPB-REPORT: findings=2"}`))
	if err != nil {
		t.Fatal(err)
	}
	run, err := RunFromHook(in, "/proj", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if run.Role != "code-reviewer" || run.AgentID != "abc" || run.Client != "claude-code" || run.DurationMS != 40000 || run.OutputTokens != 1000 || run.Findings == nil || *run.Findings != 2 || run.CostUSD <= 0 {
		t.Fatalf("run = %+v", run)
	}
}

func TestParseHookInputRejectsOtherEvents(t *testing.T) {
	if _, err := ParseHookInput(strings.NewReader(`{"hook_event_name":"Stop","agent_type":"x"}`)); err == nil {
		t.Fatal("accepted a Stop event")
	}
	if _, err := ParseHookInput(strings.NewReader(`{"hook_event_name":"SubagentStop"}`)); err == nil {
		t.Fatal("accepted input without agent_type")
	}
}

func TestPBSessionFromTask(t *testing.T) {
	for task, want := range map[string]string{
		"PB session_id: durger-king-couriers-20261210, risk medium": "durger-king-couriers-20261210",
		"`PB session_id`: `agent-metrics-2026-12-10`.":              "agent-metrics-2026-12-10",
		"pb session id = s1\nReview":                                "s1",
		"Review the diff":                                           "",
	} {
		if got := PBSession(task); got != want {
			t.Errorf("PBSession(%q) = %q, want %q", task, got, want)
		}
	}
}

// Without last_assistant_message the trailer comes from the transcript; the
// role's outcome is not invented, and an unpriced model gives no cost.
func TestRunFromHookFallsBackToTranscriptText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent-x.jsonl")
	body := `{"type":"user","timestamp":"2026-12-10T14:00:00Z","message":{"role":"user","content":"PB session_id: s-42\nFix the test"}}
{"type":"assistant","timestamp":"2026-12-10T14:00:30Z","message":{"id":"m1","role":"assistant","model":"some-local-model","content":[{"type":"text","text":"Fixed.\nPB-REPORT: findings=1 fixed=1 refused=0"}],"usage":{"input_tokens":10,"output_tokens":20}}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err := RunFromHook(HookInput{HookEventName: "SubagentStop", AgentID: "x", AgentType: "test-debugger", AgentTranscriptPath: path}, "/proj", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if run.Findings == nil || *run.Findings != 1 || run.Fixed == nil || *run.Fixed != 1 || run.Refused != nil || run.Outcome != "" {
		t.Fatalf("trailer: %+v", run)
	}
	if run.SessionID != "s-42" || run.CostUSD != 0 || run.OutputTokens != 20 {
		t.Fatalf("run = %+v", run)
	}
}

// A subagent resumed with a follow-up hours later: the idle gap before the new
// prompt is not working time.
func TestReadTranscriptSkipsIdleBeforeFollowUp(t *testing.T) {
	body := `{"type":"user","timestamp":"2026-12-10T10:00:00Z","message":{"role":"user","content":"Review"}}
{"type":"assistant","timestamp":"2026-12-10T10:01:00Z","message":{"id":"m1","role":"assistant","model":"claude-opus-5-5","content":[{"type":"tool_use"}],"usage":{"output_tokens":1}}}
{"type":"user","timestamp":"2026-12-10T10:01:30Z","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}
{"type":"assistant","timestamp":"2026-12-10T10:02:00Z","message":{"id":"m2","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"done"}],"usage":{"output_tokens":1}}}
{"type":"user","timestamp":"2026-12-10T22:00:00Z","message":{"role":"user","content":[{"type":"text","text":"Also check X"}]}}
{"type":"assistant","timestamp":"2026-12-10T22:00:45Z","message":{"id":"m3","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"checked"},{"type":"tool_use","name":"SubagentHandback","input":{"message":"Report\nPB-REPORT: findings=2 fixed=0 outcome=done"}}],"usage":{"output_tokens":1}}}
`
	st, err := readTranscript(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if st.Active != 2*time.Minute+45*time.Second {
		t.Fatalf("active = %s, want 2m45s", st.Active)
	}
	if tr := ParseTrailer(st.LastText); tr.Findings == nil || *tr.Findings != 2 {
		t.Fatalf("last text = %q", st.LastText)
	}
}
