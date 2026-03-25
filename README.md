# goautotest

A Go test generation tool that uses AST analysis to discover exported functions and AI to generate adversarial test inputs, then verifies behavior against golden JSON snapshots.

**The AI is a build-time dependency, not a runtime dependency.** Your CI runs `go test` — fast, deterministic, no API key needed.

## Table of Contents

- [The Problem](#the-problem)
- [How It Works](#how-it-works)
- [Quick Start](#quick-start)
  - [Install](#install)
  - [Authenticate](#authenticate)
  - [Set Up Pre-Commit Hook](#set-up-pre-commit-hook)
  - [Or Run Manually](#or-run-manually)
  - [Override Model or Backend](#override-model-or-backend)
- [Excluding Functions](#excluding-functions)
  - [Inline Directive](#inline-directive)
  - [.goautotestignore File](#goautotestignore-file)
- [What Gets Generated](#what-gets-generated)
- [Determinism](#determinism)
- [Batch Generation](#batch-generation)
- [Backends](#backends)
- [GitHub Actions](#github-actions)
- [Project Structure](#project-structure)
- [CLI Reference](#cli-reference)
- [Supported Types](#supported-types)

## The Problem

LLM-generated tests have a fundamental flaw: the model reads your function, mentally re-implements it, and writes inputs + expected outputs that are tautologically correct. The test is a mirror of the implementation, not an independent check.

goautotest solves this by **separating concerns**:

| Step | Who | What |
|------|-----|------|
| Pick adversarial inputs | AI (Claude, GPT-4o, etc.) | Boundary conditions, malformed data, unicode edge cases |
| Record expected outputs | Your actual code | Runs the function, captures real output to `.snap.json` |
| Verify on every CI run | `go test` | Compares current output to golden snapshot |

The AI never predicts outputs. It only picks interesting inputs.

## How It Works

```
                          ┌──────────────────────────────┐
  goautotest generate     │  1. go/ast + go/types walks  │
       ./...              │     your packages            │
                          │  2. Extracts exported func   │
                          │     signatures + types       │
                          │  3. Batches by package, sends │
                          │     to AI backend            │
                          │  4. AI returns adversarial   │
                          │     INPUTS (never outputs)   │
                          │  5. Renders _test.go files   │
                          └──────────────────────────────┘
                                       │
                                       ▼
                          ┌──────────────────────────────┐
  goautotest record       │  Runs generated tests with   │
       ./...              │  UPDATE_SNAPSHOTS=true       │
                          │  Captures actual outputs to  │
                          │  __snapshots__/*.snap.json   │
                          └──────────────────────────────┘
                                       │
                                       ▼
                          ┌──────────────────────────────┐
  go test ./...           │  Pure Go. No API calls.      │
  (CI)                    │  Compares output to golden   │
                          │  snapshots. Any behavioral   │
                          │  change = test failure.      │
                          └──────────────────────────────┘
```

## Quick Start

### Install

```bash
go install goautotest@latest
# or build from source
git clone <repo> && cd goautotest && go build -o goautotest .
```

### Authenticate

```bash
# OAuth login via GitHub Copilot (recommended — uses your existing subscription)
goautotest auth login

# Or set env vars directly
export ANTHROPIC_API_KEY=sk-ant-...    # Anthropic API
export GITHUB_TOKEN=ghp_...            # GitHub Models API
```

### Set Up Pre-Commit Hook

```bash
goautotest hook install
```

Now when you commit `.go` files, the hook automatically:
1. Checks which functions changed
2. Generates tests for stale/missing functions only
3. Records golden snapshots
4. Stages snapshot changes with your commit

### Or Run Manually

```bash
goautotest run ./...           # check → generate → record (all-in-one)
goautotest run --stage ./...   # same, plus git add snapshots

# Or step by step:
goautotest generate ./...      # AI picks adversarial inputs → _test.go files
goautotest record ./...        # run tests, capture real outputs → .snap.json
go test ./...                  # verify against snapshots
```

### Override Model or Backend

```bash
# Via flags
goautotest generate --model claude-opus-4 --backend copilot ./...

# Via env vars (ideal for GitHub Actions)
GOAUTOTEST_MODEL=claude-opus-4 GOAUTOTEST_BACKEND=copilot goautotest generate ./...

# Via persistent config
goautotest config set model claude-opus-4
goautotest config set backend copilot
```

## Excluding Functions

Some functions shouldn't be auto-tested — network calls, filesystem side effects, complex internal types. Two ways to exclude:

### Inline Directive

```go
//goautotest:skip
func PollForToken(ctx context.Context, clientID string, deviceCode string) (*Token, error) {
    // makes real HTTP calls — skip auto-testing
}
```

### `.goautotestignore` File

Glob patterns, like `.gitignore` but for function names:

```gitignore
# Network functions
*Token*
Request*
Poll*
GetCopilot*

# Filesystem side effects
SaveConfig
LoadConfig

# Complex internal types
*RenderTestFile*
```

Patterns match against function name, `Type.Method` qualified name, and `package/FuncName` paths. Files are searched up from the working directory (like `.gitignore`).

## What Gets Generated

For a function like:

```go
func Divide(a, b int) (int, int, error) {
    if b == 0 {
        return 0, 0, fmt.Errorf("division by zero")
    }
    return a / b, a % b, nil
}
```

goautotest produces a `divide_autotest_test.go` with adversarial inputs and a golden snapshot per test case:

```
__snapshots__/TestAutotest_Divide__basic_division.snap.json   → {"values": [3, 1]}
__snapshots__/TestAutotest_Divide__divide_by_zero.snap.json   → {"values": [0, 0], "error": "division by zero"}
__snapshots__/TestAutotest_Divide__min_int_edge.snap.json     → {"values": [-9223372036854775808, 0]}
```

Panics are caught and recorded as snapshot errors:

```json
{"error": "panic: runtime error: slice bounds out of range [:-1]"}
```

## Determinism

**Test execution is fully deterministic.** Generated `_test.go` files contain literal inputs. Golden `.snap.json` files contain real recorded outputs. `go test` is purely mechanical comparison — no RNG, no API calls.

**Test generation is NOT deterministic** — and doesn't need to be. The workflow:

```
goautotest generate ./...   ← AI picks inputs (may vary between runs)
goautotest record ./...     ← capture real outputs
go test ./...               ← must pass
git commit                  ← frozen truth
```

Each test file embeds a `goautotest:signature <hash>` for staleness detection.

## Batch Generation

Functions are batched by package — one API call per package instead of per function. This reduces token usage by ~4x (the prompt preamble is sent once, not per-function). Falls back to individual calls if batch parsing fails.

## Backends

| Backend | Auth | Default model | Best for |
|---------|------|--------------|----------|
| `copilot` | `goautotest auth login` | `claude-sonnet-4` | Local dev (uses Copilot subscription) |
| `github` | `GITHUB_TOKEN` env var | `openai/gpt-4o` | GitHub Actions |
| `anthropic` | `ANTHROPIC_API_KEY` env var | `claude-sonnet-4-20250514` | Direct API access |

Auto-detection priority: stored OAuth token > `GITHUB_TOKEN` > `ANTHROPIC_API_KEY`.

All config can be set via flags (`--model`, `--backend`), env vars (`GOAUTOTEST_MODEL`, `GOAUTOTEST_BACKEND`), or persistent config (`goautotest config set`).

## GitHub Actions

Snapshots are committed by the pre-commit hook. CI just regenerates the test files
(gitignored) and runs them against the committed snapshots:

```yaml
name: Tests
on: [push, pull_request]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: '1.23'
      - name: Generate test files
        run: go run . generate --force ./...
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
          GOAUTOTEST_BACKEND: github
          GOAUTOTEST_MODEL: openai/gpt-4o
      - run: go test ./...
```

No snapshot generation in CI. No commits from CI. The dev owns the snapshots via pre-commit.

## Project Structure

```
goautotest/
├── main.go                          # CLI entry point
├── .goautotestignore                # glob patterns to skip functions
├── cmd/
│   ├── root.go                      # cobra root command
│   ├── generate.go                  # AST walk → AI → _test.go (batched)
│   ├── record.go                    # go test with UPDATE_SNAPSHOTS=true
│   ├── check.go                     # staleness detection via signature hash
│   ├── run.go                       # all-in-one: check → generate → record → stage
│   ├── hook.go                      # pre-commit hook install/uninstall
│   ├── auth.go                      # OAuth device flow (login/status/logout)
│   └── config.go                    # persistent config (model, backend)
├── internal/
│   ├── analysis/
│   │   └── walker.go                # go/ast + go/types, skip directives, ignore patterns
│   ├── auth/
│   │   ├── oauth.go                 # GitHub OAuth device flow + Copilot token exchange
│   │   ├── store.go                 # token persistence (~/.config/goautotest/)
│   │   └── config.go                # persistent config storage
│   ├── generator/
│   │   ├── generator.go             # interface, batch prompt, JSON parsing
│   │   ├── copilot.go               # Copilot API backend (batch-enabled)
│   │   ├── anthropic.go             # Anthropic API backend
│   │   └── github_models.go         # GitHub Models backend (OpenAI-compatible)
│   ├── renderer/
│   │   ├── renderer.go              # Go template → _test.go files
│   │   └── renderer_test.go         # unit tests for rendering
│   └── snapshot/
│       └── snapshot.go              # golden file record/compare
└── testdata/examplepkg/             # example target package
    └── example.go                   # 4 exported functions for testing
```

## CLI Reference

```
goautotest auth login                Authenticate via GitHub OAuth device flow
goautotest auth status               Show current auth state
goautotest auth logout               Remove stored token

goautotest run [packages]            Check, generate, record in one step
  --stage                            Stage snapshot changes with git add

goautotest hook install              Install pre-commit hook
goautotest hook uninstall            Remove pre-commit hook

goautotest generate [packages]       Generate test files with AI-picked inputs
  --backend string                   Backend: copilot, github, or anthropic
  --model string                     Model override (default depends on backend)
  --force                            Regenerate even if signature hasn't changed

goautotest record [packages]         Run tests and capture golden snapshots
goautotest check [packages]          Check for stale or missing tests (exit 1 if stale)

goautotest auth login                Authenticate via GitHub OAuth device flow
goautotest auth status               Show current auth state
goautotest auth logout               Remove stored token

goautotest config set <key> <value>  Set persistent config (model, backend)
goautotest config get [key]          Show config values
```

## Supported Types

| Type | Input encoding | Notes |
|------|---------------|-------|
| Basic types (int, string, bool, float64, ...) | JSON literals | Direct mapping |
| Structs | JSON objects | Fields matched by json tags |
| Pointers | Value or `null` | `null` = nil pointer |
| Slices/arrays | JSON arrays | |
| Maps | JSON objects | |
| `context.Context` | Auto-injected | `context.Background()` |
| `*testing.T` | Auto-injected | Passed from test runner |
| `error` return | Captured | Error string stored in snapshot |
| Interfaces, funcs, channels | `nil` | Skipped in input generation |
| Method receivers | Scaffold | `t.Skip` with TODO comment |

## License

MIT
