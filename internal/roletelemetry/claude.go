// Package roletelemetry turns developer-agent role runs into Project Brain
// telemetry: it reads Claude Code SubagentStop hook input and subagent
// transcripts (duration, tokens, model, cost) and the PB-REPORT trailer roles
// end their reports with (findings, fixed, refused).
package roletelemetry

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ulaista/usage-ai-on-dev/internal/domain"
)

// HookInput is the JSON Claude Code sends to a SubagentStop hook on stdin.
type HookInput struct {
	SessionID            string `json:"session_id"`
	TranscriptPath       string `json:"transcript_path"`
	Cwd                  string `json:"cwd"`
	HookEventName        string `json:"hook_event_name"`
	AgentID              string `json:"agent_id"`
	AgentType            string `json:"agent_type"`
	AgentTranscriptPath  string `json:"agent_transcript_path"`
	LastAssistantMessage string `json:"last_assistant_message"`
}

// ParseHookInput decodes SubagentStop hook input.
func ParseHookInput(r io.Reader) (HookInput, error) {
	var in HookInput
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return in, fmt.Errorf("decode hook input: %w", err)
	}
	if in.HookEventName != "" && in.HookEventName != "SubagentStop" {
		return in, fmt.Errorf("unsupported hook event %q (want SubagentStop)", in.HookEventName)
	}
	if strings.TrimSpace(in.AgentType) == "" {
		return in, fmt.Errorf("hook input has no agent_type")
	}
	return in, nil
}

// SubagentTranscript returns the subagent's own transcript path: the one the
// hook gave, or <session transcript without .jsonl>/subagents/agent-<id>.jsonl.
func (h HookInput) SubagentTranscript() string {
	if h.AgentTranscriptPath != "" {
		return h.AgentTranscriptPath
	}
	if h.TranscriptPath == "" || h.AgentID == "" {
		return ""
	}
	dir := strings.TrimSuffix(h.TranscriptPath, filepath.Ext(h.TranscriptPath))
	return filepath.Join(dir, "subagents", "agent-"+h.AgentID+".jsonl")
}

// TranscriptStats is what a subagent transcript tells about its run.
type TranscriptStats struct {
	Usage     Usage
	CostUSD   float64
	Priced    bool
	StartedAt time.Time
	EndedAt   time.Time
	// Active is the working time: wall time minus the idle gaps before each
	// new user prompt (a subagent resumed with a follow-up hours later).
	Active time.Duration
	Task   string
	// LastText is the last assistant text block: the role's final answer.
	LastText string
}

type transcriptLine struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Message   json.RawMessage `json:"message"`
}

type transcriptMessage struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
	Usage   *struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		CacheCreation            *struct {
			Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
			Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation"`
	} `json:"usage"`
}

// ReadTranscript sums the usage of a Claude Code subagent transcript (JSONL).
// Claude Code writes one line per content block, each repeating the message's
// usage, so usage is counted once per message id.
func ReadTranscript(path string) (TranscriptStats, error) {
	f, err := os.Open(path)
	if err != nil {
		return TranscriptStats{}, err
	}
	defer f.Close()
	return readTranscript(f)
}

func readTranscript(r io.Reader) (TranscriptStats, error) {
	var st TranscriptStats
	type msgUsage struct {
		model string
		u     Usage
	}
	byID := map[string]msgUsage{}
	var order []string
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 1<<20), 64<<20)
	anon := 0
	var prev time.Time
	for scanner.Scan() {
		var line transcriptLine
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		var msg transcriptMessage
		hasMsg := len(line.Message) > 0 && json.Unmarshal(line.Message, &msg) == nil
		if t, err := time.Parse(time.RFC3339Nano, line.Timestamp); err == nil {
			if st.StartedAt.IsZero() || t.Before(st.StartedAt) {
				st.StartedAt = t
			}
			if t.After(st.EndedAt) {
				st.EndedAt = t
			}
			if !prev.IsZero() && t.After(prev) && !(hasMsg && line.Type == "user" && isPrompt(msg.Content)) {
				st.Active += t.Sub(prev)
			}
			if t.After(prev) {
				prev = t
			}
		}
		if !hasMsg {
			continue
		}
		if line.Type == "user" && st.Task == "" {
			var text string
			if json.Unmarshal(msg.Content, &text) == nil {
				st.Task = text
			}
		}
		if line.Type == "assistant" {
			var blocks []struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Name  string `json:"name"`
				Input struct {
					Message string `json:"message"`
				} `json:"input"`
			}
			if json.Unmarshal(msg.Content, &blocks) == nil {
				for _, b := range blocks {
					switch {
					case b.Type == "text" && strings.TrimSpace(b.Text) != "":
						st.LastText = b.Text
					case b.Type == "tool_use" && b.Name == "SubagentHandback" && strings.TrimSpace(b.Input.Message) != "":
						// Background subagents in the Claude desktop app hand
						// their final report back through this tool.
						st.LastText = b.Input.Message
					}
				}
			}
		}
		if line.Type != "assistant" || msg.Usage == nil {
			continue
		}
		u := Usage{Model: msg.Model, Input: msg.Usage.InputTokens, Output: msg.Usage.OutputTokens, CacheRead: msg.Usage.CacheReadInputTokens}
		if c := msg.Usage.CacheCreation; c != nil && c.Ephemeral5m+c.Ephemeral1h > 0 {
			u.CacheWrite5m, u.CacheWrite1h = c.Ephemeral5m, c.Ephemeral1h
		} else {
			u.CacheWrite5m = msg.Usage.CacheCreationInputTokens
		}
		id := msg.ID
		if id == "" {
			anon++
			id = "anon-" + strconv.Itoa(anon)
		}
		if _, seen := byID[id]; !seen {
			order = append(order, id)
		}
		byID[id] = msgUsage{model: msg.Model, u: u}
	}
	if err := scanner.Err(); err != nil {
		return st, err
	}
	st.Priced = len(order) > 0
	for _, id := range order {
		m := byID[id]
		st.Usage.Messages++
		st.Usage.Input += m.u.Input
		st.Usage.Output += m.u.Output
		st.Usage.CacheRead += m.u.CacheRead
		st.Usage.CacheWrite5m += m.u.CacheWrite5m
		st.Usage.CacheWrite1h += m.u.CacheWrite1h
		if m.model != "" && m.model != "<synthetic>" {
			st.Usage.Model = m.model
		}
		if cost, ok := Cost(m.model, m.u); ok {
			st.CostUSD += cost
		} else if m.u.Input+m.u.Output+m.u.CacheRead+m.u.CacheWrite5m+m.u.CacheWrite1h > 0 {
			st.Usage.UnpricedModels++
			st.Priced = false
		}
	}
	if !st.Priced {
		// A partial sum would look like the full cost: report none.
		st.CostUSD = 0
	}
	return st, nil
}

