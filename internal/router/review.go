package router

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// Review levels tell the orchestrator how much review a change needs, so it
// does not spend a code-reviewer run on a trivial edit.
const (
	// ReviewSkip: no reviewer run; the project's tests are enough.
	ReviewSkip = "skip"
	// ReviewLight: no reviewer subagent; the author re-reads its own diff and
	// runs the tests (call code-reviewer only when in doubt).
	ReviewLight = "light"
	// ReviewStrong: code-reviewer on the strong model is required.
	ReviewStrong = "strong"
)

// Review thresholds, in changed lines (added + deleted) and files.
const (
	trivialLines   = 15
	trivialFiles   = 2
	largeLines     = 300
	largeFiles     = 8
	mediumRiskLine = 100
)

var sensitivePath = regexp.MustCompile(`(?i)(^|/)(migrations?|migrate|schema|auth|security|secrets?|permissions?|crypto)([/._-]|$)|(^|/)\.github/workflows/|(^|/)(dockerfile|docker-compose[^/]*|\.env[^/]*|deploy(\.(sh|ya?ml|json|toml))?|vercel\.json|netlify\.toml|fly\.toml|app\.ya?ml)$`)

var manifestPath = regexp.MustCompile(`(?i)(^|/)(package\.json|package-lock\.json|pnpm-lock\.yaml|yarn\.lock|go\.mod|go\.sum|requirements[^/]*\.txt|pyproject\.toml|poetry\.lock|cargo\.toml|gemfile(\.lock)?)$`)

var docExtensions = map[string]bool{".md": true, ".mdx": true, ".txt": true, ".rst": true, ".adoc": true}

// ReviewInput is what the review level depends on besides the routing decision.
type ReviewInput struct {
	// DiffKnown is false when the diff could not be measured (no git).
	DiffKnown    bool
	DiffLines    int
	ChangedFiles []string
}

// ReviewLevel maps risk, sensitivity, tier and diff size to skip, light or
// strong review. Gates on where AI may run (HardGate, DiscoveryRequired) do not
// raise the review; only the task's risk and its change do.
func ReviewLevel(d Decision, in ReviewInput) (string, string) {
	if d.Risk == "high" {
		return ReviewStrong, fmt.Sprintf("high-risk %s task", d.TaskType)
	}
	for _, f := range in.ChangedFiles {
		if sensitivePath.MatchString(filepath.ToSlash(f)) {
			return ReviewStrong, "touches a sensitive path: " + f
		}
	}
	if in.DiffKnown && len(in.ChangedFiles) > 0 && allDocs(in.ChangedFiles) {
		// The diff is the ground truth: docs about a sensitive topic are
		// still docs.
		return ReviewSkip, "documentation-only change"
	}
	if d.Sensitive != "" {
		return ReviewStrong, "sensitive work (" + d.Sensitive + "): auth, payments, prices, security, data and deploy always get code-reviewer"
	}
	if !in.DiffKnown {
		if d.Tier == TierS && !d.RequireStrongReview {
			return ReviewSkip, "tier S: no code-reviewer, run the project's tests; call brain_route with the diff if the change grew"
		}
		return ReviewLight, "not decided yet: the diff is unknown; call brain_route(task, session_id) after the change"
	}
	files := len(in.ChangedFiles)
	if files == 0 && in.DiffLines == 0 {
		return ReviewSkip, "no changes to review"
	}
	if in.DiffLines > largeLines || files > largeFiles {
		return ReviewStrong, fmt.Sprintf("large diff: %d lines in %d files", in.DiffLines, files)
	}
	if d.Risk == "medium" && in.DiffLines > mediumRiskLine {
		return ReviewStrong, fmt.Sprintf("medium risk with %d changed lines", in.DiffLines)
	}
	for _, f := range in.ChangedFiles {
		if manifestPath.MatchString(filepath.ToSlash(f)) {
			return ReviewLight, "dependency or build manifest changed: " + f
		}
	}
	if d.Risk != "medium" && !d.RequireStrongReview && in.DiffLines <= trivialLines && files <= trivialFiles {
		return ReviewSkip, fmt.Sprintf("trivial change: %d lines in %d files", in.DiffLines, files)
	}
	return ReviewLight, fmt.Sprintf("%d lines in %d files", in.DiffLines, files)
}

func allDocs(files []string) bool {
	for _, f := range files {
		if !docExtensions[strings.ToLower(filepath.Ext(f))] {
			return false
		}
	}
	return true
}
