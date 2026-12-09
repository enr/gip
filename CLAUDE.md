# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
# Build binary to bin/gip (uses vendored deps + ldflags for version info)
./.sdlc/build

# Run tests only (no linting)
go test -mod vendor ./...

# Run a single test
go test -mod vendor -run TestName ./cmd/gip/
go test -mod vendor -run TestName ./lib/core/

# Build without version injection (fast iteration)
go build -mod vendor ./...

# Full quality check (lint, fmt, vet, goimports, gocyclo, tests) — requires external tools
./.sdlc/check
```

All builds use `-mod vendor`; the `vendor/` directory is committed.

## Architecture

The binary lives in `cmd/gip/` (package `main`). The library lives in `lib/core/`.

### `lib/core/`

- **`runcmd.go`** — `runcmdWrapper` interface + `defaultGitWrapper` that executes the `git` binary. The interface exists solely for test injection: `stubs_test.go` provides `mockGitWrapper` and `newTestGit`.
- **`git.go`** — `GitCommands` struct. Every public method (Clone, Pull, Status, Fetch, CurrentBranch) calls `executor.exec(runcmdWrapperRequest{})` and synchronises output through `outputMu sync.Mutex` before calling `ui.Title`/`ui.Lifecycle`. `Status` also returns the porcelain output; `Head`/`CountCommits` let `pull --json` report what changed. Failures are printed inline by `showFailure` ("git <op> failed (exit status N)" + stderr), once.
- **`exec.go`** — `CommandRunner` for arbitrary shell commands (used by `gip exec`). Same mutex-guarded output pattern as `GitCommands`; `Run` returns an `ExecResult` (stdout, stderr, exit code, `-1` when not started or killed).

### `cmd/gip/`

| File | Responsibility |
|---|---|
| `main.go` | App setup, global flags, `app.Before` hook that sets package-level vars |
| `commands.go` | Command definitions and `doX` handler functions |
| `utils.go` | Config file cascade, YAML/JSON parsing, project model, `filterByTag` |
| `tracker.go` | `tracker` struct, JSON types, progress bar, summary/JSON output |
| `check.go` | `check` command: read-only verification of the configuration (paths, remotes vs `repository`, shared dirs, branches; disabled projects only for local work via `checkDisabledProject`, reported when they have some; `--remote` runs `GitCommands.LsRemote`), own JSON shape |
| `output.go` | Output hygiene: `colorEnabled` (TTY, `NO_COLOR`, `FORCE_COLOR`), `ansiStripWriter` for the clui writers, `hoistGlobalFlags` (global flags accepted after the command), `moveFlagsBeforeArgs` (flags after the positional argument of `init`), `commandNotFound` (exit 2 + suggestion), `errorSummaryLine`/`errorHint` (one line per failed project; hints in the `errorHints` table, most specific first) |
| `exitcodes.go` | Exit statuses (`exitOK` 0, `exitFailure` 1, `exitUsage` 2 via `usageErrorf` for configuration/flag errors), skip reason constants (`missingReason(dir)` picks "directory does not exist" / "not a git repository") and `skipKindOf` (missing/protected/filtered; skipped = not looked at or not touched, a clean repo is OK), `strictResult` (`--strict`: missing → error, applied in `tracker.record`) |
| `commands.go` (init) | `doInit` → `initScanDir`, `confirmOverwrite` (no prompt without a TTY: exit 2), `initEntries`, `portablePaths`/`portableLocalPath` (relative to the output file, else `~/`, else absolute), `writeInitConfig` (`-o -` = stdout) |
| `unmerged.go` | `unmerged` command: table/JSON of the branches not merged into the default branch (`unmergedOptions`: `--into`, `--local`/`--remote`/`--only-local`, `--older-than`, `--exclude` globs via `globRegexp`, configured `branches` excluded; base: `--into`, else `default_branch`), backed by `GitCommands.UnmergedBranches` (`lib/core/unmerged.go`: base resolution, local/remote pairing, `rev-list --cherry-pick` counts) and `FetchPrune` for `--fetch` |
| `results.go` | Command data for `--json`: `parsePorcelain` (status files), `pullInfo`/`readPullInfo` (HEAD before/after a pull) |
| `filters.go` | `gitStateFilter` (`--dirty/--behind/--ahead/--unsynced`, the only place the match rule lives) and `repoState` (`readRepoState` wraps `GitCommands.StatusInfo`) |

**Package-level globals** (`main.go`): `ui *clui.Clui`, `ignoreMissingDirs`, `quietMode`, `noopMode`, `jsonMode`, `strictMode`. All goroutines read these after `app.Before` sets them; they are never written after that.

### Command execution pattern

Every parallel command follows the same structure:

```go
t := newTracker(len(projects))
sem := make(chan struct{}, jobs)   // semaphore limits concurrency
var wg sync.WaitGroup
for _, project := range projects {
    project := project             // capture loop var
    wg.Add(1); sem <- struct{}{}
    go func() {
        defer wg.Done(); defer func() { <-sem }()
        // resolve path → check noopMode → opContext(c) → git call → t.record(opResult{...})
    }()
}
wg.Wait()
if jsonMode { t.printJSON("cmd", warnings) } else { t.printSummary(c.Bool("errors-last"), c.Bool("show-skipped")) }
return buildError(t.errors())
```

`opContext(c)` returns a `context.WithTimeout` when `--timeout` is set. Errors raised before the loop (configuration, flags, arguments) use `usageErrorf` (exit 2); commands without positional arguments get `rejectArgs` as `Before` hook (set in `init` in `commands.go`); `gitUnavailable` wraps `core.NewGit` errors; `warnMissingDir(name, path)` tells a missing directory from a non-git one; skip reasons use the constants of `exitcodes.go` so `skipKindOf` can classify them.

### Output modes

- **Normal**: `clui` Title/Lifecycle go to stdout, Warnf/Errorf to stderr (warnings stay visible in `--quiet`/`--json`); progress bar overwrites stderr. ANSI colors only where `colorEnabled` allows it (per stream). The final error list (`trackerError` → `buildError`) has one line per project via `errorSummaryLine`.
- **`--quiet`**: clui verbosity → Low; only the summary line is printed.
- **`--json`**: clui verbosity → Low (suppresses inline output); `tracker.printJSON` emits a single JSON envelope after `wg.Wait()`.
- **`--noop`**: skips all git calls; `tracker.printNoop` writes `[DRY-RUN]` lines.

`homeDir()` (`utils.go`) is what `~` means everywhere: `$HOME`/`%USERPROFILE%` via `os.UserHomeDir`, falling back to the account's home.

### Config file cascade (`utils.go` → `defaultConfigurationFilePath`)

1. `-f/--file` flag
2. `GIP_FILE` environment variable
3. `.gip` in current working directory
4. `~/.gip`

### `gipProject` model

```go
type gipProject struct {
    Name       string
    Repository string
    LocalPath  string
    PullPolicy string   // "", "never", "always"
    Tags       []string // optional; used by --tag filter (OR logic, comma-separated)
    Branches   []string // optional; extra branches reported by status and fast-forwarded by pull (cmd/gip/branches.go)
    DefaultBranch string // optional; base branch of unmerged (--into overrides it), verified by check (defaultBranch() drops invalid values)
    Disabled   bool     // optional; excluded by filterDisabled from every command (list --all shows it)
}
```

`projectsList` returns `([]gipProject, []string, error)` — the second return is collected warnings (empty name, empty local_path, bad pull_policy, invalid branches, invalid default_branch, missing repository, spaces trimmed by `trimProject`); duplicate names are an error. String fields are trimmed at load, before validation.

### Tracker / JSON output

`tracker` accumulates `opResult` values (one per project). Fields: `project`, `localPath`, `status` (opOK/opError/opSkipped), `err`, `reason`, `branch`, `state *repoState` (sync/dirty, nil when not read), `commitMsg`/`commitDate`, plus tag fields (`tagSet`, `lastTag`, `commitsSinceTag`, `tagDate`, `unreleased`) set by `releases`, and the command results reported by `--json` (`files []statusFile` from `parsePorcelain` for status/statusfull, `execRes *core.ExecResult` for exec, `pull *pullInfo` for pull; `cmd/gip/results.go`) (`cmd/gip/releases.go`, backed by `GitCommands.LatestTag`; `--fetch` runs `GitCommands.FetchTags` first). At the end:
- `printSummary(errorsLast, showSkipped bool)` — summary line with ANSI color (TTY only), then `skipNotes` (missing/protected projects named, unless `--show-skipped` or `--quiet`).
- `printJSON(command, warnings)` — single JSON object: `schema_version` (`jsonSchemaVersion`; bump it only when a field is removed or changes meaning), `command`, `timestamp`, `projects[]` (sorted by name; built by `opResult.toJSON`, sync/dirty in the `state` object), `summary{total,ok,errors,skipped,skipped_by,duration_ms}` (counts from `tracker.counts`, shared with the text summary), `warnings[]`.

`list` uses a separate `listOutputJSON` / `listProjectJSON` shape (includes repository, policy, provider, tags, missing, disabled, error, state); `check` has its own `checkOutputJSON`. All three carry `schema_version`.

## Testing

Tests live alongside source (`_test.go`).

`lib/core`: `stubs_test.go` provides `mockGitWrapper` (records `requests`; answers from `results` in order, then `result`, else an empty success), `newTestGit(t, mock)` (GitCommands with output captured in memory) and the `success`/`failure` result builders. `TestMain` (`testmain_test.go`) isolates the real git from the developer's configuration.

`cmd/gip`: `testmain_test.go` holds the shared infrastructure:
- `TestMain` isolates the environment (`GIT_CONFIG_GLOBAL=os.DevNull`, `GIT_CONFIG_NOSYSTEM`, fixed identity, empty `HOME`, no `GIP_FILE`/`NO_COLOR`/`FORCE_COLOR`) and builds the gip binary **once** (`gipBinary(t)`).
- `installFakeGit(t, fakeGitRules{...})`: the test binary itself, linked as `git` first in `PATH`, answers per subcommand (stdout, stderr, exit, sleep, or `Real` to pass through to the real git) and logs every run; `calls(t, sub)` and `maxConcurrent(t, sub)` let tests check what ran, where, and in parallel. Portable (no shell scripts), no wall-clock oracle.
- `writeConfig(t, path, gipProject...)` / `makeConfig(t, path, dirs...)` / `project(name, dir)` write configurations with the YAML encoder.
- `runGipIn`, `expectExit(t, code, args...)` (exact exit status), `decodeCommandJSON`, `mustProject`, `projectsByName` (typed JSON: `commandOutputJSON`, `projectJSON`), `runGit` (real git, never the fake).
- `withTestGlobals(t)` resets the package globals (`ui`, `strictMode`, `quietMode`, ...) and restores them at the end of the test; `newTestTracker` (`tracker_test.go`) writes the summary/JSON to a buffer (`tracker.out`).

`go test ./...` covers in-process code only; the binary runs in subprocesses. `GIP_E2E_COVERDIR=<dir> go test -mod vendor ./cmd/gip` builds it with `-cover` and collects its coverage there (`go tool covdata percent -i=<dir>`). `.sdlc/check` runs the suite with `-race`.

Version variables (`core.Version`, `core.GitCommit`, `core.BuildTime`) are injected via `-ldflags` at build time; their zero values are empty strings, which is fine for tests.
