package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDefaultSerenaArgsDoNotOpenDashboard(t *testing.T) {
	args := Default(t.TempDir()).SerenaArgs
	if !reflect.DeepEqual(args[len(args)-2:], []string{"--open-web-dashboard", "false"}) {
		t.Fatalf("default Serena args must disable the dashboard popup: %v", args)
	}
}

func TestLoadAddsDashboardFlagToSavedConfig(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, ".project-brain")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	saved := `{"serena_command":"uvx","serena_args":["--from","git+https://github.com/oraios/serena","serena","start-mcp-server"]}`
	if err := os.WriteFile(filepath.Join(state, "config.v2.json"), []byte(saved), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--from", "git+https://github.com/oraios/serena", "serena", "start-mcp-server", "--open-web-dashboard", "false"}
	if !reflect.DeepEqual(cfg.SerenaArgs, want) {
		t.Fatalf("got %v, want %v", cfg.SerenaArgs, want)
	}
}

func TestExplicitDashboardChoiceIsKept(t *testing.T) {
	args := []string{"serena", "start-mcp-server", "--open-web-dashboard", "true"}
	if got := withoutDashboardPopup(args); !reflect.DeepEqual(got, args) {
		t.Fatalf("explicit choice must be kept: %v", got)
	}
	custom := []string{"my-lsp-bridge"}
	if got := withoutDashboardPopup(custom); !reflect.DeepEqual(got, custom) {
		t.Fatalf("non-Serena commands must be untouched: %v", got)
	}
}
