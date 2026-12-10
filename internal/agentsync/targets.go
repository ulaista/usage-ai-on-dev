package agentsync

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ulaista/usage-ai-on-dev/internal/roles"
)

// Kind says how an artifact is written.
type Kind int

const (
	// KindFile is a whole file owned by Project Brain (marker line inside).
	KindFile Kind = iota
	// KindBlock is a delimited block inside a file the user owns.
	KindBlock
)

// Artifact is one thing a target wants on disk.
type Artifact struct {
	Path string
	Kind Kind
	// Content is the full file (KindFile, with the marker placeholder line) or
	// the inner block content (KindBlock).
	Content string
	// Equivalent optionally reports whether an existing unmarked file already
	// says the same thing (used to adopt hand-written files safely).
	Equivalent func(existing string) bool
}

// Target generates the role files of one AI system. To support a new AI,
// implement Target and register it in Targets.
type Target interface {
	Name() string
	// Artifacts returns the files/blocks for roles under the user's home.
	Artifacts(home string, list []roles.Role) ([]Artifact, error)
	// OwnedGlob returns the glob of files this target may generate, used to
	// report managed files whose role no longer exists.
	OwnedGlob(home string) string
	// Render returns one role in this AI's native format.
	Render(r roles.Role) (string, error)
}

// ErrNotImplemented marks a target whose adapter is still a stub.
var ErrNotImplemented = errors.New("adapter not implemented yet")

// Targets is the registry of supported AI systems.
var Targets = map[string]Target{
	"claude": Claude{},
	"codex":  Codex{},
	"kimi":   Kimi{},
}

// TargetNames returns the registered target names, sorted.
func TargetNames() []string {
	names := make([]string, 0, len(Targets))
	for n := range Targets {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// LookupTarget returns the named target.
func LookupTarget(name string) (Target, error) {
	t, ok := Targets[name]
	if !ok {
		return nil, fmt.Errorf("unknown target %q (known: %s)", name, strings.Join(TargetNames(), ", "))
	}
	return t, nil
}

// RenderRole renders one role for the named target, marker included.
func RenderRole(target string, r roles.Role) (string, error) {
	t, err := LookupTarget(target)
	if err != nil {
		return "", err
	}
	out, err := t.Render(r)
	if err != nil {
		return "", err
	}
	if strings.Contains(out, markerPlaceholder) {
		return stamp(out)
	}
	return out, nil
}

// ---------------------------------------------------------------- Claude Code

// Claude writes Claude Code subagents to ~/.claude/agents/<role>.md.
type Claude struct{}

func (Claude) Name() string { return "claude" }

func (Claude) OwnedGlob(home string) string {
	return filepath.Join(home, ".claude", "agents", "*.md")
}

var claudeModels = map[roles.Tier]string{roles.TierStrong: "opus", roles.TierMedium: "sonnet", roles.TierFast: "haiku"}

// claudeBrowserTools are the Claude desktop browser-pane tools a role with the
// browser capability gets.
var claudeBrowserTools = []string{
	"mcp__Claude_Browser__preview_start", "mcp__Claude_Browser__navigate", "mcp__Claude_Browser__computer",
	"mcp__Claude_Browser__read_page", "mcp__Claude_Browser__resize_window", "mcp__Claude_Browser__read_console_messages",
}

// ClaudeTools maps a role's capabilities and brain tools to Claude Code tools.
func ClaudeTools(r roles.Role) []string {
	var tools []string
	if r.Has(roles.CapRead) {
		tools = append(tools, "Read", "Grep", "Glob")
	}
	if r.Has(roles.CapEdit) {
		tools = append(tools, "Edit", "Write")
	}
	if r.Has(roles.CapBash) || r.Has(roles.CapDeploy) {
		tools = append(tools, "Bash")
	}
	if r.Has(roles.CapSkill) {
		tools = append(tools, "Skill")
	}
	if r.Has(roles.CapWeb) {
		tools = append(tools, "WebSearch")
	}
	for _, t := range r.BrainTools {
		tools = append(tools, "mcp__project-brain__"+t)
	}
	if r.Has(roles.CapBrowser) {
		tools = append(tools, claudeBrowserTools...)
	}
	return tools
}

func (Claude) Render(r roles.Role) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "---\nname: %s\ndescription: %s\ntools: %s\nmodel: %s\n%s\n---\n", r.Name, r.Description, strings.Join(ClaudeTools(r), ", "), claudeModels[r.Tier], markerPlaceholder)
	b.WriteString(r.Instructions)
	return b.String(), nil
}

func (c Claude) Artifacts(home string, list []roles.Role) ([]Artifact, error) {
	var out []Artifact
	for _, r := range list {
		content, err := c.Render(r)
		if err != nil {
			return nil, err
		}
		out = append(out, Artifact{
			Path:       filepath.Join(home, ".claude", "agents", r.Name+".md"),
			Kind:       KindFile,
			Content:    content,
			Equivalent: func(existing string) bool { return claudeEquivalent(existing, content) },
		})
	}
	return out, nil
}

