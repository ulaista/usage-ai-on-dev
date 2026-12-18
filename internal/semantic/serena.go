package semantic

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ulaista/usage-ai-on-dev/internal/config"
	"github.com/ulaista/usage-ai-on-dev/internal/domain"
)

type LifecycleStatus struct {
	Connected     bool   `json:"connected"`
	ActiveProject string `json:"active_project,omitempty"`
	Reconnects    int    `json:"reconnects"`
	Error         string `json:"error,omitempty"`
}

// ErrUnavailable marks a semantic provider that could not be started. Callers
// that query several symbols in a row stop at the first such error.
var ErrUnavailable = errors.New("semantic provider unavailable")

// toolError is a failure reported by a Serena tool itself. The connection is
// fine, so call returns it without reconnecting.
type toolError struct{ msg string }

func (e *toolError) Error() string { return e.msg }

// Serena is a client for the Serena MCP server. It starts the Serena process
// lazily, on the first semantic call, so a Project Brain session that never
// asks for symbols does not keep a Serena (and its language servers) running.
//
// Calls are serialized by sem, which a waiting caller can leave when its
// context ends. Status never waits for a call (the first one can take minutes
// while uvx builds Serena): it reads a snapshot published after every change.
type Serena struct {
	sem           chan struct{}
	closed        atomic.Bool
	statusMu      sync.Mutex
	snapshot      LifecycleStatus
	cfg           config.Config
	project       string
	session       *mcp.ClientSession
	activeProject string
	reconnects    int
	started       bool
	startErr      error
}

// NewSerena returns a Serena client for project without starting the Serena
// process. The process starts, and project is activated, on the first call.
func NewSerena(cfg config.Config, project string) *Serena {
	return &Serena{sem: make(chan struct{}, 1), cfg: cfg, project: project}
}

// errClosed is returned by calls made after Close.
var errClosed = errors.New("serena client is closed")

// lock takes the call lock, or gives up when ctx ends first.
func (s *Serena) lock(ctx context.Context) error {
	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// unlock publishes the state the call left and releases the call lock.
func (s *Serena) unlock() {
	status := LifecycleStatus{Connected: s.session != nil, ActiveProject: s.activeProject, Reconnects: s.reconnects}
	if s.startErr != nil {
		status.Error = s.startErr.Error()
	}
	s.statusMu.Lock()
	s.snapshot = status
	s.statusMu.Unlock()
	<-s.sem
}

func (s *Serena) Name() string { return "serena" }

func (s *Serena) Status() LifecycleStatus {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	return s.snapshot
}

// Close stops Serena. Calls waiting for the lock, and any later ones, fail with
// errClosed instead of starting a new Serena process.
func (s *Serena) Close() error {
	s.closed.Store(true)
	_ = s.lock(context.Background())
	defer s.unlock()
	return s.closeLocked()
}

func (s *Serena) connectLocked(ctx context.Context) error {
	if s.session != nil {
		return nil
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "project-brain", Version: "v0.8.0"}, nil)
	cmd := exec.Command(s.cfg.SerenaCommand, s.cfg.SerenaArgs...)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return fmt.Errorf("connect serena: %w", err)
	}
	s.session = session
	return nil
}

// ensureLocked starts Serena and activates the project on first use. If the
// very first start fails, the error is kept and returned by later calls, so a
// missing or broken Serena is not respawned on every call; a start cut short
// by a cancelled context is not kept. After a successful start, failures go
// through the reconnect path in call instead.
func (s *Serena) ensureLocked(ctx context.Context) error {
	if s.closed.Load() {
		return errClosed
	}
	if s.startErr != nil {
		return s.startErr
	}
	if s.started {
		if s.session != nil {
			return nil
		}
		// A reconnect failed earlier and left no session: start a new one
		// and activate the project again, as the first start did.
		if err := s.connectLocked(ctx); err != nil {
			return err
		}
		if s.project != "" {
			if err := s.activateLocked(ctx, s.project); err != nil {
				_ = s.closeLocked()
				return err
			}
		}
		return nil
	}
	err := s.connectLocked(ctx)
	if err == nil && s.project != "" {
		err = s.activateLocked(ctx, s.project)
	}
	if err != nil {
		_ = s.closeLocked()
		if ctx.Err() == nil {
			s.startErr = fmt.Errorf("start serena: %w: %w", ErrUnavailable, err)
			return s.startErr
		}
		return err
	}
	s.started = true
	return nil
}

