package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Root         string `json:"root"`
	StateDir     string `json:"state_dir"`
	DatabasePath string `json:"database_path"`
	// LocalModelsEnabled turns on the Ollama/local-model layer (hardware
	// policy, autotune, local worker and local routing). It is off by default:
	// every AI task is then owned by the strong coding model.
	LocalModelsEnabled bool     `json:"local_models_enabled"`
	LocalModel         string   `json:"local_model"`
	OllamaURL          string   `json:"ollama_url"`
	TargetContext      int      `json:"target_context_tokens"`
	RepoMapTokens      int      `json:"repo_map_tokens"`
	RepoMapMaxFiles    int      `json:"repo_map_max_files"`
	SerenaCommand      string   `json:"serena_command"`
	SerenaArgs         []string `json:"serena_args"`
	SemanticProvider   string   `json:"semantic_provider"`
}

func Default(root string) Config {
	state := filepath.Join(root, ".project-brain")
	return Config{
		Root:             root,
		StateDir:         state,
		DatabasePath:     filepath.Join(state, "brain.db"),
		LocalModel:       "qwen3.5:4b",
		OllamaURL:        "http://127.0.0.1:11434",
		TargetContext:    30000,
		RepoMapTokens:    4500,
		RepoMapMaxFiles:  8000,
		SemanticProvider: "serena",
		SerenaCommand:    "uvx",
		SerenaArgs:       []string{"--from", "git+https://github.com/oraios/serena", "serena", "start-mcp-server", "--open-web-dashboard", "false"},
	}
}

// LocalModelsDisabledMessage explains how to enable commands that need the local-model layer.
const LocalModelsDisabledMessage = "local models are disabled; set \"local_models_enabled\": true in .project-brain/config.v2.json to enable them"

func Load(root string) (Config, error) {
	cfg := Default(root)
	path := filepath.Join(cfg.StateDir, "config.v2.json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Root == "" {
		cfg.Root = root
	}
	if cfg.StateDir == "" {
		cfg.StateDir = filepath.Join(root, ".project-brain")
	}
	if cfg.DatabasePath == "" {
		cfg.DatabasePath = filepath.Join(cfg.StateDir, "brain.db")
	}
	if cfg.TargetContext <= 0 {
		cfg.TargetContext = 30000
	}
	if cfg.RepoMapTokens <= 0 {
		cfg.RepoMapTokens = 4500
	}
	if cfg.RepoMapMaxFiles <= 0 {
		cfg.RepoMapMaxFiles = 8000
	}
	cfg.SerenaArgs = withoutDashboardPopup(cfg.SerenaArgs)
	return cfg, nil
}

// withoutDashboardPopup stops Serena from opening its web dashboard in the
// browser on every MCP start. Configs saved before this default existed lack
// the flag; an explicit --open-web-dashboard value is left untouched.
func withoutDashboardPopup(args []string) []string {
	startsServer := false
	for _, a := range args {
		if strings.HasPrefix(a, "--open-web-dashboard") {
			return args
		}
		if a == "start-mcp-server" {
			startsServer = true
		}
	}
	if !startsServer {
		return args
	}
	return append(append([]string{}, args...), "--open-web-dashboard", "false")
}

func (c Config) Save() error {
	if err := os.MkdirAll(c.StateDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(filepath.Join(c.StateDir, "config.v2.json"), data, 0o644)
}
