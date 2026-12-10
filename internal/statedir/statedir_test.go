package statedir

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureWritesIgnoreAllGitignore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	if err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != GitignoreContent {
		t.Fatalf("unexpected .gitignore: %q", data)
	}
}

func TestEnsureKeepsExistingGitignore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	custom := "brain.db\n!PROJECT.md\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if string(data) != custom {
		t.Fatalf("existing .gitignore was rewritten: %q", data)
	}
}

func TestMkdirAllEnsuresNearestStateDir(t *testing.T) {
	root := t.TempDir()
	if err := MkdirAll(filepath.Join(root, Name, "cache", "context")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, Name, ".gitignore")); err != nil {
		t.Fatalf("state dir .gitignore missing: %v", err)
	}
	other := filepath.Join(root, "plain", "dir")
	if err := MkdirAll(other); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(other, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("non-state dir got a .gitignore: %v", err)
	}
}

// TestStateDirIsInvisibleToGit is the end-to-end promise: a repository with no
// ignore rule of its own does not see the state directory as untracked.
func TestStateDirIsInvisibleToGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := MkdirAll(filepath.Join(root, Name, "cache")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, Name, "brain.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", root, "status", "--porcelain", "--untracked-files=all").CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v: %s", err, out)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("state dir is visible to git:\n%s", out)
	}
}