func (s *Serena) closeLocked() error {
	if s.session == nil {
		return nil
	}
	err := s.session.Close()
	s.session = nil
	return err
}

func (s *Serena) callOnceLocked(ctx context.Context, name string, args map[string]any) (string, error) {
	if s.session == nil {
		return "", fmt.Errorf("serena session is not connected")
	}
	res, err := s.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	var parts []string
	for _, item := range res.Content {
		if text, ok := item.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	if res.IsError {
		return "", &toolError{msg: fmt.Sprintf("serena tool %s failed: %s", name, strings.Join(parts, "\n"))}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("serena tool %s returned no text content", name)
	}
	return strings.Join(parts, "\n"), nil
}

func (s *Serena) call(ctx context.Context, name string, args map[string]any) (string, error) {
	if err := s.lock(ctx); err != nil {
		return "", err
	}
	defer s.unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return "", err
	}
	raw, err := s.callOnceLocked(ctx, name, args)
	if err == nil {
		return raw, nil
	}
	var toolErr *toolError
	if errors.As(err, &toolErr) || ctx.Err() != nil || s.closed.Load() {
		return "", err
	}

	firstErr := err
	_ = s.closeLocked()
	if err := s.connectLocked(ctx); err != nil {
		return "", fmt.Errorf("serena call %s failed (%v) and reconnect failed: %w", name, firstErr, err)
	}
	s.reconnects++
	if s.activeProject != "" && name != "activate_project" {
		if _, err := s.callOnceLocked(ctx, "activate_project", map[string]any{"project": s.activeProject}); err != nil {
			_ = s.closeLocked()
			return "", fmt.Errorf("serena reactivation after reconnect failed: %w", err)
		}
	}
	raw, err = s.callOnceLocked(ctx, name, args)
	if err != nil {
		return "", fmt.Errorf("serena call %s failed after reconnect: %w", name, err)
	}
	return raw, nil
}

func (s *Serena) Activate(ctx context.Context, project string) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.unlock()
	if s.closed.Load() {
		return errClosed
	}
	if s.session != nil && s.activeProject == project {
		return nil
	}
	if err := s.connectLocked(ctx); err != nil {
		return err
	}
	if err := s.activateLocked(ctx, project); err != nil {
		return err
	}
	s.project = project
	s.started = true
	s.startErr = nil
	return nil
}

func (s *Serena) activateLocked(ctx context.Context, project string) error {
	if _, err := s.callOnceLocked(ctx, "activate_project", map[string]any{"project": project}); err != nil {
		// Serena refused the project, or the caller gave up: a new process
		// would get the same answer, so only a broken connection is retried.
		var toolErr *toolError
		if errors.As(err, &toolErr) || ctx.Err() != nil {
			return fmt.Errorf("activate serena project: %w", err)
		}
		_ = s.closeLocked()
		if err2 := s.connectLocked(ctx); err2 != nil {
			return fmt.Errorf("activate serena project failed (%v), reconnect failed: %w", err, err2)
		}
		s.reconnects++
		if _, err2 := s.callOnceLocked(ctx, "activate_project", map[string]any{"project": project}); err2 != nil {
			return fmt.Errorf("activate serena project failed after reconnect: %w", err2)
		}
	}
	s.activeProject = project
	return nil
}

func (s *Serena) SymbolsOverview(ctx context.Context, relativePath string, depth int) (domain.SemanticResult, error) {
	raw, err := s.call(ctx, "get_symbols_overview", map[string]any{
		"relative_path": relativePath,
		"depth":         depth,
	})
	return domain.SemanticResult{Provider: s.Name(), Raw: raw}, err
}

func (s *Serena) FindSymbol(ctx context.Context, query domain.SymbolQuery) (domain.SemanticResult, error) {
	args := map[string]any{
		"name_path_pattern": query.Pattern,
		"relative_path":     query.RelativePath,
		"include_body":      query.IncludeBody,
		"depth":             query.Depth,
	}
	raw, err := s.call(ctx, "find_symbol", args)
	return domain.SemanticResult{Provider: s.Name(), Raw: raw}, err
}

func (s *Serena) FindReferences(ctx context.Context, namePath, relativePath string) (domain.SemanticResult, error) {
	raw, err := s.call(ctx, "find_referencing_symbols", map[string]any{
		"name_path":     namePath,
		"relative_path": relativePath,
	})
	return domain.SemanticResult{Provider: s.Name(), Raw: raw}, err
}
