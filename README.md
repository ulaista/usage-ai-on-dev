# Project Brain

Project Brain is a local engineering-intelligence layer for coding agents such as Codex and Claude Code. It keeps durable project memory outside chat sessions, selects compact task context, delegates bounded cheap work to local models, and exposes the result through MCP.

## Current architecture

The project has two implementations:

- **V2 / production direction:** native Go core under `cmd/` + `internal/`.
- **V1 / reference MVP:** Python package under `project_brain/` used for behavior comparison and migration tests.

Do not extend the Python indexer as the long-term semantic engine. V2 uses Serena/LSP for precise semantic intelligence and a local dependency graph for cheap repository-wide structure.

```text
Codex / Claude / strong model
           |
           | MCP
           v
     Project Brain Core
            Go
           |
   +--------+----------+-------------+
   |                   |             |
 SQLite            Serena/LSP     BAML
 state              symbols/refs   local Qwen
   |
   +------> Git + ranked Repo Map
                dependency graph
                token budget
```

See `docs/ARCHITECTURE_V2.md` for component boundaries and migration policy.

## V2 capabilities implemented

- Native Go core and CLI (`brain-core`).
- SQLite machine state in `.project-brain/brain.db` using WAL mode.
- Durable intents and semantic change batches.
- Execution telemetry schema for model latency, tokens, fallbacks and strong-model acceptance.
- Semantic provider interface with Serena MCP adapter.
- Graceful operation when Serena is unavailable.
- Git-aware Context Compiler using current diff, recent commits and active intents.
- Aider-inspired ranked repository map with dependency-graph propagation.
- Repo-map cache keyed by Git blob SHA.
- Go AST structural extraction plus bounded Python/JS/TS extraction.
- Strict token budgets for repo map, semantic evidence and final context.
- Project Brain MCP server using the official Go MCP SDK.
- Typed BAML contracts for routing and bounded local-worker evidence (local models are opt-in, see below).
- Python reference MVP retained for A/B comparison.
- Single source of developer-agent roles for Claude, Codex and other AIs (`brain-core agents sync`, `brain_role`).

## Build V2

Requires Go 1.25+.

```bash
go build -o brain-core ./cmd/brain-core
```

Initialize a project:

```bash
./brain-core --root /path/to/project init
```

Inspect core state:

```bash
./brain-core --root /path/to/project status
./brain-core --root /path/to/project telemetry
./brain-core --root /path/to/project telemetry --roles
```

Compile task-specific context:

```bash
./brain-core --root /path/to/project context "implement refresh token rotation"
./brain-core --root /path/to/project context --role code-reviewer "implement refresh token rotation"
```

`--role` (and `role=` in `brain_context` / `brain_developer_flow`) uses the small role budget `role_context_tokens` (default 3500) instead of `target_context_tokens`; `--max-tokens` overrides both. By default the MCP `brain_context` answer carries only the rendered markdown and cache metadata; pass `include_packet=true` for the full JSON packet.

Inspect only the ranked repository map:

```bash
./brain-core --root /path/to/project repo-map "implement refresh token rotation"
```

Test semantic lookup through Serena:

```bash
./brain-core --root /path/to/project semantic-find AuthService
```

By default Serena is launched through `uvx` using the command stored in `.project-brain/config.v2.json`. The semantic backend is replaceable; SCIP can implement the same interface later.

## Ranked repository map

The repo map is generated locally without asking an LLM to read the repository.

```text
Git tracked files + dirty files
             |
             v
 compact structural analysis
             |
             v
       dependency graph
             |
   +---------+---------+
   |         |         |
 task      Git diff   Serena
 terms      seeds     evidence
   |         |         |
   +---------+---------+
             |
             v
      graph propagation
             |
             v
      token-budget filter
             |
             v
      compact repo map
```

Ranking favors task relevance first: path and symbol matches, words used inside a file's top-level code, and semantic hits. Russian task words are stemmed and translated through a small glossary (`скидка доставки` → `discount delivery`). A changed file gets a small boost on its own and a bigger one only when it is also relevant to the task, so unrelated work-in-progress no longer crowds the map. JS/TS extraction keeps only top-level and exported declarations (functions, classes, interfaces, types, enums, `export const`, top-level arrow functions, CommonJS exports). Ranking then spreads part of that importance to related modules. For example, changing `auth/service.go` can pull `token/store.go` into context because of the dependency edge even when the task never names that file.

The cache is stored at:

```text
.project-brain/cache/repomap.json
```

Unchanged tracked files reuse their Git blob metadata. Dirty and untracked source files are reanalyzed.

## Run as MCP server

```bash
./brain-core --root /path/to/project mcp
```

V2 MCP tools:

- `brain_status`
- `brain_context`
- `brain_repo_map`
- `brain_intent_create`
- `brain_intent_list`
- `brain_batch_create`
- `brain_telemetry` (`roles=true` for the per-role report)
- `brain_role_report`
- `brain_find_symbol`
- `brain_find_references`
- `brain_roles_list`
- `brain_role`
- `brain_route` (returns `tier: S|M|L` and `review: skip|light|strong`)
- `brain_developer_flow` (compact by default; `detail=full` for the whole plan)

