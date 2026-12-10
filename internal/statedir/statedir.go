// Package statedir creates Project Brain state directories so that they never
// show up as untracked files in the project they live in.
//
// Project Brain keeps its runtime state (database, caches, brownfield
// baselines) in <project>/.project-brain. The directory is created on the first
// MCP call in any repository, so a repository without a matching .gitignore
// rule used to see it as untracked. Every state directory therefore carries its
// own .gitignore with "*": git ignores the directory's contents, including that
// .gitignore itself, without touching the project's own ignore files.
package statedir

import (
	"errors"
	"os"
	"path/filepath"
)

// Name is the default state directory name inside a project.
const Name = ".project-brain"

// GitignoreContent ignores everything in the state directory, the .gitignore
// file included.
const GitignoreContent = "# Project Brain runtime state; created automatically.\n*\n"

// Ensure creates dir (and parents) and writes dir/.gitignore with "*" when the
// directory has no .gitignore yet. An existing .gitignore is never changed, so
// a user who wants to commit part of the state can keep their own rules.
func Ensure(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, ".gitignore")
	if _, err := os.Lstat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil // created concurrently by another process
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(GitignoreContent); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// MkdirAll is os.MkdirAll for paths inside a state directory: after creating
// path it ensures the .gitignore of the nearest enclosing directory named
// .project-brain (path itself included). Paths outside such a directory are
// only created.
func MkdirAll(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	for dir := filepath.Clean(path); ; {
		if filepath.Base(dir) == Name {
			return Ensure(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}
