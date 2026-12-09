// Package agentsync generates per-AI agent files (Claude Code subagents,
// Codex custom agents, ...) from the neutral roles in internal/roles. It only
// ever rewrites files or blocks it generated itself (marked with
// MarkerPrefix); everything else is reported and left alone unless the user
// passes --adopt or --force.
package agentsync

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ulaista/usage-ai-on-dev/internal/roles"
	"github.com/ulaista/usage-ai-on-dev/internal/textdiff"
)

// Action is what sync does (or would do) with one path.
type Action string

const (
	ActionCreate    Action = "create"    // file or block is missing
	ActionUpdate    Action = "update"    // managed and untouched, content changed
	ActionUnchanged Action = "unchanged" // managed and already up to date
	ActionAdopt     Action = "adopt"     // unmarked file taken over (--adopt)
	ActionOverwrite Action = "overwrite" // edited/foreign file replaced (--force)
	ActionSkip      Action = "skip"      // not ours: left alone
	ActionOrphan    Action = "orphan"    // managed file whose role no longer exists (left alone)
	ActionError     Action = "error"     // target could not be planned
)

// Options configures a sync run.
type Options struct {
	Home    string
	Targets []string
	Roles   []roles.Role
	DryRun  bool
	// Adopt takes over unmarked files that already mean the same as the
	// generated ones, and appends managed blocks to existing host files.
	Adopt bool
	// Force overwrites files and blocks that are hand-edited or foreign.
	Force bool
	Now   func() time.Time
}

