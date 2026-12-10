// Package roles holds the developer-agent roles (planner, designer,
// test-debugger, code-reviewer, deployer) in an AI-neutral format. Project
// Brain is the single source of these roles: per-AI files (Claude subagents,
// Codex custom agents, ...) are generated from them by internal/agentsync, and
// MCP clients read them through brain_role / brain_roles_list.
package roles

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// Tier is the model weight a role needs. Each AI maps it to its own models.
type Tier string

const (
	TierStrong Tier = "strong"
	TierMedium Tier = "medium"
	TierFast   Tier = "fast"
)

// Capability is a neutral permission a role needs. Each AI maps it to its own
// tools or sandbox settings.
type Capability string

const (
	CapRead    Capability = "read"    // read and search files
	CapEdit    Capability = "edit"    // create and modify files
	CapBash    Capability = "bash"    // run shell commands
	CapDeploy  Capability = "deploy"  // run the project's deploy command (implies bash)
	CapWeb     Capability = "web"     // search the web
	CapBrowser Capability = "browser" // drive a browser preview
	CapSkill   Capability = "skill"   // invoke installed skills
)

var knownTiers = map[Tier]bool{TierStrong: true, TierMedium: true, TierFast: true}

var knownCapabilities = map[Capability]bool{CapRead: true, CapEdit: true, CapBash: true, CapDeploy: true, CapWeb: true, CapBrowser: true, CapSkill: true}

// KnownBrainTools lists every Project Brain MCP tool a role may reference.
var KnownBrainTools = map[string]bool{
	"brain_status": true, "brain_economy": true, "brain_project_detect": true, "brain_project_begin": true,
	"brain_project_impact": true, "brain_developer_flow": true, "brain_developer_run": true, "brain_route": true,
	"brain_context": true, "brain_context_delta": true, "brain_repo_map": true, "brain_intent_create": true,
	"brain_intent_list": true, "brain_batch_create": true, "brain_telemetry": true, "brain_find_symbol": true,
	"brain_find_references": true, "brain_role": true, "brain_roles_list": true, "brain_role_report": true,
}

// Role is one developer-agent role.
type Role struct {
	// Name is the role id, also the generated file name.
	Name string `json:"name"`
	// Description says when to call the role; AIs use it to pick a role.
	Description string `json:"description"`
	// Tier is the model weight: strong, medium or fast.
	Tier Tier `json:"tier"`
	// Capabilities are the neutral permissions the role needs.
	Capabilities []Capability `json:"capabilities"`
	// BrainTools are the Project Brain MCP tools the role uses.
	BrainTools []string `json:"brain_tools"`
	// Instructions is the role prompt (Markdown), copied verbatim to every AI.
	Instructions string `json:"instructions"`
}

// Has reports whether the role declares capability c.
func (r Role) Has(c Capability) bool {
	for _, have := range r.Capabilities {
		if have == c {
			return true
		}
	}
	return false
}

//go:embed defs/*.md
var embedded embed.FS

// All returns the built-in roles, sorted by name.
func All() ([]Role, error) {
	sub, err := fs.Sub(embedded, "defs")
	if err != nil {
		return nil, err
	}
	return load(sub)
}

// LoadDir reads roles from a directory of <name>.md files instead of the
// built-in set (for users who keep their own role definitions).
func LoadDir(dir string) ([]Role, error) {
	return load(os.DirFS(dir))
}

