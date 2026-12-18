package contextpkg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/ulaista/usage-ai-on-dev/internal/core"
	"github.com/ulaista/usage-ai-on-dev/internal/domain"
	"github.com/ulaista/usage-ai-on-dev/internal/gitctx"
	"github.com/ulaista/usage-ai-on-dev/internal/repomap"
	"github.com/ulaista/usage-ai-on-dev/internal/semantic"
)

type Packet struct {
	Task            string                  `json:"task"`
	EstimatedTokens int                     `json:"estimated_tokens"`
	ChangedFiles    []string                `json:"changed_files"`
	RecentCommits   []string                `json:"recent_commits"`
	ActiveIntents   []domain.Intent         `json:"active_intents"`
	RepoMap         repomap.Map             `json:"repo_map"`
	Semantic        []domain.SemanticResult `json:"semantic"`
	Diff            string                  `json:"diff,omitempty"`
	// DiffOmitted lists changed files whose diff did not fit the budget,
	// least relevant first out, as "path (N lines)".
	DiffOmitted []string `json:"diff_omitted,omitempty"`
	// BudgetTokens is the budget the packet was compiled for.
	BudgetTokens int      `json:"budget_tokens,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
}

// compactBudget is the budget below which the packet drops detail: intents
// keep only id/title/goal and fewer commits are listed.
const compactBudget = 8000

// maxSnapshotDiffChars bounds how much diff is read from git before it is
// split per file and fitted to the budget.
const maxSnapshotDiffChars = 400_000

type Compiler struct {
	Service *core.Service
}

var termRE = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{2,}`)

