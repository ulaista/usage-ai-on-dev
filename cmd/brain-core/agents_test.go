package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agents(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runAgents(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestAgentsCLI(t *testing.T) {
	t.Setenv("BRAIN_ROLES_DIR", "")
	if code, out, _ := agents(t, "list"); code != 0 || !strings.Contains(out, "planner") || !strings.Contains(out, "deployer") {
		t.Fatalf("list: %d %s", code, out)
	}
	if code, out, _ := agents(t, "show", "deployer", "--target", "claude"); code != 0 || !strings.Contains(out, "model: haiku") {
		t.Fatalf("show: %d %s", code, out)
	}
	if code, _, errOut := agents(t, "show", "nope"); code == 0 || !strings.Contains(errOut, "unknown role") {
		t.Fatalf("show unknown: %d %s", code, errOut)
	}

	home := t.TempDir()
	code, out, errOut := agents(t, "sync", "--target", "claude,codex", "--dry-run", "--home", home)
	if code != 0 || !strings.Contains(out, "dry run (nothing written): 11 create") || !strings.Contains(out, "+++ "+filepath.Join(home, ".claude", "agents", "planner.md")) {
		t.Fatalf("dry run: %d\n%s\n%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Fatal("dry run wrote files")
	}
	if code, out, _ := agents(t, "sync", "--target", "claude", "--home", home); code != 0 || !strings.Contains(out, "sync: 5 create") {
		t.Fatalf("sync: %d %s", code, out)
	}
	if code, _, _ := agents(t, "sync", "--target", "nope", "--home", home); code == 0 {
		t.Fatal("unknown target must fail")
	}
}