// Load returns roles from dir, or the built-in roles when dir is empty.
func Load(dir string) ([]Role, error) {
	if dir == "" {
		return All()
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return LoadDir(abs)
}

// EnvDir names the environment variable that points brain-core (CLI and MCP)
// at a custom role directory instead of the built-in roles.
const EnvDir = "BRAIN_ROLES_DIR"

// FromEnv returns the roles from $BRAIN_ROLES_DIR, or the built-in roles.
func FromEnv() ([]Role, error) {
	return Load(os.Getenv(EnvDir))
}

func load(fsys fs.FS) ([]Role, error) {
	names, err := fs.Glob(fsys, "*.md")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no role definitions (*.md) found")
	}
	var out []Role
	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		role, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if want := strings.TrimSuffix(path.Base(name), ".md"); role.Name != want {
			return nil, fmt.Errorf("%s: name %q must match the file name %q", name, role.Name, want)
		}
		out = append(out, role)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Find returns the role called name from list.
func Find(list []Role, name string) (Role, error) {
	for _, r := range list {
		if r.Name == name {
			return r, nil
		}
	}
	names := make([]string, 0, len(list))
	for _, r := range list {
		names = append(names, r.Name)
	}
	return Role{}, fmt.Errorf("unknown role %q (known: %s)", name, strings.Join(names, ", "))
}

// Parse reads one role definition: a "---" delimited header of flat
// "key: value" lines (lists are comma separated) followed by the Markdown
// instructions. Unknown keys are rejected so typos never pass silently.
func Parse(data []byte) (Role, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return Role{}, fmt.Errorf("missing --- header")
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return Role{}, fmt.Errorf("unterminated --- header")
	}
	header, body := rest[:end], rest[end+len("\n---\n"):]
	var r Role
	seen := map[string]bool{}
	for i, line := range strings.Split(header, "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return Role{}, fmt.Errorf("header line %d: expected key: value", i+1)
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if seen[key] {
			return Role{}, fmt.Errorf("header: duplicate key %q", key)
		}
		seen[key] = true
		switch key {
		case "name":
			r.Name = value
		case "description":
			r.Description = value
		case "tier":
			r.Tier = Tier(value)
		case "capabilities":
			for _, v := range splitList(value) {
				r.Capabilities = append(r.Capabilities, Capability(v))
			}
		case "brain_tools":
			r.BrainTools = splitList(value)
		default:
			return Role{}, fmt.Errorf("header: unknown key %q", key)
		}
	}
	r.Instructions = body
	return r, r.Validate()
}

// Validate checks that every field is present and known.
func (r Role) Validate() error {
	switch {
	case r.Name == "":
		return fmt.Errorf("name is required")
	case strings.ContainsAny(r.Name, " /\\.") || r.Name != strings.ToLower(r.Name):
		return fmt.Errorf("name %q must be lower-case without spaces, dots or slashes", r.Name)
	case r.Description == "":
		return fmt.Errorf("%s: description is required", r.Name)
	case !knownTiers[r.Tier]:
		return fmt.Errorf("%s: tier %q must be strong, medium or fast", r.Name, r.Tier)
	case len(r.Capabilities) == 0:
		return fmt.Errorf("%s: at least one capability is required", r.Name)
	case strings.TrimSpace(r.Instructions) == "":
		return fmt.Errorf("%s: instructions are required", r.Name)
	case !utf8.ValidString(r.Description) || !utf8.ValidString(r.Instructions):
		return fmt.Errorf("%s: description and instructions must be valid UTF-8", r.Name)
	}
	// Generated files embed the description in comment blocks and carry
	// marker lines; role text must not be able to fake or close them.
	for _, bad := range []string{"<!--", "-->", "generated by project-brain"} {
		if strings.Contains(r.Description, bad) {
			return fmt.Errorf("%s: description must not contain %q", r.Name, bad)
		}
	}
	for _, c := range r.Description + r.Instructions {
		if (c < 0x20 && c != '\t' && c != '\n') || c == 0x7f {
			return fmt.Errorf("%s: description and instructions must not contain control characters (found %U)", r.Name, c)
		}
	}
	for _, c := range r.Capabilities {
		if !knownCapabilities[c] {
			return fmt.Errorf("%s: unknown capability %q", r.Name, c)
		}
	}
	for _, t := range r.BrainTools {
		if !KnownBrainTools[t] {
			return fmt.Errorf("%s: unknown Project Brain tool %q", r.Name, t)
		}
	}
	return nil
}

// Render writes the role back in the neutral definition format.
func (r Role) Render() []byte {
	var b bytes.Buffer
	caps := make([]string, len(r.Capabilities))
	for i, c := range r.Capabilities {
		caps[i] = string(c)
	}
	fmt.Fprintf(&b, "---\nname: %s\ndescription: %s\ntier: %s\ncapabilities: %s\nbrain_tools: %s\n---\n", r.Name, r.Description, r.Tier, strings.Join(caps, ", "), strings.Join(r.BrainTools, ", "))
	b.WriteString(r.Instructions)
	return b.Bytes()
}

func splitList(value string) []string {
	var out []string
	for _, v := range strings.Split(value, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