The coding agent should talk to this stable surface instead of depending directly on Serena, SQLite or the local-model implementation.

## Developer-agent roles

Project Brain is the single source of the developer-agent roles every AI uses: `planner`, `designer`, `test-debugger`, `code-reviewer` and `deployer`. They live in an AI-neutral format in `internal/roles/defs/*.md` (embedded into `brain-core`): when to call the role, model tier (`strong` / `medium` / `fast`), capabilities (`read`, `edit`, `bash`, `deploy`, `web`, `browser`, `skill`), the `brain_*` tools it uses, and its instructions.

Any MCP client reads them with `brain_roles_list` and `brain_role(name, target?)`. Per-AI files are generated:

```bash
brain-core agents list
brain-core agents show planner --target codex
brain-core agents sync --target claude,codex --dry-run   # plan + unified diffs, writes nothing
brain-core agents sync --target claude,codex             # write
```

| Target | Writes | Tier mapping |
| --- | --- | --- |
| `claude` | `~/.claude/agents/<role>.md` (subagent; tools as Claude tool names, brain tools as `mcp__project-brain__brain_*`) | strong → `opus`, medium → `sonnet`, fast → `haiku` |
| `codex` | `~/.codex/agents/<role>.toml` (Codex custom agent: `name`, `description`, `developer_instructions`) and a managed roles block in `~/.codex/AGENTS.md` | `model_reasoning_effort` high / medium / low; the model is inherited |
| `kimi` | stub (reported as not implemented); implement `agentsync.Target` | — |

Sync only rewrites what it generated: every generated file carries a `# generated by project-brain … (sha256:…)` marker, and the `AGENTS.md` block sits between `<!-- BEGIN/END generated by project-brain: roles -->` comments. Unmarked files, hand-edited generated files and an `AGENTS.md` without the block are skipped; `--adopt` takes over unmarked files that already mean the same (and appends the block), `--force` overwrites anything with a role's name. Both keep a `*.bak-project-brain-<UTC>` backup. Set `BRAIN_ROLES_DIR` to use your own role directory instead of the built-in roles. Details: [docs/ROLES.md](docs/ROLES.md).

## Agent measurability

Every role run can be recorded in `.project-brain/brain.db` (table `role_runs`): role, AI client, project, duration, tokens, cost and the outcome — findings, then the orchestrator's verdict (accepted / fixed / refused).

