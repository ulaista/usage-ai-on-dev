package agentsync

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ulaista/usage-ai-on-dev/internal/roles"
)

func builtin(t *testing.T) []roles.Role {
	t.Helper()
	list, err := roles.All()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func run(t *testing.T, opts Options) Report {
	t.Helper()
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Date(2026, 12, 9, 18, 0, 0, 0, time.UTC) }
	}
	rep, err := Run(opts)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func actions(rep Report) map[string]Action {
	out := map[string]Action{}
	for _, c := range rep.Changes {
		out[filepath.Base(c.Path)] = c.Action
	}
	return out
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSyncCreatesThenIsIdempotent(t *testing.T) {
	home := t.TempDir()
	list := builtin(t)
	rep := run(t, Options{Home: home, Targets: []string{"claude", "codex"}, Roles: list})
	for _, c := range rep.Changes {
		if c.Action != ActionCreate {
			t.Fatalf("first sync: %s %s, want create", c.Action, c.Path)
		}
	}
	if len(rep.Changes) != 2*len(list)+1 {
		t.Fatalf("got %d changes, want %d", len(rep.Changes), 2*len(list)+1)
	}
	rep = run(t, Options{Home: home, Targets: []string{"claude", "codex"}, Roles: list})
	for _, c := range rep.Changes {
		if c.Action != ActionUnchanged || c.Diff != "" {
			t.Fatalf("second sync: %s %s, want unchanged without diff", c.Action, c.Path)
		}
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	home := t.TempDir()
	rep := run(t, Options{Home: home, Targets: []string{"claude", "codex"}, Roles: builtin(t), DryRun: true})
	if len(rep.Changes) == 0 || rep.Changes[0].Diff == "" {
		t.Fatal("dry run must still report changes with diffs")
	}
	entries, _ := os.ReadDir(home)
	if len(entries) != 0 {
		t.Fatalf("dry run wrote %d entries", len(entries))
	}
}

func TestManagedFileUpdatesWhenRoleChanges(t *testing.T) {
	home := t.TempDir()
	list := builtin(t)
	run(t, Options{Home: home, Targets: []string{"claude"}, Roles: list})
	list[0].Instructions += "\nНовая строка.\n"
	rep := run(t, Options{Home: home, Targets: []string{"claude"}, Roles: list})
	if got := actions(rep)[list[0].Name+".md"]; got != ActionUpdate {
		t.Fatalf("got %s, want update", got)
	}
	if !strings.Contains(read(t, filepath.Join(home, ".claude", "agents", list[0].Name+".md")), "Новая строка.") {
		t.Fatal("update not written")
	}
}

func TestHandEditedGeneratedFileNeedsForce(t *testing.T) {
	home := t.TempDir()
	list := builtin(t)
	run(t, Options{Home: home, Targets: []string{"claude"}, Roles: list})
	path := filepath.Join(home, ".claude", "agents", "planner.md")
	edited := read(t, path) + "\nМоя ручная правка.\n"
	write(t, path, edited)
	list[0].Instructions += "x\n" // force a content change for every role
	rep := run(t, Options{Home: home, Targets: []string{"claude"}, Roles: list})
	if got := actions(rep)["planner.md"]; got != ActionSkip {
		t.Fatalf("got %s, want skip", got)
	}
	if read(t, path) != edited {
		t.Fatal("hand-edited file was modified without --force")
	}
	rep = run(t, Options{Home: home, Targets: []string{"claude"}, Roles: list, Force: true})
	if got := actions(rep)["planner.md"]; got != ActionOverwrite {
		t.Fatalf("got %s, want overwrite", got)
	}
	var backup string
	for _, c := range rep.Changes {
		if filepath.Base(c.Path) == "planner.md" {
			backup = c.Backup
		}
	}
	if backup == "" || read(t, backup) != edited {
		t.Fatal("force must keep a backup of the edited file")
	}
}

// legacyRoles are the role definitions as first released (copied 1:1 from
// the hand-written Claude subagents); later role edits make the legacy files
// differ, which sync then reports instead of adopting.
func legacyRoles(t *testing.T) []roles.Role {
	t.Helper()
	list, err := roles.LoadDir(filepath.Join("testdata", "roles-v1"))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// The hand-written Claude subagents this package replaces must be recognised
// as meaning the same as files generated from the same role text, so --adopt
// can take them over.
func TestLegacyClaudeAgentsAreEquivalentAndAdoptable(t *testing.T) {
	home := t.TempDir()
	legacy, err := filepath.Glob(filepath.Join("testdata", "claude-agents", "*.md"))
	if err != nil || len(legacy) == 0 {
		t.Fatalf("no legacy fixtures: %v", err)
	}
	for _, p := range legacy {
		write(t, filepath.Join(home, ".claude", "agents", filepath.Base(p)), read(t, p))
	}
	write(t, filepath.Join(home, ".claude", "agents", "mine.md"), "---\nname: mine\ndescription: x\n---\nuser agent\n")

	rep := run(t, Options{Home: home, Targets: []string{"claude"}, Roles: legacyRoles(t)})
	for _, c := range rep.Changes {
		if c.Action != ActionSkip || !c.Equivalent {
			t.Fatalf("%s: action %s equivalent %v, want skip+equivalent\n%s", c.Path, c.Action, c.Equivalent, c.Diff)
		}
	}
	rep = run(t, Options{Home: home, Targets: []string{"claude"}, Roles: legacyRoles(t), Adopt: true})
	for _, c := range rep.Changes {
		if c.Action != ActionAdopt || c.Backup == "" {
			t.Fatalf("%s: action %s backup %q, want adopt with backup", c.Path, c.Action, c.Backup)
		}
	}
	rep = run(t, Options{Home: home, Targets: []string{"claude"}, Roles: legacyRoles(t)})
	for _, c := range rep.Changes {
		if c.Action != ActionUnchanged {
			t.Fatalf("after adopt: %s %s, want unchanged", c.Action, c.Path)
		}
	}
	if got := read(t, filepath.Join(home, ".claude", "agents", "mine.md")); !strings.Contains(got, "user agent") {
		t.Fatal("foreign agent file was touched")
	}
}

// Edited roles no longer mean the same as the legacy hand-written files: sync
// must report them as different (needing --force) rather than adopt them.
func TestLegacyClaudeAgentsDifferFromEditedRoles(t *testing.T) {
	home := t.TempDir()
	legacy, _ := filepath.Glob(filepath.Join("testdata", "claude-agents", "*.md"))
	for _, p := range legacy {
		write(t, filepath.Join(home, ".claude", "agents", filepath.Base(p)), read(t, p))
	}
	rep := run(t, Options{Home: home, Targets: []string{"claude"}, Roles: builtin(t), Adopt: true})
	for _, c := range rep.Changes {
		if c.Action == ActionAdopt || c.Equivalent {
			t.Fatalf("%s: legacy file adopted as equivalent to an edited role", c.Path)
		}
	}
}

func TestForeignDifferentFileIsNotAdopted(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "agents", "planner.md")
	write(t, path, "---\nname: planner\ndescription: my own planner\n---\nmine\n")
	rep := run(t, Options{Home: home, Targets: []string{"claude"}, Roles: builtin(t), Adopt: true})
	if got := actions(rep)["planner.md"]; got != ActionSkip {
		t.Fatalf("got %s, want skip (adopt only takes equivalent files)", got)
	}
	if !strings.Contains(read(t, path), "my own planner") {
		t.Fatal("foreign file modified")
	}
}

func TestCodexAgentsBlockKeepsUserText(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "AGENTS.md")
	user := "# Мои правила\n\nОтвечай по-русски.\n"
	write(t, path, user)

	rep := run(t, Options{Home: home, Targets: []string{"codex"}, Roles: builtin(t)})
	if got := actions(rep)["AGENTS.md"]; got != ActionSkip {
		t.Fatalf("got %s, want skip without --adopt", got)
	}
	run(t, Options{Home: home, Targets: []string{"codex"}, Roles: builtin(t), Adopt: true})
	got := read(t, path)
	if !strings.HasPrefix(got, user) || !strings.Contains(got, blockBeginPrefix) || !strings.Contains(got, "`planner` (strong)") {
		t.Fatalf("block not appended after user text:\n%s", got)
	}

	// User text after the block survives an update byte for byte.
	write(t, path, got+"\nХвост пользователя.\n")
	list := builtin(t)
	list[0].Description = "Новое описание."
	rep = run(t, Options{Home: home, Targets: []string{"codex"}, Roles: list})
	if a := actions(rep)["AGENTS.md"]; a != ActionUpdate {
		t.Fatalf("got %s, want update", a)
	}
	got = read(t, path)
	if !strings.HasPrefix(got, user) || !strings.HasSuffix(got, "\nХвост пользователя.\n") || !strings.Contains(got, "Новое описание.") || strings.Count(got, blockEnd) != 1 {
		t.Fatalf("update broke the host file:\n%s", got)
	}
}

func TestOrphanAndUnsupportedTarget(t *testing.T) {
	home := t.TempDir()
	list := builtin(t)
	run(t, Options{Home: home, Targets: []string{"claude"}, Roles: list})
	rep := run(t, Options{Home: home, Targets: []string{"claude", "kimi"}, Roles: list[1:]})
	if got := actions(rep)[list[0].Name+".md"]; got != ActionOrphan {
		t.Fatalf("got %s, want orphan", got)
	}
	var kimi bool
	for _, c := range rep.Changes {
		if c.Target == "kimi" && c.Action == ActionError && strings.Contains(c.Reason, "not implemented") {
			kimi = true
		}
	}
	if !kimi {
		t.Fatal("kimi must be reported as not implemented, not fail the run")
	}
	if _, err := Run(Options{Home: home, Targets: []string{"nope"}, Roles: list}); err == nil {
		t.Fatal("unknown target must fail")
	}
}

func TestMarkerStampAndState(t *testing.T) {
	out, err := stamp("a\n" + markerPlaceholder + "\nb\n")
	if err != nil {
		t.Fatal(err)
	}
	if managed, clean := fileState(out); !managed || !clean {
		t.Fatalf("stamped file: managed=%v clean=%v", managed, clean)
	}
	if managed, clean := fileState(out + "c\n"); !managed || clean {
		t.Fatalf("edited file: managed=%v clean=%v", managed, clean)
	}
	if managed, _ := fileState("a\nb\n"); managed {
		t.Fatal("unmarked file reported as managed")
	}
}

func TestClaudeRender(t *testing.T) {
	r, err := roles.Find(builtin(t), "designer")
	if err != nil {
		t.Fatal(err)
	}
	out, err := RenderRole("claude", r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: designer\n", "model: sonnet\n", "tools: Read, Grep, Glob, Edit, Write, Bash, Skill, WebSearch, mcp__project-brain__brain_context,", "mcp__Claude_Browser__preview_start", "\n" + MarkerPrefix} {
		if !strings.Contains(out, want) {
			t.Fatalf("claude render missing %q:\n%s", want, out)
		}
	}
	if !strings.HasSuffix(out, r.Instructions) {
		t.Fatal("instructions must be copied verbatim")
	}
}

func TestCodexRenderIsValidTomlShape(t *testing.T) {
	r, err := roles.Find(builtin(t), "planner")
	if err != nil {
		t.Fatal(err)
	}
	out, err := RenderRole("codex", r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name = \"planner\"\n", "model_reasoning_effort = \"high\"\n", "developer_instructions = '''\n" + r.Instructions + "'''\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("codex render missing %q:\n%s", want, out)
		}
	}
	if got := tomlString("a\"b\\c\nd"); got != `"a\"b\\c\nd"` {
		t.Fatalf("tomlString: %s", got)
	}
	if got := tomlMultiline("x ''' y\n"); !strings.HasPrefix(got, `"""`) {
		t.Fatalf("text with ''' must fall back to a basic string: %s", got)
	}
}