// Change describes one path.
type Change struct {
	Target string `json:"target"`
	Path   string `json:"path"`
	Action Action `json:"action"`
	// Equivalent is set for unmarked files that already mean the same as the
	// generated content.
	Equivalent bool   `json:"equivalent,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Backup     string `json:"backup,omitempty"`
	Diff       string `json:"diff,omitempty"`
}

// Writes reports whether the change modifies the disk.
func (c Change) Writes() bool {
	switch c.Action {
	case ActionCreate, ActionUpdate, ActionAdopt, ActionOverwrite:
		return true
	}
	return false
}

// Report is the result of a sync run.
type Report struct {
	DryRun  bool     `json:"dry_run"`
	Changes []Change `json:"changes"`
}

// Run plans every target and, unless DryRun, applies the plan.
func Run(opts Options) (Report, error) {
	if opts.Home == "" {
		return Report{}, fmt.Errorf("home directory is required")
	}
	if len(opts.Roles) == 0 {
		return Report{}, fmt.Errorf("no roles to sync")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	for _, name := range opts.Targets {
		if _, err := LookupTarget(name); err != nil {
			return Report{DryRun: opts.DryRun}, err
		}
	}
	rep := Report{DryRun: opts.DryRun}
	// Phase 1: plan every target before touching the disk, so a planning
	// error (unknown target, unreadable file) never leaves a half-done sync.
	var contents []string
	for _, name := range opts.Targets {
		t, err := LookupTarget(name)
		if err != nil {
			return rep, err
		}
		arts, err := t.Artifacts(opts.Home, opts.Roles)
		if err != nil {
			if errors.Is(err, ErrNotImplemented) {
				rep.Changes = append(rep.Changes, Change{Target: name, Action: ActionError, Reason: err.Error()})
				contents = append(contents, "")
				continue
			}
			return Report{DryRun: opts.DryRun}, err
		}
		planned := map[string]bool{}
		for _, a := range arts {
			planned[a.Path] = true
			ch, newContent, err := plan(name, a, opts)
			if err != nil {
				return Report{DryRun: opts.DryRun}, err // nothing written yet
			}
			rep.Changes = append(rep.Changes, ch)
			contents = append(contents, newContent)
		}
		for _, o := range findOrphans(name, t.OwnedGlob(opts.Home), planned) {
			rep.Changes = append(rep.Changes, o)
			contents = append(contents, "")
		}
	}
	if opts.DryRun {
		return rep, nil
	}
	// Phase 2: write. On failure the report still lists what was written and
	// where its backups are; the failed change is marked as an error.
	stampTime := opts.Now().UTC().Format("20060102T150405Z")
	for i := range rep.Changes {
		ch := &rep.Changes[i]
		if !ch.Writes() {
			continue
		}
		if ch.Action == ActionAdopt || ch.Action == ActionOverwrite {
			backup, err := backupFile(ch.Path, stampTime)
			if err != nil {
				return rep, failAt(rep, i, err)
			}
			ch.Backup = backup
		}
		if err := writeAtomic(ch.Path, contents[i]); err != nil {
			return rep, failAt(rep, i, err)
		}
	}
	return rep, nil
}

// failAt marks change i as failed and every later write as not done.
func failAt(rep Report, i int, err error) error {
	failed := rep.Changes[i].Path
	rep.Changes[i].Action, rep.Changes[i].Reason = ActionError, err.Error()
	for j := i + 1; j < len(rep.Changes); j++ {
		if rep.Changes[j].Writes() {
			rep.Changes[j].Reason = "not written: sync stopped at an earlier error"
			rep.Changes[j].Action = ActionError
		}
	}
	return fmt.Errorf("writing %s: %w (earlier changes in the report were written)", failed, err)
}

// plan decides the action for one artifact and returns the content to write.
func plan(target string, a Artifact, opts Options) (Change, string, error) {
	ch := Change{Target: target, Path: a.Path}
	data, err := os.ReadFile(a.Path)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return ch, "", err
	}
	if !exists {
		if info, lerr := os.Lstat(a.Path); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			ch.Action, ch.Reason = ActionSkip, "dangling symlink; fix or remove it by hand, then rerun"
			return ch, "", nil
		}
	}
	old := string(data)

	var want string
	switch a.Kind {
	case KindFile:
		if want, err = stamp(a.Content); err != nil {
			return ch, "", fmt.Errorf("%s: %w", a.Path, err)
		}
		switch managed, clean := fileState(old); {
		case !exists:
			ch.Action = ActionCreate
		case old == want:
			ch.Action = ActionUnchanged
		case managed && clean:
			ch.Action = ActionUpdate
		case managed:
			ch.Action, ch.Reason = decide(opts.Force, false, "generated file was edited by hand; rerun with --force to overwrite it (a backup is kept)")
		default:
			ch.Equivalent = a.Equivalent != nil && a.Equivalent(old)
			if ch.Equivalent {
				ch.Action, ch.Reason = decide(opts.Force, opts.Adopt, "not generated by project-brain, but means the same; rerun with --adopt to take it over (a backup is kept)")
			} else {
				ch.Action, ch.Reason = decide(opts.Force, false, "not generated by project-brain and differs; rerun with --force to replace it (a backup is kept)")
			}
		}
	case KindBlock:
		block := renderBlock(a.Content)
		_, _, state := findBlock(old)
		if state == blockBroken {
			ch.Action = ActionSkip
			ch.Reason = "project-brain block markers are broken (missing, duplicated or unpaired BEGIN/END); fix the file by hand, then rerun"
			return ch, old, nil
		}
		want = spliceBlock(old, block)
		switch {
		case !exists:
			ch.Action = ActionCreate
		case old == want:
			ch.Action = ActionUnchanged
		case state == blockClean:
			ch.Action = ActionUpdate
		case state == blockEdited:
			ch.Action, ch.Reason = decide(opts.Force, false, "generated block was edited by hand; rerun with --force to overwrite it (a backup is kept)")
		default:
			ch.Action, ch.Reason = decide(opts.Force, opts.Adopt, "file has no project-brain block; rerun with --adopt to append one (the rest of the file is kept, a backup is made)")
		}
	}
	if ch.Action != ActionUnchanged {
		ch.Diff = textdiff.Unified(displayPath(a.Path, exists), a.Path, data, []byte(want), 3)
	}
	return ch, want, nil
}

func decide(force, adopt bool, reason string) (Action, string) {
	switch {
	case force:
		return ActionOverwrite, ""
	case adopt:
		return ActionAdopt, ""
	}
	return ActionSkip, reason
}

func displayPath(path string, exists bool) string {
	if !exists {
		return "/dev/null"
	}
	return path
}

// findOrphans reports managed files in the target's directory whose role no
// longer exists. Unreadable entries are ignored: orphans are informational.
func findOrphans(target, glob string, planned map[string]bool) []Change {
	if glob == "" {
		return nil
	}
	paths, _ := filepath.Glob(glob)
	sort.Strings(paths)
	var out []Change
	for _, p := range paths {
		if planned[p] {
			continue
		}
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if managed, _ := fileState(string(data)); managed {
			out = append(out, Change{Target: target, Path: p, Action: ActionOrphan, Reason: "generated by project-brain, but its role no longer exists; delete it by hand if it is not needed"})
		}
	}
	return out
}

// writeAtomic replaces path through a synced temp file and a rename. A
// symlink (dotfiles managers) is followed: its target is updated and the
// link itself is kept.
func writeAtomic(path, content string) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if !os.IsNotExist(err) {
		return err
	} else if _, lerr := os.Lstat(path); lerr == nil {
		return fmt.Errorf("%s is a dangling symlink; fix it by hand", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// backupFile copies path next to itself as <path>.bak-project-brain-<stamp>
// and never overwrites an existing backup.
func backupFile(path, stamp string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	base := path + ".bak-project-brain-" + stamp
	for n := 0; n < 100; n++ {
		name := base
		if n > 0 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			return "", err
		}
		return name, f.Close()
	}
	return "", fmt.Errorf("too many backups named %s*", base)
}

// Render prints the report. With diffs, every change that would modify a
// file (and every skipped one) is followed by its unified diff.
func (r Report) Render(w io.Writer, diffs bool) {
	counts := map[Action]int{}
	for _, c := range r.Changes {
		counts[c.Action]++
		line := fmt.Sprintf("%-9s %-6s %s", c.Action, c.Target, c.Path)
		if c.Path == "" {
			line = fmt.Sprintf("%-9s %-6s", c.Action, c.Target)
		}
		if c.Equivalent {
			line += "  [same meaning as generated]"
		}
		if c.Backup != "" {
			line += "  (backup: " + c.Backup + ")"
		}
		fmt.Fprintln(w, line)
		if c.Reason != "" {
			fmt.Fprintln(w, "          "+c.Reason)
		}
		if diffs && c.Diff != "" {
			fmt.Fprintln(w, strings.TrimRight(c.Diff, "\n"))
		}
	}
	var parts []string
	for _, a := range []Action{ActionCreate, ActionUpdate, ActionAdopt, ActionOverwrite, ActionUnchanged, ActionSkip, ActionOrphan, ActionError} {
		if counts[a] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[a], a))
		}
	}
	prefix := "sync:"
	if r.DryRun {
		prefix = "dry run (nothing written):"
	}
	fmt.Fprintln(w, prefix, strings.Join(parts, ", "))
}
