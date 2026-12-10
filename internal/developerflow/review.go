package developerflow

import (
	"context"
	"path/filepath"
	"sort"

	"github.com/ulaista/usage-ai-on-dev/internal/gitctx"
	"github.com/ulaista/usage-ai-on-dev/internal/projectmode"
)

// ReviewDiff is the change a review would cover.
type ReviewDiff struct {
	Known bool     `json:"known"`
	Lines int      `json:"lines"`
	Files []string `json:"files,omitempty"`
}

// MeasureReviewDiff measures the working-tree change for a review decision.
// Files the user had already changed before the task started (USER_DIRTY) and
// that the task did not touch since are left out, so the user's own pending
// edits do not inflate the review of this task's change. ownership may be nil.
func MeasureReviewDiff(ctx context.Context, root string, ownership *projectmode.Ownership) ReviewDiff {
	stat, err := (gitctx.Provider{Root: root}).DiffStat(ctx)
	if err != nil {
		return ReviewDiff{}
	}
	excluded := map[string]bool{}
	if ownership != nil {
		touched := map[string]bool{}
		for _, f := range ownership.BrainDelta {
			touched[f] = true
		}
		for _, f := range ownership.UserDirty {
			if !touched[f] {
				excluded[f] = true
			}
		}
	}
	out := ReviewDiff{Known: true}
	for f, n := range stat.Files {
		if excluded[f] {
			continue
		}
		out.Files = append(out.Files, f)
		out.Lines += n
	}
	sort.Strings(out.Files)
	return out
}

// SessionReviewDiff measures the review diff of a developer-flow session; an
// unknown session measures the whole working-tree change.
func SessionReviewDiff(ctx context.Context, root, stateDir, sessionID string) ReviewDiff {
	if sessionID != "" {
		if impact, err := (projectmode.Engine{Root: root, StateDir: stateDir}).Impact(ctx, sessionID); err == nil {
			return MeasureReviewDiff(ctx, root, &impact.Ownership)
		}
	}
	return MeasureReviewDiff(ctx, root, nil)
}

// FilesReviewDiff measures the changed lines of the given files from git, for
// callers that name the files but not the line count. Unknown when git fails.
func FilesReviewDiff(ctx context.Context, root string, files []string) ReviewDiff {
	stat, err := (gitctx.Provider{Root: root}).DiffStat(ctx)
	if err != nil {
		return ReviewDiff{}
	}
	out := ReviewDiff{Known: true, Files: append([]string(nil), files...)}
	for _, f := range files {
		out.Lines += stat.Files[filepath.ToSlash(filepath.Clean(f))]
	}
	sort.Strings(out.Files)
	return out
}
