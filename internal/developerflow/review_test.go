package developerflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulaista/usage-ai-on-dev/internal/config"
	"github.com/ulaista/usage-ai-on-dev/internal/core"
	"github.com/ulaista/usage-ai-on-dev/internal/router"
)

func TestReviewLevelFollowsTheSessionsOwnChange(t *testing.T) {
	ctx := context.Background()
	root := existingProject(t) // README.md is the user's pending edit (USER_DIRTY)
	cfg := config.Default(root)
	cfg.SemanticProvider = ""
	svc, err := core.Open(ctx, cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	plan, err := (Engine{Service: svc}).Prepare(ctx, "review-session", "fix parser regression")
	if err != nil {
		t.Fatal(err)
	}
	// Nothing changed by the task yet: risk-only answer, not "skip".
	if plan.Route.Review != router.ReviewLight || !strings.Contains(plan.Route.ReviewReason, "unknown") {
		t.Fatalf("flow review at task start = %s (%s)", plan.Route.Review, plan.Route.ReviewReason)
	}

	// The task changes one line of parser.go: trivial, so skip review even
	// though the user's README edit is also pending.
	if err := os.WriteFile(filepath.Join(root, "parser.go"), []byte("package app\nfunc Parse(){ return }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff := SessionReviewDiff(ctx, root, cfg.StateDir, "review-session")
	if !diff.Known || len(diff.Files) != 1 || diff.Files[0] != "parser.go" || diff.Lines != 2 {
		t.Fatalf("session diff = %+v", diff)
	}
	d, err := (router.Router{DisableLocal: true}).Decide(ctx, router.Request{Task: "fix parser regression", DiffKnown: diff.Known, DiffLines: diff.Lines, ChangedFiles: diff.Files})
	if err != nil {
		t.Fatal(err)
	}
	if d.Review != router.ReviewSkip {
		t.Fatalf("trivial session change review = %s (%s)", d.Review, d.ReviewReason)
	}

	// Without a session the user's README edit is counted too.
	all := SessionReviewDiff(ctx, root, cfg.StateDir, "")
	if len(all.Files) != 2 {
		t.Fatalf("whole diff = %+v", all)
	}
}