func uniqueTerms(task string, limit int) []string {
	seen := map[string]bool{}
	var out []string
	for _, term := range termRE.FindAllString(task, -1) {
		lower := strings.ToLower(term)
		if seen[lower] || lower == "the" || lower == "and" || lower == "for" || lower == "with" || lower == "from" {
			continue
		}
		seen[lower] = true
		out = append(out, term)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func estimateTokens(v any) int {
	data, _ := json.Marshal(v)
	if len(data) == 0 {
		return 0
	}
	return max(1, len(data)/4)
}

func (c Compiler) Compile(ctx context.Context, task string, maxTokens int) (Packet, error) {
	if maxTokens <= 0 {
		maxTokens = c.Service.Config.TargetContext
	}
	packet := Packet{Task: task, BudgetTokens: maxTokens}
	compact := maxTokens < compactBudget
	git := gitctx.Provider{Root: c.Service.Config.Root}
	fullDiff := ""
	snapshot, err := git.Snapshot(ctx, maxSnapshotDiffChars)
	if err != nil {
		packet.Warnings = append(packet.Warnings, err.Error())
	} else {
		packet.ChangedFiles = snapshot.ChangedFiles
		packet.RecentCommits = snapshot.RecentCommits
		fullDiff = snapshot.Diff
		if compact {
			packet.RecentCommits = trimStrings(packet.RecentCommits, 5)
		}
	}

	intents, err := c.Service.Store.ListActiveIntents(ctx)
	if err != nil {
		return Packet{}, err
	}
	if len(intents) > 3 {
		intents = intents[:3]
	}
	if compact {
		for i := range intents {
			intents[i] = compactIntent(intents[i])
		}
	}
	packet.ActiveIntents = intents

	// Serena/LSP gives precise seeds. The repo-map then propagates importance
	// from those seeds and from current Git changes across dependency edges.
	if c.Service.Semantic != nil {
		terms := uniqueTerms(task, 5)
		for _, term := range terms {
			result, err := c.Service.Semantic.FindSymbol(ctx, domain.SymbolQuery{Pattern: term, Depth: 1})
			if err != nil {
				if errors.Is(err, semantic.ErrUnavailable) {
					packet.Warnings = append(packet.Warnings, fmt.Sprintf("semantic: %v", err))
					break
				}
				packet.Warnings = append(packet.Warnings, fmt.Sprintf("semantic %s: %v", term, err))
				continue
			}
			packet.Semantic = append(packet.Semantic, result)
			if estimateTokens(packet.Semantic) >= maxTokens/4 {
				break
			}
		}
	}

	// Budget shares: ~45% repo map, ~30% diff, the rest for intents, commits,
	// semantic evidence and headings.
	repoBudget := c.Service.Config.RepoMapTokens
	if dynamic := maxTokens * 45 / 100; dynamic > 0 && repoBudget > dynamic {
		repoBudget = dynamic
	}
	if repoBudget <= 0 {
		repoBudget = max(500, maxTokens/5)
	}
	repo, err := (repomap.Builder{
		Root:      c.Service.Config.Root,
		CachePath: filepath.Join(c.Service.Config.StateDir, "cache", "repomap.json"),
		MaxFiles:  c.Service.Config.RepoMapMaxFiles,
	}).Build(ctx, repomap.Request{
		Task:         task,
		ChangedFiles: packet.ChangedFiles,
		Semantic:     packet.Semantic,
		TokenBudget:  repoBudget,
	})
	if err != nil {
		packet.Warnings = append(packet.Warnings, "repo map: "+err.Error())
	} else {
		packet.RepoMap = repo
	}

	// The diff follows the repo-map ranking: hunks of task-relevant files
	// first, unrelated dirty files only as far as the budget allows.
	packet.Diff, packet.DiffOmitted = selectDiff(fullDiff, packet.RepoMap, maxTokens*30/100*4)

	packet.EstimatedTokens = packet.renderedTokens()
	if packet.EstimatedTokens > maxTokens {
		packet.Warnings = append(packet.Warnings, "context exceeded target; dropping least critical sections")
		packet.Semantic = trimSemantic(packet.Semantic, maxTokens/5)
		packet.RecentCommits = trimStrings(packet.RecentCommits, 6)
		packet.Diff = trimString(packet.Diff, maxTokens*2)
		packet.EstimatedTokens = packet.renderedTokens()
	}
	if packet.EstimatedTokens > maxTokens {
		packet.RepoMap = trimRepoMap(packet.RepoMap, maxTokens/3)
		packet.Diff = trimString(packet.Diff, maxTokens)
		packet.Semantic = trimSemantic(packet.Semantic, maxTokens/8)
		packet.EstimatedTokens = packet.renderedTokens()
	}
	return packet, nil
}

// renderedTokens estimates the tokens of what the agent actually reads: the
// rendered Markdown capsule.
func (p Packet) renderedTokens() int {
	md := p.RenderMarkdown()
	if md == "" {
		return 0
	}
	return max(1, len(md)/4)
}

// compactChangedFiles is how many changed files a compact packet lists.
const compactChangedFiles = 12

// changedFilesForRender lists changed files sorted by path; a compact packet
// lists only the most relevant ones (repo-map order first).
func (p Packet) changedFilesForRender() []string {
	files := append([]string(nil), p.ChangedFiles...)
	sort.Strings(files)
	if p.BudgetTokens <= 0 || p.BudgetTokens >= compactBudget || len(files) <= compactChangedFiles {
		return files
	}
	rank := map[string]int{}
	for i, e := range p.RepoMap.Entries {
		rank[e.Path] = i
	}
	sort.SliceStable(files, func(i, j int) bool {
		ri, iok := rank[files[i]]
		rj, jok := rank[files[j]]
		if iok && jok {
			return ri < rj
		}
		return iok && !jok
	})
	files = files[:compactChangedFiles]
	sort.Strings(files)
	return files
}

func compactIntent(in domain.Intent) domain.Intent {
	goal := []rune(in.Goal)
	if len(goal) > 160 {
		in.Goal = string(goal[:160]) + "…"
	}
	in.Constraints, in.Affected, in.Verification = nil, nil, nil
	return in
}

// diffChunk is the diff of one file.
type diffChunk struct {
	path  string
	text  string
	lines int
}

func splitDiff(diff string) []diffChunk {
	var chunks []diffChunk
	// Chunks are slices of diff (start offsets), not concatenated strings:
	// appending line by line is quadratic on large single-file diffs.
	var starts []int
	pos := 0
	for _, part := range strings.SplitAfter(diff, "\n") {
		if strings.HasPrefix(part, "diff --git ") || len(chunks) == 0 {
			path := ""
			if strings.HasPrefix(part, "diff --git ") {
				if i := strings.LastIndex(part, " b/"); i >= 0 {
					path = strings.TrimSpace(part[i+3:])
				}
			}
			chunks = append(chunks, diffChunk{path: path})
			starts = append(starts, pos)
		}
		pos += len(part)
		c := &chunks[len(chunks)-1]
		if (strings.HasPrefix(part, "+") && !strings.HasPrefix(part, "+++")) || (strings.HasPrefix(part, "-") && !strings.HasPrefix(part, "---")) {
			c.lines++
		}
	}
	for i := range chunks {
		end := len(diff)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		chunks[i].text = diff[starts[i]:end]
	}
	return chunks
}

// selectDiff keeps per-file diffs in repo-map order (most relevant first;
// files outside the map after, smallest first) until maxChars is used, and
// lists the files left out.
func selectDiff(diff string, repo repomap.Map, maxChars int) (string, []string) {
	if strings.TrimSpace(diff) == "" {
		return "", nil
	}
	chunks := splitDiff(diff)
	rank := map[string]int{}
	for i, e := range repo.Entries {
		rank[e.Path] = i
	}
	sort.SliceStable(chunks, func(i, j int) bool {
		ri, iok := rank[chunks[i].path]
		rj, jok := rank[chunks[j].path]
		switch {
		case iok && jok:
			return ri < rj
		case iok != jok:
			return iok
		default:
			return len(chunks[i].text) < len(chunks[j].text)
		}
	})
	var b strings.Builder
	var omitted []string
	for _, c := range chunks {
		if b.Len()+len(c.text) <= maxChars {
			b.WriteString(c.text)
			continue
		}
		if b.Len() == 0 && maxChars > 200 {
			// The most relevant file alone exceeds the budget: show its start.
			b.WriteString(trimString(c.text, maxChars))
			b.WriteString("\n")
			continue
		}
		name := c.path
		if name == "" {
			name = "(unnamed)"
		}
		omitted = append(omitted, fmt.Sprintf("%s (%d lines)", name, c.lines))
	}
	return strings.TrimRight(b.String(), "\n"), omitted
}

func trimSemantic(items []domain.SemanticResult, tokenBudget int) []domain.SemanticResult {
	if tokenBudget <= 0 {
		return nil
	}
	var out []domain.SemanticResult
	used := 0
	for _, item := range items {
		cost := max(1, len(item.Raw)/4)
		if used+cost > tokenBudget {
			break
		}
		out = append(out, item)
		used += cost
	}
	return out
}

func trimRepoMap(input repomap.Map, tokenBudget int) repomap.Map {
	if tokenBudget <= 0 {
		input.Entries = nil
		input.EstimatedTokens = 0
		return input
	}
	var entries []repomap.Entry
	used := 0
	for _, entry := range input.Entries {
		if used+entry.EstimatedTokens > tokenBudget {
			break
		}
		entries = append(entries, entry)
		used += entry.EstimatedTokens
	}
	input.Entries = entries
	input.EstimatedTokens = used
	return input
}

func trimStrings(items []string, limit int) []string {
	if len(items) <= limit {
		return items
	}
	return items[:limit]
}

func trimString(value string, maxChars int) string {
	if maxChars <= 0 || len(value) <= maxChars {
		return value
	}
	return value[:maxChars] + "\n...truncated..."
}

func (p Packet) RenderMarkdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Project Brain Context\n\nTask: %s\nEstimated tokens: %d\n\n", p.Task, p.EstimatedTokens)
	if len(p.ActiveIntents) > 0 {
		b.WriteString("## Active intents\n")
		for _, in := range p.ActiveIntents {
			fmt.Fprintf(&b, "- %s: %s | goal: %s\n", in.ID, in.Title, in.Goal)
		}
		b.WriteString("\n")
	}
	if len(p.ChangedFiles) > 0 {
		b.WriteString("## Current changed files\n")
		files := p.changedFilesForRender()
		for _, file := range files {
			fmt.Fprintf(&b, "- %s\n", file)
		}
		if more := len(p.ChangedFiles) - len(files); more > 0 {
			fmt.Fprintf(&b, "- … and %d more (git status)\n", more)
		}
		b.WriteString("\n")
	}
	if repo := p.RepoMap.RenderMarkdown(); repo != "" {
		fmt.Fprintf(&b, "## Ranked repository map\n%s\n", repo)
	}
	if p.Diff != "" {
		fmt.Fprintf(&b, "## Current diff\n```diff\n%s\n```\n\n", p.Diff)
	}
	if len(p.DiffOmitted) > 0 {
		fmt.Fprintf(&b, "Diff not shown (budget; read with git diff if needed): %s\n\n", strings.Join(p.DiffOmitted, ", "))
	}
	if len(p.Semantic) > 0 {
		b.WriteString("## Semantic evidence\n")
		for _, item := range p.Semantic {
			fmt.Fprintf(&b, "### %s\n%s\n\n", item.Provider, item.Raw)
		}
	}
	if len(p.RecentCommits) > 0 {
		b.WriteString("## Recent commits\n")
		for _, commit := range p.RecentCommits {
			fmt.Fprintf(&b, "- %s\n", commit)
		}
		b.WriteString("\n")
	}
	if len(p.Warnings) > 0 {
		b.WriteString("## Warnings\n")
		for _, warning := range p.Warnings {
			fmt.Fprintf(&b, "- %s\n", warning)
		}
	}
	return b.String()
}