- **Self-report.** Each role ends with `brain_role_report(role, client, session_id, findings, fixed, outcome, summary)` and a last line `PB-REPORT: findings=N fixed=N outcome=done`. A role never reports accepted/refused: judging the findings is the orchestrator's verdict.
- **Claude Code hook.** `brain-core telemetry record --claude-hook` reads a `SubagentStop` event from stdin, parses the subagent transcript (tokens per message id, cost by model, duration from timestamps, the `PB-REPORT` line) and merges it with the self-report of the same run (same role and client, within the run's time window, same `PB session_id` when the task names one; overlapping runs that cannot be told apart stay separate rather than merge wrongly). Only Project Brain roles are recorded; built-in subagents such as Explore are ignored. It always exits 0, so it never blocks a subagent. It writes to the same store as the session's `project-brain` MCP server: the hook cwd if it has `.project-brain`, else the git top level, else the nearest parent with `.project-brain`, else `$BRAIN_TELEMETRY_HOME` / `~/.local/state/project-brain`.

  ```json
  {
    "hooks": {
      "SubagentStop": [
        {"hooks": [{"type": "command", "command": "brain-core telemetry record --claude-hook"}]}
      ]
    }
  }
  ```

- **Verdict.** The orchestrator closes the loop with `brain_role_report(run_id or agent_id, accepted, fixed, refused)` or `brain-core telemetry verdict --role code-reviewer --accepted 3 --refused 1`.
- **Report.** `brain-core telemetry --roles [--json] [--global]` or `brain_telemetry(roles=true)`: runs, average time, tokens (cache reads included) and cost (left out when a model has no known price), findings, acceptance rate (accepted ÷ judged, over runs with a verdict), clients.
- **Manual record.** `brain-core telemetry record --role planner --client codex --duration-ms 40000 --input-tokens 12000 --findings 2` for clients without hooks.

### Task tiers

`brain_route` and `brain_developer_flow` classify every task as `tier: S|M|L` with `tier_reason`, from the task text (Russian and English) and, once known, the diff. The tiers match the global agent rules:

| tier | When | What the orchestrator does |
| --- | --- | --- |
| `S` | typo, text, style, one value; ≤1 file and ~20 lines | edits directly and runs the tests; no developer flow, no roles |
| `M` | 2–3 files or logic within one session | `brain_context(task, role=…)` with the small budget; roles by their own rules |
| `L` | DB schema, migrations, public API, architecture, several sessions, 3+ files with logic | full developer flow, `planner` (intent and batches), then review |

Sensitive work — auth, payments, prices, security, personal data, deploy — is at least `M`, sets `sensitive` and `require_strong_review`, and always gets `review: strong`. Words are matched as whole words or stems (`центр` is not `цена`).

An existing project that has not passed discovery still keeps local AI away (`hard_gate`, `discovery_required`), but that gate no longer raises risk or review: a typo in a brownfield repository is `tier: S`, `review: skip`.

`brain-core developer-flow` and `brain_developer_flow` return a compact answer by default: route, tier, review, an impact summary (top affected files, tests, config, user-dirty files) and the context markdown. `--full` / `detail=full` returns the whole plan with baseline, semantic evidence, context packet and mechanical steps. A tier-S task also gets the small role context budget and skips the semantic lookups.

### Proportional review

`brain_route` (and `route` inside `brain_developer_flow`) returns `review: skip|light|strong` with `review_reason`. The flag is final only after the change, when the diff is known. It is computed from risk, sensitivity and the size of the session's own diff (user-dirty files the session did not touch are excluded; pass `diff_lines` / `changed_files` to override):

| review | When | What the orchestrator does |
| --- | --- | --- |
| `skip` | only docs, or ≤15 lines in ≤2 files at low risk | no `code-reviewer`, project tests are enough |
| `light` | ordinary change, or diff unknown yet (`review_reason` says it is not decided) | reread own diff and run tests; `code-reviewer` only if unsure |
| `strong` | high risk, sensitive task (`sensitive`), sensitive paths (auth, migrations, CI, deploy config, `.env`), >300 lines or >8 files, medium risk with >100 lines | `code-reviewer` is mandatory |

Before the change (diff unknown) a tier-S task gets `skip`, a sensitive or high-risk task `strong`, everything else `light` with the reason "not decided yet".

The roles block written by `agents sync` explains the flag and the telemetry loop to every AI.

### State directory

`.project-brain/` is created with its own `.gitignore` containing `*`, so runtime state never shows up in `git status`. An existing `.gitignore` there is left untouched.

## Local models (disabled by default)

The local-model layer (Ollama worker, hardware policy, autotune, local routing) is **off by default**. With it off:

- the router never returns `local` or `local-verify`; AI work is routed to the strong model, mechanical cache/semantic answers still avoid AI;
- `brain_hardware*`, `brain_autotune*` and `brain_local_run` MCP tools are not registered;
- `hardware*`, `autotune*` and `local-run` CLI commands exit with an explanatory error;
- status/init do not probe hardware, and Ollama does not need to be installed.

To enable it, set in `.project-brain/config.v2.json`:

```json
"local_models_enabled": true
```

## Local AI contracts

`baml_src/brain.baml` defines typed contracts for:

- `ClassifyAndRoute`
- `ExecuteBoundedWorker`
- `RouteDecision`
- `WorkerEvidence`

The initial local client targets Ollama's OpenAI-compatible endpoint:

```text
http://127.0.0.1:11434/v1
qwen3.5:4b
```

BAML is the AI contract layer, not the systems runtime. Storage, MCP lifecycle, Git, repo-map and process supervision stay in Go.

## Strong/local execution philosophy

The strong model remains planner, architecture owner, risk owner and final verifier.

```text
strong model
   |
   +--> architecture/security/risky changes ----------> strong
   |
   +--> bounded summaries/docs/extraction --> local Qwen
                                                |
                                         compact evidence
                                                |
strong model <----------------------------------+
   |
selective verification
```

A local worker should return evidence, uncertainty and affected symbols. The strong model should spot-check relevant sources, diff and tests instead of repeating the entire local analysis.

## Context policy

Project Brain now compiles context from:

1. active intent state;
2. current Git diff and recent commits;
3. semantic symbols from Serena when available;
4. ranked repository structure under a strict token sub-budget;
5. eventually relevant ADRs, batches and documentation capsules;
6. eventually compact local-worker evidence packets.

Raw source should be loaded only when these layers are insufficient.

## Python reference MVP

The Python implementation remains usable while V2 reaches parity:

```bash
pip install -e '.[dev]'
brain init
brain index
brain context "task" --explain
brain delegate "task"
brain worker-run --task "summarize changed files"
brain telemetry
```

It includes incremental hashing, intents/batches, handoff capsules, local worker pooling and adaptive telemetry. It is a reference implementation, not the target runtime architecture.

## CI

Pull requests run two independent jobs:

```text
Go V2
  gofmt
  go test ./...
  go build ./cmd/brain-core

Python reference
  pytest
```

## Roadmap

1. Generated BAML Go client and native local-worker execution inside the core.
2. Python JSON/JSONL -> SQLite migration/import.
3. Context/cache/token-savings telemetry.
4. MCP warm-up/handoff resources and prompts.
5. Tree-sitter structural provider and optional SCIP provider.
6. ADR/batch/document retrieval in graph ranking.
7. Python MVP vs Go V2 benchmarks.