// claudeEquivalent compares two subagent files by meaning: the same name,
// description, model and body, and the same tools in any order. Comments in
// the header (the marker) are ignored.
func claudeEquivalent(a, b string) bool {
	ha, ba, okA := splitClaude(a)
	hb, bb, okB := splitClaude(b)
	if !okA || !okB {
		return false
	}
	for _, k := range []string{"name", "description", "model"} {
		if ha[k] != hb[k] {
			return false
		}
	}
	if len(ha) != len(hb) || !sameSet(listOf(ha["tools"]), listOf(hb["tools"])) {
		return false
	}
	return strings.TrimSpace(ba) == strings.TrimSpace(bb)
}

func splitClaude(s string) (map[string]string, string, bool) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return nil, "", false
	}
	rest := s[4:]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return nil, "", false
	}
	header := map[string]string{}
	for _, line := range strings.Split(rest[:end], "\n") {
		if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, "", false
		}
		header[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return header, rest[end+5:], true
}

func listOf(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, v := range a {
		seen[v]++
	}
	for _, v := range b {
		if seen[v] == 0 {
			return false
		}
		seen[v]--
	}
	return true
}

// ----------------------------------------------------------------- Codex CLI

// Codex writes Codex custom agents to ~/.codex/agents/<role>.toml (standalone
// files with name, description and developer_instructions, picked up by
// Codex multi-agent without config.toml changes) and a managed roles block
// in ~/.codex/AGENTS.md.
type Codex struct{}

func (Codex) Name() string { return "codex" }

func (Codex) OwnedGlob(home string) string {
	return filepath.Join(home, ".codex", "agents", "*.toml")
}

// CodexEffort maps a tier to Codex model_reasoning_effort. The model itself is
// inherited from the user's Codex config.
var CodexEffort = map[roles.Tier]string{roles.TierStrong: "high", roles.TierMedium: "medium", roles.TierFast: "low"}

func (Codex) Render(r roles.Role) (string, error) {
	var b strings.Builder
	b.WriteString(markerPlaceholder + "\n")
	fmt.Fprintf(&b, "name = %s\n", tomlString(r.Name))
	fmt.Fprintf(&b, "description = %s\n", tomlString(r.Description))
	fmt.Fprintf(&b, "model_reasoning_effort = %s\n", tomlString(CodexEffort[r.Tier]))
	fmt.Fprintf(&b, "developer_instructions = %s\n", tomlMultiline(r.Instructions))
	return b.String(), nil
}

func (c Codex) Artifacts(home string, list []roles.Role) ([]Artifact, error) {
	var out []Artifact
	for _, r := range list {
		content, err := c.Render(r)
		if err != nil {
			return nil, err
		}
		out = append(out, Artifact{Path: filepath.Join(home, ".codex", "agents", r.Name+".toml"), Kind: KindFile, Content: content})
	}
	out = append(out, Artifact{Path: filepath.Join(home, ".codex", "AGENTS.md"), Kind: KindBlock, Content: codexAgentsBlock(list)})
	return out, nil
}

func codexAgentsBlock(list []roles.Role) string {
	var b strings.Builder
	b.WriteString("## Роли разработчика (Project Brain)\n\n")
	b.WriteString("Единый источник ролей — Project Brain; этот блок и `~/.codex/agents/*.toml` генерирует `brain-core agents sync --target codex`, руками их не правь.\n\n")
	b.WriteString("Роли — нативные агенты Codex multi-agent: вызывай их через `spawn_agent` с `agent_type` = имя роли. ")
	b.WriteString("Полные инструкции любой роли отдаёт MCP-инструмент `brain_role(name)`, список — `brain_roles_list`. ")
	b.WriteString("Уровень модели: strong → reasoning high, medium → medium, fast → low.\n\n")
	for _, r := range list {
		fmt.Fprintf(&b, "- `%s` (%s): %s\n", r.Name, r.Tier, r.Description)
	}
	b.WriteString(OrchestrationGuide)
	return b.String()
}

