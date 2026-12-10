package gitctx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type Snapshot struct {
	StateID       string   `json:"state_id"`
	ChangedFiles  []string `json:"changed_files"`
	Diff          string   `json:"diff"`
	RecentCommits []string `json:"recent_commits"`
}

type Provider struct{ Root string }

func (p Provider) run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", p.Root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func lines(raw string) []string {
	if strings.TrimSpace(raw) == "" { return nil }
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, len(parts))
	for _, item := range parts {
		if item = strings.TrimSpace(item); item != "" { out = append(out, item) }
	}
	return out
}

func isBrainStatePath(path string) bool {
	path = filepath.ToSlash(strings.TrimSpace(path))
	return path == ".project-brain" || strings.HasPrefix(path, ".project-brain/")
}

func filterProjectPaths(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item != "" && !isBrainStatePath(item) { out = append(out, item) }
	}
	return out
}

func filterPorcelain(raw string) string {
	var out []string
	for _, line := range lines(raw) {
		path := line
		if len(line) > 3 { path = strings.TrimSpace(line[3:]) }
		if arrow := strings.LastIndex(path, " -> "); arrow >= 0 { path = path[arrow+4:] }
		path = strings.Trim(path, `"`)
		if !isBrainStatePath(path) { out = append(out, line) }
	}
	return strings.Join(out, "\n")
}

func (p Provider) StateID(ctx context.Context) (string, error) {
	head, err := p.run(ctx, "rev-parse", "HEAD")
	if err != nil { return "", err }
	statusRaw, err := p.run(ctx, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil { return "", err }
	status := filterPorcelain(statusRaw)
	diff, err := p.run(ctx, "diff", "--binary", "HEAD", "--", ".", ":(exclude).project-brain")
	if err != nil { return "", err }
	untrackedRaw, _ := p.run(ctx, "ls-files", "--others", "--exclude-standard")
	untracked := filterProjectPaths(lines(untrackedRaw))
	sort.Strings(untracked)
	h := sha256.New()
	_, _ = h.Write([]byte("project-brain-repo-state-v2\n" + head + "\n" + status + "\n" + diff + "\n"))
	for _, relative := range untracked {
		clean := filepath.Clean(relative)
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) { continue }
		_, _ = h.Write([]byte(relative + "\x00"))
		data, readErr := os.ReadFile(filepath.Join(p.Root, clean))
		if readErr == nil { _, _ = h.Write(data) }
		_, _ = h.Write([]byte("\x00"))
	}
	return "rs-" + hex.EncodeToString(h.Sum(nil)[:12]), nil
}

func (p Provider) Snapshot(ctx context.Context, maxDiffChars int) (Snapshot, error) {
	stateID, err := p.StateID(ctx)
	if err != nil { return Snapshot{}, err }
	changed, err := p.run(ctx, "diff", "--name-only", "HEAD", "--", ".", ":(exclude).project-brain")
	if err != nil { return Snapshot{}, err }
	untracked, _ := p.run(ctx, "ls-files", "--others", "--exclude-standard")
	changedFiles := append(filterProjectPaths(lines(changed)), filterProjectPaths(lines(untracked))...)
	seen := map[string]bool{}
	unique := changedFiles[:0]
	for _, file := range changedFiles {
		if !seen[file] { seen[file] = true; unique = append(unique, file) }
	}
	sort.Strings(unique)
	diff, err := p.run(ctx, "diff", "--unified=1", "HEAD", "--", ".", ":(exclude).project-brain")
	if err != nil { return Snapshot{}, err }
	if maxDiffChars > 0 && len(diff) > maxDiffChars { diff = diff[:maxDiffChars] + "\n...diff truncated by Project Brain..." }
	logText, err := p.run(ctx, "log", "--oneline", "-n", "12")
	if err != nil { return Snapshot{}, err }
	return Snapshot{StateID: stateID, ChangedFiles: unique, Diff: diff, RecentCommits: lines(logText)}, nil
}

// DiffStat is the size of the working-tree change against HEAD, Project Brain
// state excluded. Lines are added+deleted; untracked files count all their
// lines; binary files count as one line each.
type DiffStat struct {
	Files map[string]int `json:"files"`
	Lines int            `json:"lines"`
}

// maxCountedFileBytes caps how much of an untracked file is read to count lines.
const maxCountedFileBytes = 1 << 20

// DiffStat measures the current working-tree change.
func (p Provider) DiffStat(ctx context.Context) (DiffStat, error) {
	out := DiffStat{Files: map[string]int{}}
	numstat, err := p.run(ctx, "diff", "--numstat", "HEAD", "--", ".", ":(exclude).project-brain")
	if err != nil {
		return out, err
	}
	for _, line := range lines(numstat) {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		n := 1
		if parts[0] != "-" {
			var added, deleted int
			fmt.Sscan(parts[0], &added)
			fmt.Sscan(parts[1], &deleted)
			n = added + deleted
		}
		path := parts[2]
		if arrow := strings.Index(path, " => "); arrow >= 0 {
			path = renamedPath(path)
		}
		out.Files[path] = n
	}
	untracked, _ := p.run(ctx, "ls-files", "--others", "--exclude-standard")
	var buf []byte
	for _, path := range filterProjectPaths(lines(untracked)) {
		clean := filepath.Clean(path)
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			continue
		}
		n := 1
		if f, err := os.Open(filepath.Join(p.Root, clean)); err == nil {
			if buf == nil {
				buf = make([]byte, maxCountedFileBytes)
			}
			k, _ := io.ReadFull(f, buf)
			f.Close()
			n = bytes.Count(buf[:k], []byte("\n"))
			if k > 0 && buf[k-1] != '\n' {
				n++
			}
		}
		out.Files[path] = n
	}
	for _, n := range out.Files {
		out.Lines += n
	}
	return out, nil
}

// renamedPath resolves git's "dir/{old => new}/file" or "old => new" form to
// the new path.
func renamedPath(path string) string {
	if open := strings.Index(path, "{"); open >= 0 {
		if end := strings.Index(path[open:], "}"); end > 0 {
			inner := path[open+1 : open+end]
			if arrow := strings.Index(inner, " => "); arrow >= 0 {
				joined := path[:open] + inner[arrow+4:] + path[open+end+1:]
				return strings.ReplaceAll(joined, "//", "/")
			}
		}
	}
	if arrow := strings.Index(path, " => "); arrow >= 0 {
		return path[arrow+4:]
	}
	return path
}
