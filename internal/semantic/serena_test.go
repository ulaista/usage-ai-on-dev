package semantic

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ulaista/usage-ai-on-dev/internal/config"
	"github.com/ulaista/usage-ai-on-dev/internal/domain"
)

// brokenSerena returns a config whose Serena command records each start in
// marker and exits at once, so every start attempt fails.
func brokenSerena(t *testing.T) (config.Config, string) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "started")
	cfg := config.Default(t.TempDir())
	cfg.SerenaCommand = "sh"
	cfg.SerenaArgs = []string{"-c", `echo x >> "$0"; exit 1`, marker}
	return cfg, marker
}

func starts(t *testing.T, marker string) int {
	t.Helper()
	data, err := os.ReadFile(marker)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(data) / 2
}

func TestNewSerenaDoesNotStartProcess(t *testing.T) {
	cfg, marker := brokenSerena(t)
	s := NewSerena(cfg, cfg.Root)
	defer s.Close()
	if n := starts(t, marker); n != 0 {
		t.Fatalf("NewSerena started Serena %d times, want 0", n)
	}
	if status := s.Status(); status.Connected || status.Error != "" {
		t.Fatalf("unexpected status before first call: %+v", status)
	}
}

func TestSerenaStartsOnFirstCallAndKeepsStartFailure(t *testing.T) {
	cfg, marker := brokenSerena(t)
	s := NewSerena(cfg, cfg.Root)
	defer s.Close()
	ctx := context.Background()

	if _, err := s.FindSymbol(ctx, domain.SymbolQuery{Pattern: "X"}); err == nil {
		t.Fatal("expected start error from broken Serena")
	}
	if n := starts(t, marker); n != 1 {
		t.Fatalf("first call started Serena %d times, want 1", n)
	}
	if _, err := s.FindReferences(ctx, "X", "x.go"); err == nil {
		t.Fatal("expected kept start error on second call")
	}
	if n := starts(t, marker); n != 1 {
		t.Fatalf("second call respawned Serena: %d starts, want 1", n)
	}
	if status := s.Status(); status.Error == "" {
		t.Fatalf("status should report the start error: %+v", status)
	}
}

func TestSerenaCancelledStartIsNotKept(t *testing.T) {
	cfg, marker := brokenSerena(t)
	s := NewSerena(cfg, cfg.Root)
	defer s.Close()

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.FindSymbol(cancelled, domain.SymbolQuery{Pattern: "X"}); err == nil {
		t.Fatal("expected error with cancelled context")
	}
	if status := s.Status(); status.Error != "" {
		t.Fatalf("cancelled start must not be kept: %+v", status)
	}
	before := starts(t, marker)
	if _, err := s.FindSymbol(context.Background(), domain.SymbolQuery{Pattern: "X"}); err == nil {
		t.Fatal("expected start error from broken Serena")
	}
	if n := starts(t, marker); n != before+1 {
		t.Fatalf("call after cancelled start did not retry: %d starts, want %d", n, before+1)
	}
}

// The test binary doubles as a fake Serena MCP server: with fakeSerenaEnv set
// it serves activate_project and find_symbol over stdio and appends every call
// to the log file named by fakeSerenaLogEnv.
const (
	fakeSerenaEnv    = "PROJECT_BRAIN_FAKE_SERENA"
	fakeSerenaLogEnv = "PROJECT_BRAIN_FAKE_SERENA_LOG"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeSerenaEnv) == "1" {
		runFakeSerena()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeActivateArgs struct {
	Project string `json:"project"`
}

type fakeFindArgs struct {
	Pattern      string `json:"name_path_pattern"`
	RelativePath string `json:"relative_path"`
	IncludeBody  bool   `json:"include_body"`
	Depth        int    `json:"depth"`
}

func runFakeSerena() {
	logPath := os.Getenv(fakeSerenaLogEnv)
	logf := func(line string) {
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		defer f.Close()
		_, _ = f.WriteString(line + "\n")
	}
	textResult := func(text string, isErr bool) *mcp.CallToolResult {
		return &mcp.CallToolResult{IsError: isErr, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	}
	active := ""
	server := mcp.NewServer(&mcp.Implementation{Name: "fake-serena", Version: "test"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "activate_project"}, func(_ context.Context, _ *mcp.CallToolRequest, args fakeActivateArgs) (*mcp.CallToolResult, any, error) {
		logf("activate:" + args.Project)
		if args.Project == "/bad" {
			return textResult("project not supported", true), nil, nil
		}
		active = args.Project
		return textResult("activated", false), nil, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "find_symbol"}, func(_ context.Context, _ *mcp.CallToolRequest, args fakeFindArgs) (*mcp.CallToolResult, any, error) {
		logf("find:" + args.Pattern)
		switch {
		case active == "":
			return textResult("no active project", true), nil, nil
		case args.Pattern == "toolerr":
			return textResult("symbol lookup failed", true), nil, nil
		case args.Pattern == "crash-once":
			// Crash the first time only, so the client has to reconnect.
			marker := logPath + ".crashed"
			if _, err := os.Stat(marker); os.IsNotExist(err) {
				_ = os.WriteFile(marker, nil, 0o644)
				os.Exit(1)
			}
		}
		return textResult("found:"+args.Pattern, false), nil, nil
	})
	_ = server.Run(context.Background(), &mcp.StdioTransport{})
}

func fakeSerena(t *testing.T) (config.Config, string) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "calls.log")
	t.Setenv(fakeSerenaEnv, "1")
	t.Setenv(fakeSerenaLogEnv, logPath)
	cfg := config.Default(t.TempDir())
	cfg.SerenaCommand = os.Args[0]
	cfg.SerenaArgs = nil
	return cfg, logPath
}