// A generated file reached through a symlink (dotfiles managers) is updated
// in its real location and the link survives.
func TestSymlinkIsFollowed(t *testing.T) {
	home := t.TempDir()
	dotfiles := t.TempDir()
	list := builtin(t)
	run(t, Options{Home: home, Targets: []string{"claude"}, Roles: list})
	link := filepath.Join(home, ".claude", "agents", "planner.md")
	real := filepath.Join(dotfiles, "planner.md")
	write(t, real, read(t, link))
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	p, _ := roles.Find(list, "planner")
	for i := range list {
		if list[i].Name == "planner" {
			list[i].Instructions = p.Instructions + "Ещё строка.\n"
		}
	}
	rep := run(t, Options{Home: home, Targets: []string{"claude"}, Roles: list})
	if got := actions(rep)["planner.md"]; got != ActionUpdate {
		t.Fatalf("got %s, want update", got)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced by a regular file")
	}
	if !strings.Contains(read(t, real), "Ещё строка.") {
		t.Fatal("symlink target not updated")
	}
}

// Unpaired or duplicated block markers are never repaired automatically, not
// even with --force, so no user text between stray markers can be lost.
func TestBrokenBlockIsNeverTouched(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "AGENTS.md")
	run(t, Options{Home: home, Targets: []string{"codex"}, Roles: builtin(t)})
	full := read(t, path)
	broken := strings.Replace(full, blockEnd, "", 1) + "\n## Моя секция\n\nважный текст\n"
	write(t, path, broken)
	for _, opts := range []Options{{}, {Adopt: true}, {Force: true}} {
		opts.Home, opts.Targets, opts.Roles = home, []string{"codex"}, builtin(t)
		rep := run(t, opts)
		if got := actions(rep)["AGENTS.md"]; got != ActionSkip {
			t.Fatalf("adopt=%v force=%v: got %s, want skip", opts.Adopt, opts.Force, got)
		}
		if read(t, path) != broken {
			t.Fatal("broken host file was modified")
		}
	}
	// Two blocks are broken too.
	write(t, path, full+"\n"+full)
	if got := actions(run(t, Options{Home: home, Targets: []string{"codex"}, Roles: builtin(t), Force: true}))["AGENTS.md"]; got != ActionSkip {
		t.Fatalf("duplicated block: got %s, want skip", got)
	}
}

func TestBackupNeverOverwritesBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.md")
	write(t, path, "one")
	b1, err := backupFile(path, "X")
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, "two")
	b2, err := backupFile(path, "X")
	if err != nil {
		t.Fatal(err)
	}
	if b1 == b2 || read(t, b1) != "one" || read(t, b2) != "two" {
		t.Fatalf("backups collided: %s %s", b1, b2)
	}
}

func TestTomlMultilineEscapesControlCharacters(t *testing.T) {
	for _, s := range []string{"a\x1bb\n", "a\x0cb\n", "a\x7f\n", "a\xffb\n"} {
		if got := tomlMultiline(s); !strings.HasPrefix(got, `"""`) || strings.ContainsAny(got, "\x1b\x0c\x7f") {
			t.Errorf("%q: %q must use the escaped form", s, got)
		}
	}
	if got := tomlMultiline("обычный текст\tс табом\n"); !strings.HasPrefix(got, "'''") {
		t.Errorf("plain text should stay a literal string: %q", got)
	}
}

func TestDanglingSymlinkIsSkippedAndBadTargetPlansNothing(t *testing.T) {
	home := t.TempDir()
	link := filepath.Join(home, ".claude", "agents", "planner.md")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing.md"), link); err != nil {
		t.Fatal(err)
	}
	rep := run(t, Options{Home: home, Targets: []string{"claude"}, Roles: builtin(t)})
	if got := actions(rep)["planner.md"]; got != ActionSkip {
		t.Fatalf("got %s, want skip for a dangling symlink", got)
	}
	if got := actions(rep)["designer.md"]; got != ActionCreate {
		t.Fatalf("other roles must still be written, got %s", got)
	}
	rep, err := Run(Options{Home: t.TempDir(), Targets: []string{"claude", "bogus"}, Roles: builtin(t)})
	if err == nil || len(rep.Changes) != 0 {
		t.Fatalf("unknown target must fail before planning anything: %v %d", err, len(rep.Changes))
	}
}