// isPrompt reports whether user content is a new prompt (text) rather than a
// tool result.
func isPrompt(content json.RawMessage) bool {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return true
	}
	var blocks []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return false
	}
	for _, b := range blocks {
		if b.Type == "tool_result" {
			return false
		}
	}
	return len(blocks) > 0
}

// Trailer is the machine-readable last line of a role report:
//
//	PB-REPORT: findings=3 fixed=0 refused=0 outcome=done
type Trailer struct {
	Findings *int
	Accepted *int
	Fixed    *int
	Refused  *int
	Outcome  string
	Found    bool
}

var trailerRE = regexp.MustCompile(`(?m)^\W*PB-REPORT:\s*(.+)$`)
var trailerFieldRE = regexp.MustCompile(`([a-z_]+)\s*=\s*([A-Za-z0-9_-]+)`)

// ParseTrailer reads the last PB-REPORT line of text, if any.
func ParseTrailer(text string) Trailer {
	matches := trailerRE.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return Trailer{}
	}
	t := Trailer{Found: true}
	for _, f := range trailerFieldRE.FindAllStringSubmatch(matches[len(matches)-1][1], -1) {
		key, value := f[1], f[2]
		if key == "outcome" {
			t.Outcome = value
			continue
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			continue
		}
		switch key {
		case "findings":
			t.Findings = &n
		case "accepted":
			t.Accepted = &n
		case "fixed":
			t.Fixed = &n
		case "refused":
			t.Refused = &n
		}
	}
	return t
}

var pbSessionRE = regexp.MustCompile("(?i)PB[ _-]?session[ _-]?id[`\"'*]*\\s*[:=]\\s*[`\"'*]*([A-Za-z0-9._:-]+)")

// PBSession finds the Project Brain session id an orchestrator passed in a
// role's task ("PB session_id: <id>"), or "".
func PBSession(task string) string {
	if m := pbSessionRE.FindStringSubmatch(task); m != nil {
		return strings.TrimRight(m[1], ".:")
	}
	return ""
}

// RunFromHook builds a role run from SubagentStop input and the subagent's
// transcript. A missing or unreadable transcript still yields a run (role,
// agent id, trailer counters); err reports why usage is absent.
//
// SessionID is the PB session_id found in the task, so the run can merge with
// the role's own brain_role_report; the Claude session id is not stored. The
// trailer gives findings, fixed and outcome only: accepted/refused are the
// orchestrator's verdict. Outcome stays empty without a trailer, so it does not
// overwrite what the role reported (a new run defaults to "done" in the store).
func RunFromHook(in HookInput, project string, now time.Time) (domain.RoleRun, error) {
	run := domain.RoleRun{
		Role:      in.AgentType,
		Client:    "claude-code",
		Project:   project,
		AgentID:   in.AgentID,
		Source:    "hook",
		CreatedAt: now,
	}
	applyTrailer := func(text string) {
		trailer := ParseTrailer(text)
		run.Findings, run.Fixed, run.Outcome = trailer.Findings, trailer.Fixed, trailer.Outcome
	}
	applyTrailer(in.LastAssistantMessage)
	path := in.SubagentTranscript()
	if path == "" {
		return run, fmt.Errorf("no subagent transcript path in hook input")
	}
	st, err := ReadTranscript(path)
	if err != nil {
		return run, err
	}
	if strings.TrimSpace(in.LastAssistantMessage) == "" {
		applyTrailer(st.LastText)
	}
	run.SessionID = PBSession(st.Task)
	run.Model = st.Usage.Model
	run.InputTokens = st.Usage.Input
	run.OutputTokens = st.Usage.Output
	run.CacheReadTokens = st.Usage.CacheRead
	run.CacheWriteTokens = st.Usage.CacheWrite()
	run.CostUSD = st.CostUSD
	run.Task = truncate(st.Task, 300)
	if !st.StartedAt.IsZero() {
		run.StartedAt = st.StartedAt
		run.DurationMS = st.Active.Milliseconds()
	}
	return run, nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