func calls(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

func TestSerenaActivatesProjectOnceOnFirstCall(t *testing.T) {
	cfg, logPath := fakeSerena(t)
	s := NewSerena(cfg, "/proj")
	defer s.Close()
	ctx := context.Background()

	if got := calls(t, logPath); len(got) != 0 {
		t.Fatalf("calls before first use: %v", got)
	}
	for _, pattern := range []string{"A", "B"} {
		res, err := s.FindSymbol(ctx, domain.SymbolQuery{Pattern: pattern})
		if err != nil {
			t.Fatalf("FindSymbol(%s): %v", pattern, err)
		}
		if res.Raw != "found:"+pattern {
			t.Fatalf("FindSymbol(%s) = %q", pattern, res.Raw)
		}
	}
	want := []string{"activate:/proj", "find:A", "find:B"}
	if got := calls(t, logPath); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	status := s.Status()
	if !status.Connected || status.ActiveProject != "/proj" || status.Error != "" || status.Reconnects != 0 {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestSerenaToolErrorIsReturnedAsError(t *testing.T) {
	cfg, logPath := fakeSerena(t)
	s := NewSerena(cfg, "/proj")
	defer s.Close()
	res, err := s.FindSymbol(context.Background(), domain.SymbolQuery{Pattern: "toolerr"})
	if err == nil {
		t.Fatalf("tool error came back as a result: %q", res.Raw)
	}
	if errors.Is(err, ErrUnavailable) {
		t.Fatalf("a tool error must not mark Serena unavailable: %v", err)
	}
	// The connection is fine: no reconnect, no second Serena process.
	want := []string{"activate:/proj", "find:toolerr"}
	if got := calls(t, logPath); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if status := s.Status(); status.Reconnects != 0 || !status.Connected {
		t.Fatalf("tool error caused a reconnect: %+v", status)
	}
}

func TestSerenaReconnectActivatesProjectAgain(t *testing.T) {
	cfg, logPath := fakeSerena(t)
	s := NewSerena(cfg, "/proj")
	defer s.Close()
	ctx := context.Background()

	if _, err := s.FindSymbol(ctx, domain.SymbolQuery{Pattern: "A"}); err != nil {
		t.Fatal(err)
	}
	res, err := s.FindSymbol(ctx, domain.SymbolQuery{Pattern: "crash-once"})
	if err != nil {
		t.Fatalf("call after crash did not recover: %v", err)
	}
	if res.Raw != "found:crash-once" {
		t.Fatalf("result after reconnect = %q", res.Raw)
	}
	want := []string{"activate:/proj", "find:A", "find:crash-once", "activate:/proj", "find:crash-once"}
	if got := calls(t, logPath); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if status := s.Status(); status.Reconnects != 1 || !status.Connected {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestSerenaStatusDoesNotWaitForARunningCall(t *testing.T) {
	cfg, _ := brokenSerena(t)
	s := NewSerena(cfg, cfg.Root)
	defer s.Close()
	if err := s.lock(context.Background()); err != nil { // a call in progress, e.g. a slow first start
		t.Fatal(err)
	}
	done := make(chan LifecycleStatus, 1)
	go func() { done <- s.Status() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Status waited for the running call")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.FindSymbol(ctx, domain.SymbolQuery{Pattern: "X"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting caller did not give up with its context: %v", err)
	}
	s.unlock()
}

func TestSerenaRefusedActivationStartsOnce(t *testing.T) {
	cfg, logPath := fakeSerena(t)
	s := NewSerena(cfg, "/bad")
	defer s.Close()
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := s.FindSymbol(ctx, domain.SymbolQuery{Pattern: "A"}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("call %d: want ErrUnavailable, got %v", i, err)
		}
	}
	if got, want := calls(t, logPath), []string{"activate:/bad"}; !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v (no second Serena for a refused project)", got, want)
	}
	if status := s.Status(); status.Error == "" || status.Connected {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestSerenaNoNewProcessAfterClose(t *testing.T) {
	cfg, logPath := fakeSerena(t)
	s := NewSerena(cfg, "/proj")
	ctx := context.Background()
	if _, err := s.FindSymbol(ctx, domain.SymbolQuery{Pattern: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindSymbol(ctx, domain.SymbolQuery{Pattern: "B"}); !errors.Is(err, errClosed) {
		t.Fatalf("call after Close: %v", err)
	}
	if got, want := calls(t, logPath), []string{"activate:/proj", "find:A"}; !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if s.Status().Connected {
		t.Fatal("status still connected after Close")
	}
}