// OrchestrationGuide tells the orchestrating agent how much review a change
// needs and how to close the telemetry loop. It is part of every generated
// roles block.
const OrchestrationGuide = `
### Категория задачи S / M / L

Сначала определи категорию сам, бесплатно, до любых вызовов. ` + "`brain_route`" + ` и ` + "`brain_developer_flow`" + ` тоже возвращают её в ` + "`tier`" + ` / ` + "`tier_reason`" + `.

- **S** — опечатка, текст, стиль, одно значение; 1 файл и до ~20 строк. Делай сам, прогони тесты проекта. **Без** ` + "`brain_developer_flow`" + ` и **без** ролей.
- **M** — 2–3 файла или логика в пределах одной сессии. Контекст — ` + "`brain_context(task, role=…)`" + ` с маленьким бюджетом; роли — только по их собственным правилам.
- **L** — схема БД, миграции, публичный API, архитектура, несколько сессий, 3+ файла с логикой. Полный ` + "`brain_developer_flow`" + `, ` + "`planner`" + ` (intent и batches), затем ревью.

Чувствительная работа (авторизация, платежи, цены, безопасность, данные, деплой) — минимум M с обязательным ` + "`code-reviewer`" + `, даже если строк мало; в ответе роутера она отмечена полем ` + "`sensitive`" + `. ` + "`discovery_required`" + ` (существующий проект ещё не прошёл discovery) лишь запрещает локальный ИИ и не поднимает ни risk, ни ревью.

### Ревью по флагу review

Флаг осмыслен только **после** правки: вызови ` + "`brain_route(task, session_id)`" + ` (или передай ` + "`diff_lines`" + ` / ` + "`changed_files`" + `), и поле ` + "`review`" + ` посчитается по risk, чувствительности и размеру собственного diff сессии (правки пользователя USER_DIRTY не учитываются); причина — в ` + "`review_reason`" + `.

- ` + "`skip`" + ` — тривиальная или только документационная правка: ` + "`code-reviewer`" + ` не зови, достаточно тестов проекта.
- ` + "`light`" + ` — обычная правка: перечитай свой diff и прогони тесты; ` + "`code-reviewer`" + ` — только если сомневаешься.
- ` + "`strong`" + ` — высокий risk, чувствительная работа или пути (auth, миграции, CI, деплой-конфиги), большой diff (>300 строк или >8 файлов): ` + "`code-reviewer`" + ` обязателен.

В начале задачи diff ещё пуст: тогда ` + "`review`" + ` из ` + "`brain_developer_flow`" + ` — предварительная оценка (` + "`skip`" + ` для S, ` + "`strong`" + ` для чувствительной и высокорисковой работы, иначе ` + "`light`" + ` с причиной «ещё не решено»), а не решение о ревью.

### Телеметрия ролей

Каждая роль в конце вызывает ` + "`brain_role_report`" + ` и последней строкой пишет ` + "`PB-REPORT: findings=N fixed=N outcome=…`" + ` (в Claude Code его читает хук SubagentStop: ` + "`brain-core telemetry record --claude-hook`" + `). Принятые и отклонённые находки считает только оркестратор (ты), не сама роль. Когда решишь, что делать с находками, закрой цикл: ` + "`brain_role_report(run_id или agent_id, accepted=N, fixed=N, refused=N)`" + ` или ` + "`brain-core telemetry verdict --role <роль> --accepted N --refused N`" + `. Сводка — ` + "`brain-core telemetry --roles`" + ` или ` + "`brain_telemetry(roles=true)`" + `.

Роли вызывают ` + "`brain_context(task, role=<имя>)`" + `: контекст собирается в маленьком бюджете (` + "`role_context_tokens`" + `, по умолчанию 3500).
`

// tomlString renders a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// tomlMultiline renders text verbatim as a TOML multi-line literal string, or
// as an escaped multi-line basic string if the text contains ”' itself.
func tomlMultiline(s string) string {
	if !strings.Contains(s, "'''") && !strings.HasSuffix(s, "'") && !hasControl(s) {
		return "'''\n" + s + "'''"
	}
	var b strings.Builder
	b.WriteString("\"\"\"\n")
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n', '\t':
			b.WriteRune(r)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteString("\"\"\"")
	return b.String()
}

// ------------------------------------------------------------------- Kimi CLI

// Kimi is the extension point for Kimi CLI. It is a stub until Kimi CLI is
// installed and its agent-spec format is verified: implement Render and
// Artifacts (for example agent YAML + system prompt files under ~/.kimi)
// and the rest of sync (markers, diff, adopt/force) works unchanged.
type Kimi struct{}

func (Kimi) Name() string                 { return "kimi" }
func (Kimi) OwnedGlob(home string) string { return "" }
func (Kimi) Render(roles.Role) (string, error) {
	return "", fmt.Errorf("kimi: %w; use brain_role over MCP meanwhile", ErrNotImplemented)
}
func (Kimi) Artifacts(string, []roles.Role) ([]Artifact, error) {
	return nil, fmt.Errorf("kimi: %w; use brain_role over MCP meanwhile", ErrNotImplemented)
}

// hasControl reports characters a TOML literal string cannot hold: control
// characters other than tab and newline, DEL, and invalid UTF-8.
func hasControl(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if (r < 0x20 && r != '\t' && r != '\n') || r == 0x7f {
			return true
		}
	}
	return false
}
