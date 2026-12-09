package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/ulaista/usage-ai-on-dev/internal/agentsync"
	"github.com/ulaista/usage-ai-on-dev/internal/roles"
)

const agentsUsage = `usage:
  brain-core agents list [--json]
  brain-core agents show <role> [--target claude|codex]
  brain-core agents sync [--target claude,codex] [--dry-run] [--adopt] [--force] [--home DIR] [--json]

Roles come from Project Brain (built in, or $BRAIN_ROLES_DIR). sync writes
per-AI agent files and only rewrites files it generated itself.
  --dry-run  print the plan and unified diffs, write nothing
  --adopt    take over unmarked files that already mean the same, and append
             the managed block to an existing ~/.codex/AGENTS.md (backups kept)
  --force    also overwrite hand-edited or different files (backups kept)`

// runAgents implements "brain-core agents ..." and returns the exit code.
func runAgents(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, agentsUsage)
		return 2
	}
	list, err := roles.FromEnv()
	if err != nil {
		fmt.Fprintln(stderr, "brain-core agents:", err)
		return 1
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("agents list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", false, "print JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *asJSON {
			return printJSONTo(stdout, list)
		}
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "ROLE\tTIER\tCAPABILITIES\tWHEN")
		for _, r := range list {
			caps := make([]string, len(r.Capabilities))
			for i, c := range r.Capabilities {
				caps[i] = string(c)
			}
			when := r.Description
			if runes := []rune(when); len(runes) > 70 {
				when = string(runes[:70]) + "…"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Name, r.Tier, strings.Join(caps, ","), when)
		}
		tw.Flush()
		return 0
	case "show":
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			fmt.Fprintln(stderr, "brain-core agents show: role name required")
			return 2
		}
		fs := flag.NewFlagSet("agents show", flag.ContinueOnError)
		fs.SetOutput(stderr)
		target := fs.String("target", "", "render for this AI (claude, codex); empty prints the neutral definition")
		if err := fs.Parse(args[2:]); err != nil {
			return 2
		}
		r, err := roles.Find(list, args[1])
		if err != nil {
			fmt.Fprintln(stderr, "brain-core agents show:", err)
			return 1
		}
		if *target == "" {
			stdout.Write(r.Render())
			return 0
		}
		out, err := agentsync.RenderRole(*target, r)
		if err != nil {
			fmt.Fprintln(stderr, "brain-core agents show:", err)
			return 1
		}
		fmt.Fprint(stdout, out)
		return 0
	case "sync":
		fs := flag.NewFlagSet("agents sync", flag.ContinueOnError)
		fs.SetOutput(stderr)
		targets := fs.String("target", "claude,codex", "comma-separated AIs: "+strings.Join(agentsync.TargetNames(), ", "))
		dryRun := fs.Bool("dry-run", false, "print the plan and diffs, write nothing")
		adopt := fs.Bool("adopt", false, "take over equivalent unmarked files and append managed blocks")
		force := fs.Bool("force", false, "overwrite hand-edited or foreign files (backups kept)")
		home := fs.String("home", "", "home directory to write into (default: the user's home)")
		asJSON := fs.Bool("json", false, "print the report as JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(stderr, "brain-core agents sync: unexpected argument %q\n", fs.Arg(0))
			return 2
		}
		if *home == "" {
			h, err := os.UserHomeDir()
			if err != nil {
				fmt.Fprintln(stderr, "brain-core agents sync:", err)
				return 1
			}
			*home = h
		}
		var names []string
		for _, t := range strings.Split(*targets, ",") {
			if t = strings.TrimSpace(t); t != "" {
				names = append(names, t)
			}
		}
		if len(names) == 0 {
			fmt.Fprintln(stderr, "brain-core agents sync: --target is empty")
			return 2
		}
		rep, err := agentsync.Run(agentsync.Options{Home: *home, Targets: names, Roles: list, DryRun: *dryRun, Adopt: *adopt, Force: *force})
		// The report is printed even on error: it says what was already
		// written and where the backups are.
		if *asJSON {
			printJSONTo(stdout, rep)
		} else if len(rep.Changes) > 0 {
			rep.Render(stdout, *dryRun)
		}
		if err != nil {
			fmt.Fprintln(stderr, "brain-core agents sync:", err)
			return 1
		}
		return 0
	}
	fmt.Fprintln(stderr, agentsUsage)
	return 2
}

func printJSONTo(w io.Writer, v any) int {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintln(w, string(data))
	return 0
}
