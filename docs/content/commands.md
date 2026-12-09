---
title: Commands
description: Full reference for all gip commands with flags and examples
weight: 3
---

| Command | Aliases | Description |
|---------|---------|-------------|
| [`status`](#status--statusfull) | `s` | Modified files in each project |
| [`statusfull`](#status--statusfull) | `sf` | Modified and untracked files, plus repos out of sync |
| [`list`](#list) | `ls` | Registered projects with branch and sync status |
| [`pull`](#pull) | | `git pull` (or `git clone` for missing repos) |
| [`fetch`](#fetch) | | `git fetch --all --prune` |
| [`branch`](#branch) | `br` | Current branch of each project |
| [`releases`](#releases) | `r`, `rel` | Latest tag and commits made after it |
| [`unmerged`](#unmerged) | `um` | Branches, local and remote, not merged into the default branch |
| [`exec`](#exec) | | Arbitrary command in each project directory |
| [`check`](#check) | | Verify the configuration against the disk and the remotes |
| [`init`](#init) | | Generate a configuration file from existing clones |
| [`completion`](#completion) | | Shell completion script |

Projects with `disabled: true` are excluded from every command: gip never pulls, fetches, clones or runs commands in them. `list --all` shows them, and [`check`](#check) reports the ones holding local work. See [Flags & Output](/gip/flags/) for the flags shared by all commands.

## status / statusfull

`status` runs `git status --porcelain --untracked-files=no` on all managed projects and prints the modified files of each one.

`statusfull` also shows untracked files and reports the repositories that are out of sync with their upstream: a project that is clean but ahead, behind or without upstream gets a line with its sync state (`<path>  ↑2`), and a project that is clean and in sync prints nothing and counts as OK (with `--json`: `"files": []` and its `state`). When a git-state filter (`--dirty`, `--behind`, `--ahead`, `--unsynced`) is given, `statusfull` behaves like `status` plus untracked files.

Both commands also report the extra `branches` configured for a project (see [Extra branches](/gip/configuration/#extra-branches)).

```bash
gip status
gip statusfull

# only work-tagged repos, errors grouped at the bottom
gip status --tag work --errors-last

# only repos with uncommitted changes
gip status --dirty

# ignore repos whose directory does not exist
gip -m status
```

## list

List all registered projects in an aligned table showing name, current branch, sync status, local path, pull policy, detected provider and, when at least one project has tags, tags. Branch and sync status are read with one `git status` call per repository (in parallel, `-j`/`-t` apply).

```bash
gip list
gip list --tag personal
gip list --all        # include projects with disabled: true
gip --json list
```

Example output:

```text
NAME      BRANCH  STATUS   PATH                         POLICY   PROVIDER    TAGS
frontend  main    synced   ~/projects/frontend          default  github.com  work, js
dotfiles  main    synced*  ~/dotfiles                   default  github.com  personal
legacy    —       —        ~/projects/legacy (missing)  never    github.com  —
```

- `synced*` means in sync with upstream but with uncommitted changes.
- Missing directories are marked `(missing)`, paths that cannot be resolved `(ERROR)`, disabled projects `(disabled)`.
- A repository whose state cannot be read shows `ERROR` in STATUS; the error is printed on stderr and gip exits with status 1.
- `list` has no summary line and does not accept `--errors-last` or `--show-skipped`.

| Flag | Description |
|------|-------------|
| `-a, --all` | Include projects with `disabled: true` |
| `--extended` | Add the DIRTY column |
| `--tag`, `--dirty`, `--behind`, `--ahead`, `--unsynced`, `-j`, `-t` | As for the [parallel commands](/gip/flags/#parallel-command-flags) |

### Extended list (`--extended`)

Add `--extended` to include the working-tree dirty indicators as well.

```bash
gip list --extended
gip list --extended --tag work
```

Example output:

```text
NAME        BRANCH    STATUS    DIRTY  PATH                    POLICY    PROVIDER
frontend    main      synced    —      ~/projects/frontend     default   github.com
backend     dev       ↑2        +*     ~/projects/backend      default   github.com
dotfiles    main      ↓1        —      ~/dotfiles              default   github.com
infra       main      ↑1↓3      *      ~/work/infra            default   github.com
```

**STATUS** colour coding (TTY only):

| Value | Meaning | Colour |
|-------|---------|--------|
| `synced` | Branch is up to date with upstream | Green |
| `↑N` | N commits ahead of upstream | Magenta |
| `↓N` | N commits behind upstream | Yellow |
| `↑N↓M` | Diverged — N ahead, M behind | Red |
| `local-only` | Branch never pushed: no upstream and no remote branch with the same name | White |
| `no-upstream` | Branch on the remote under the same name, but not tracked (`git branch -u`) | White |
| `upstream-gone` | Upstream configured but deleted on the remote | White |
| `detached` | Detached HEAD: no branch to track | White |

In `list`, `synced*` marks a repo in sync with its upstream but with uncommitted changes.

**DIRTY** symbols: `+` staged · `*` unstaged · `?` untracked · `$` stash present · `—` clean

### Filtering by git state

```bash
# only repos with uncommitted changes
gip list --dirty

# only repos behind their upstream (run gip fetch first)
gip list --behind

# combine
gip list --dirty --extended
```

When a filter is active, missing directories and repositories whose state cannot be read are left out of the table; the latter are still reported as errors.

With `--json` the output has no `summary`. Each entry has `name`, `local_path` (resolved), `repository`, `policy`, `provider` and `tags`; `missing` and `disabled` appear when `true`, `error` when the path or the repository state cannot be read; `provider` is empty when it cannot be detected; `branch` and the [`state` object](/gip/flags/#the-state-object) appear when the repository could be read, with or without `--extended`:

```json
{
  "schema_version": 2,
  "command": "list",
  "timestamp": "2025-05-15T10:30:00Z",
  "projects": [
    {
      "name": "frontend",
      "local_path": "/home/user/projects/frontend",
      "repository": "https://github.com/org/frontend.git",
      "policy": "default",
      "provider": "github.com",
      "tags": ["work", "js"],
      "branch": "main",
      "state": {
        "upstream": true, "ahead": 2, "behind": 0,
        "dirty": true, "staged": true, "unstaged": true, "untracked": false, "stashed": false
      }
    }
  ],
  "warnings": []
}
```

## pull

Run `git pull` on managed projects.

- Projects whose `local_path` does not exist are **skipped**, unless `pull_policy: always` is set or `-a/--all` is given, in which case `git clone <repository> <local_path>` is performed.
- Projects with `pull_policy: never` are always skipped, even with `--all`.
- Projects with uncommitted changes are skipped unless `--force` is given; if the check itself fails the project is reported as an error and not pulled. For the same reason `--dirty` requires `--force`.
- Extra `branches` are fast-forwarded too (see [Extra branches](/gip/configuration/#extra-branches)).
- `pull` takes no positional arguments.

| Flag | Description |
|------|-------------|
| `-a, --all` | Also clone the projects whose directory is missing (except `pull_policy: never`) |
| `--force` | Pull even when the working tree has uncommitted changes |

```bash
gip pull
gip pull --tag work -j 8
gip pull -a           # also clone every missing repo
gip --noop pull       # preview what would be done
gip pull --show-skipped  # list which projects were skipped, and why

# only pull repos that are behind their upstream
gip pull --behind
```

## fetch

Run `git fetch --all --prune` on all managed projects without merging into the working tree. Projects with `pull_policy: never` and missing directories are skipped; missing repositories are never cloned.

```bash
gip fetch
gip fetch -j 8 -t 60
gip fetch --tag work

# fetch only repos with local changes (unusual, but supported)
gip fetch --dirty
```

## branch

Show the current branch for every project in an aligned table.

```bash
gip branch
gip branch --tag work
gip --json branch
```

Example output:

```text
NAME        BRANCH         PATH
frontend    main           ~/projects/frontend
backend     feature/auth   ~/projects/backend
infra       (detached)     ~/work/infra
```

Repositories in detached HEAD state show `(detached)` as the branch name. Repositories whose directory does not exist show `(missing)` (omitted when a git-state filter is active). The table is followed by the usual summary line.

### Extended branch view (`--extended`)

Add `--extended` for a richer table that includes upstream sync status, working-tree dirty indicators, and the last commit subject and relative date.

```bash
gip branch --extended
gip branch --extended --tag work
```

Example output:

```text
NAME        BRANCH    STATUS    DIRTY  COMMIT                       DATE        PATH
frontend    main      synced    —      chore: bump deps             3 days ago  ~/projects/frontend
backend     dev       ↑2        +*     feat: add auth endpoint      2 hours ago ~/projects/backend
dotfiles    main      ↓1        —      docs: update README          1 week ago  ~/dotfiles
infra       main      ↑1↓3      *      fix: terraform state         5 days ago  ~/work/infra
```

See the [list --extended](#extended-list---extended) section above for the STATUS colour legend and DIRTY symbol reference.

### Filtering by git state

```bash
# only repos with uncommitted changes
gip branch --dirty

# only repos behind their upstream (run gip fetch first)
gip branch --behind

# combine filters with extended view
gip branch --dirty --extended
gip branch --behind --extended
```

With `--json`, each entry has a `branch` field; with `--extended` (or a git-state filter) it gains the [`state` object](/gip/flags/#the-state-object), and with `--extended` the commit fields:

```json
{
  "schema_version": 2,
  "command": "branch",
  "timestamp": "2025-05-15T10:30:00Z",
  "projects": [
    {
      "name": "backend",
      "local_path": "/home/user/projects/backend",
      "status": "ok",
      "branch": "dev",
      "state": {
        "upstream": true, "ahead": 2, "behind": 0,
        "dirty": true, "staged": true, "unstaged": true, "untracked": false, "stashed": false
      },
      "commit_msg": "feat: add auth endpoint",
      "commit_date": "2 hours ago"
    }
  ],
  "summary": { "total": 1, "ok": 1, "errors": 0, "skipped": 0, "skipped_by": { "missing": 0, "protected": 0, "filtered": 0 }, "duration_ms": 45 },
  "warnings": []
}
```

## releases

Show, for every project, the latest tag reachable from the checked-out branch and how many commits were made after it. Projects with commits after their latest tag are candidates for a new release.

```bash
gip releases
gip releases --pending          # only projects with unreleased commits
gip r --pending                 # same, using the short alias (also: rel)
gip releases --tagged           # hide projects never tagged
gip releases --tagged --pending # tagged projects with unreleased commits
gip releases --min 5            # only projects with at least 5 unreleased commits
gip releases --match 'v*'       # only consider tags matching a glob
gip releases --fetch --pending  # fetch tags from the remotes first
gip releases --pending --tag work
gip --json releases --pending
```

Example output:

```text
NAME        TAG           COMMITS  TAG DATE      BRANCH  PATH
backend     v1.4.0        7        3 weeks ago   main    ~/projects/backend
dotfiles    (none)        42       —             main    ~/dotfiles
frontend    v2.0.1        0        2 days ago    main    ~/projects/frontend
scratch     (no commits)  —        —             —       ~/projects/scratch
```

- Both annotated and lightweight tags are considered. The tag is looked up from `HEAD`, so the result depends on the checked-out branch, shown in the BRANCH column.
- `COMMITS` is the number of commits after the tag; for a project that was never tagged (`(none)`) it is the total number of commits.
- `(no commits)` marks a repository without any commit; `(missing)` a missing directory.
- `--pending` keeps only projects with commits after the latest tag, or never tagged; the others are reported as skipped.
- `--tagged` keeps only projects with at least one tag (hides `(none)` and `(no commits)`); combined with `--pending` it lists the tagged projects with commits after their latest tag.
- `--min <n>` keeps only projects whose `COMMITS` is at least `n`: commits after the latest tag, or total commits for a project never tagged. Add `--tagged` to leave out the projects never tagged. `--min 1` is equivalent to `--pending`; `--min 0` (the default) disables the filter.
- Only local refs are read. `--fetch` runs `git fetch --all --tags` in each project before reading the tags, so tags pushed by someone else are seen too (a fetch failure is reported as an error for that project); alternatively run `gip fetch` first. Local tags missing on the remotes are kept. A fetched tag shows up only once its commit is part of the checked-out branch: if the tag is on commits not pulled yet, run `gip pull` (with `--fetch`, `--behind` also reflects the freshly fetched state).
- A warning is printed when a project has tags that come after its latest reachable tag but are not part of the checked-out branch, e.g. a release tag left on a commit that was rebased or squashed before being merged: `COMMITS` is then counted from an older tag. Move the tag onto the merged commit (`git tag -f`) to fix it. In `--json` output these tags are listed in `unreachable_tags`.
- The usual `--dirty`, `--behind`, `--ahead` and `--unsynced` filters are supported. With any filter (including `--pending`/`--tagged`/`--min`) missing directories are left out of the table.

### How the latest tag is chosen

gip relies on `git describe --tags --long`: the "latest" tag is the **closest tag in the history of `HEAD`**, not the most recent by date or the highest version number.

- Only tags reachable from `HEAD` count. A tag created on a branch not merged into the checked-out one (e.g. `v1.0.1` on a maintenance branch) is ignored until that branch is merged.
- Among reachable tags, the one with the fewest commits between it and `HEAD` wins. Version numbers are not compared: if `v9.0.0` is further back in history than `v1.0.0`, `v1.0.0` is reported.
- When several tags point to the same commit, annotated tags win over lightweight ones, and the most recent annotated tag (by tagger date) wins among them.
- `COMMITS` is the number of commits in `HEAD` not reachable from the tag (`git rev-list --count <tag>..HEAD`), merge commits included.
- `--match <glob>` restricts the candidates, e.g. `--match 'v*'` to ignore non-release tags such as `nightly` or `deploy-*`.

With `--json`, each project entry gains tag fields (`commits_since_tag` is always present, `0` included, when the repository has commits):

```json
{
  "name": "backend",
  "local_path": "/home/user/projects/backend",
  "status": "ok",
  "branch": "main",
  "last_tag": "v1.4.0",
  "commits_since_tag": 7,
  "tag_date": "3 weeks ago",
  "unreleased": true
}
```

## unmerged

Show the branches, local and on the remote, whose commits are not in the default branch: work that risks being forgotten. One row per branch; projects without unmerged branches print nothing.

```bash
gip unmerged
gip um --local                          # only branches that exist locally
gip unmerged --only-local               # only branches whose commits are nowhere else
gip unmerged --older-than 30            # only branches idle for more than 30 days
gip unmerged --exclude 'dependabot/*,renovate/*'
gip unmerged --into develop --tag gitflow  # or default_branch: develop in the configuration
gip unmerged --fetch                    # git fetch --all --prune first
gip --json unmerged --only-local
```

Example output:

```text
NAME     BRANCH                   COMMITS  WHERE               LAST COMMIT   INTO
backend  feature/login (current)  3        local, origin ↑1    2 hours ago   origin/main
backend  old-spike                12       origin              8 months ago  origin/main
backend  fix-typo                 1        local only          3 weeks ago   origin/main
infra    tf-upgrade               4        local, origin gone  2 months ago  origin/main

4 unmerged branches in 2 projects
```

`COMMITS` counts the commits not in the default branch. `WHERE` says where the branch lives, which is what decides the risk:

| WHERE | Meaning | What to do |
|-------|---------|------------|
| `local, origin` | pushed; `↑n`/`↓n` when the local branch is ahead/behind the remote one | merge it, or delete it when abandoned |
| `local only` | never pushed: the commits exist only on this machine | push it, or delete it |
| `local, origin gone` | the remote branch was deleted, usually after a squash merge on GitHub/GitLab | check that the work is in the default branch, then `git branch -D` |
| `origin` | on the remote only | merge it or delete it on the remote |

- A local branch and the remote branch it tracks (or the remote branch with the same name, when it has no upstream or tracks the default branch, as after `git checkout -b x origin/main`) are one row. A local branch tracking a branch of another remote (a fork's `upstream`) shows that remote in `WHERE`, e.g. `local, upstream ↑1`: its commits are pushed there, so it is not `local only`. `(current)` marks the checked-out branch.
- **Default branch** (the `INTO` column): `--into <branch>`, else the project's [`default_branch`](/gip/configuration/#fields), else the branch `origin/HEAD` points to (set by `git clone`; `git remote set-head origin --auto` sets it for other repositories), else `main`, else `master`. `--into` also accepts the form printed in `INTO` (`origin/main`). When the branch does not exist the project is skipped as `missing`: named after the summary, an error with `--strict`; without `--into` a warning also suggests setting `default_branch`. `--into` applies to every project, so the ones that lack that branch are listed as skipped too. The remote-tracking branch (`origin/main`) is used when it exists, else the local one.
- **Merged** means: the last commit of the branch is in the default branch, locally or on the remote; or each of its commits has an equivalent change there (rebase merges, cherry-picks: `git rev-list --cherry-pick`). A branch merged locally but not pushed yet therefore counts as merged (`statusfull` shows the default branch ahead).
- **Squash merges cannot be recognised** from the history: the branch keeps commits that are not in the default branch. Hosting services usually delete the branch after the merge, so after a fetch with prune its local copy shows as `local, origin gone`.
- Only the branches of `origin` (or of the only remote, when it has another name) are read, from local refs: run `gip fetch` first, or pass `--fetch` (`git fetch --all --prune`, skipped for projects with `pull_policy: never`; a failure is reported as an error for that project).
- The branches listed in the project's `branches` (see [Extra branches](/gip/configuration/#extra-branches)) are long-lived and never reported; `--exclude` leaves out others by name (`*` matches any sequence, `/` included).
- The exit status does not depend on the branches found: 0 unless a project fails.

| Flag | Description |
|------|-------------|
| `--into <branch>` | The branch the others must be merged into, for every project (default: see above) |
| `--local` | Only branches that exist locally |
| `--remote` | Only branches that exist on the remote |
| `--only-local` | Only branches that exist locally and nowhere else (`local only`, `local, origin gone`) |
| `--older-than <days>` | Only branches whose last commit is older than `days` days |
| `-x, --exclude <glob>` | Leave out branches matching the glob (comma-separated and/or repeated) |
| `--fetch` | Run `git fetch --all --prune` before reading the branches |
| `--tag`, `--dirty`, `--behind`, `--ahead`, `--unsynced`, `-j`, `-t` | As for the [parallel commands](/gip/flags/#parallel-command-flags) |

With `--json`, each project read gains `into` and `unmerged_branches` (`[]` when there are none):

```json
{
  "name": "backend",
  "local_path": "/home/user/projects/backend",
  "status": "ok",
  "into": "origin/main",
  "unmerged_branches": [
    {
      "name": "fix-typo",
      "local": true,
      "only_local": true,
      "commits": 1,
      "last_commit_date": "2026-11-18T10:02:11+01:00",
      "last_commit": "3 weeks ago"
    },
    {
      "name": "feature/login",
      "local": true,
      "remote": "origin/feature/login",
      "remote_name": "origin",
      "checked_out": true,
      "ahead": 1,
      "commits": 3,
      "last_commit_date": "2026-12-09T08:40:00+01:00",
      "last_commit": "2 hours ago"
    }
  ]
}
```

`remote_name` is the remote of `remote` (or of the deleted upstream); `upstream_gone` is `true` for `local, origin gone`; `ahead`/`behind` compare the local branch with `remote`. `--only-local`, `--older-than` and the other branch filters apply to the JSON list too.

## exec

Execute an arbitrary command inside every project directory. Use `--` to separate gip flags from the command and its arguments. The command is executed directly, not through a shell: to use pipes, redirections or variables wrap it, e.g. `gip exec -- sh -c 'git log -1 | cat'`.

```bash
gip exec -- git fetch --prune
gip exec -- git log --oneline -5
gip exec -j 8 -- make test
gip exec --tag work -- git remote -v
gip --noop exec -- git reset --hard origin/main

# run a command only in repos with uncommitted changes
gip exec --dirty -- git stash
```

The command is run in the `local_path` of each project (missing directories are skipped, or reported as errors with `--strict`). stdout and stderr of every invocation are collected and printed in a synchronised block so output from different projects does not interleave. A non-zero exit status is reported as an error for that project, and gip exits with status 1.

## check

Verify the configuration without changing anything. Every enabled project (filtered by `--tag`) is checked and the problems are listed by project, followed by a summary line:

```
website  /home/me/Projects/website
  [ERR]  no remote points to repository https://bitbucket.org/me/website.git (found: origin https://github.com/me/site.git)
tools  /opt/tools
  [WARN] branch master has no upstream and was never pushed
─────────────────────────────────────────
OK: 36   Errors: 1   Warnings: 1   Duration: 0.1s
```

| Check | Severity |
|-------|----------|
| `local_path` cannot be resolved (e.g. unset environment variable) | error |
| `local_path` is not a directory, or not a git repository | error |
| No remote points to `repository` | error |
| Two projects share the same `local_path` | error |
| `repository` not reachable (`--remote` only) | error |
| `local_path` missing (not cloned yet: `gip pull -a` clones it) | warning |
| Detached HEAD, or checked-out branch without upstream | warning |
| A branch listed in `branches` does not exist locally or has no upstream | warning |
| `default_branch` exists neither locally nor on the remote | warning (error with `--strict`) |
| `repository` needs credentials gip cannot provide (`--remote` only) | warning |
| Disabled project with local work: uncommitted changes (untracked files included), stash entries, commits not pushed on the checked-out branch, or a checked-out branch never pushed | warning (error with `--strict`) |

Disabled projects get only the last check: gip does not touch them, so work left there is easy to forget. They appear in the report, marked `(disabled)`, only when they hold local work; a missing directory or a path that is not a git repository is not reported, since disabled projects are often not cloned on every machine.

```
old-site (disabled)  /home/me/Projects/old-site
  [WARN] disabled project with local work: uncommitted changes, main has 2 commits not pushed
```

Remote URLs are compared ignoring protocol, user, port, case and a trailing `.git` or `/`: `https://github.com/me/gip` and `git@github.com:me/gip.git` name the same repository. Any remote may match, not only `origin`. Problems found while reading the configuration (see [Configuration](/gip/configuration/)) are printed as warnings before the report.

With `--remote` each repository is contacted with `git ls-remote` (network access, no change). A request for credentials is reported as a warning: hosts answer a missing private repository the same way, so its existence cannot be told.

gip exits with status 1 when at least one error is found; warnings do not change the exit status. With `--strict` a missing directory or extra branch, and local work in a disabled project, are errors instead of warnings, so `gip --strict check` fails on any configured path that does not exist.

| Flag | Description |
|------|-------------|
| `-r, --remote` | Also check that each repository is reachable (`git ls-remote`) |
| `--tag <tags>` | Check only the projects with one of the tags; shared directories are still looked for among all enabled projects |
| `-j, --jobs <n>` | Maximum number of repositories checked concurrently, 1–32 (default: 4) |
| `-t, --timeout <seconds>` | Per-project timeout in seconds; 0 means no timeout (default: 0) |

```bash
gip check
gip check --remote -j 8 -t 30
gip --json check | jq '.projects[] | select(.status != "ok")'
```

With `--json` the envelope has `schema_version`, `command`, `timestamp`, `projects[]` (`name`, `local_path`, `status`: `ok`/`warning`/`error`, `disabled`: `true` for a disabled project, `issues[]` with `severity` and `message`), `summary` (`total`, `ok`, `errors`, `warnings`, `duration_ms`) and `warnings[]` (configuration warnings). With `--quiet` only the summary line is printed.

## init

Scan a directory recursively for Git repositories and generate a gip configuration file.

```bash
# scan ~/projects and write .gip in the current directory
# (on a terminal asks before overwriting an existing file)
gip init ~/projects

# write the global configuration
gip init ~/projects --output ~/.gip

# write to a specific output file
gip init ~/projects --output ~/work/.gip

# overwrite without prompting, scan up to 3 levels deep
gip init . --force --depth 3

# print the configuration on stdout (progress goes to stderr)
gip init ~/projects -o - > projects.gip
```

Flags can be written before or after the directory.

The directory to scan defaults to the current one. For each directory containing a `.git` entry (directory or file, so worktrees and submodules are found too), gip detects:

- the directory name as `name` (when two repositories share it, their path relative to the scanned directory is used instead, since names must be unique)
- the `origin` remote URL as `repository` (via `git remote get-url origin`)
- the path as `local_path`, written to keep working when the file or the home directory moves: relative to the output file's directory when the repository is below it (relative paths are resolved from the configuration file), else `~/...` when it is under the home directory, else absolute. `--absolute` writes absolute paths. With `-o -` the final location of the file is unknown, so only the `~/...` form is used.

gip does not descend into a repository it found, so nested repositories are not listed. Repositories without a configured `origin` remote are skipped with a warning that shows how to add one. The generated file is in YAML format, written with `0600` permissions; edit it to add `tags`, `pull_policy` and the other [fields](/gip/configuration/#fields), then verify it with `gip check`. Nothing is written when no repository is found.

When the output file already exists, `init` asks for confirmation on a terminal. Without a terminal (CI, scripts, agents) it does not wait for an answer: it exits with status `2`, leaves the file unchanged and suggests `--force`, `-o <file>` or `-o -`. A missing directory to scan is also a usage error (status `2`).

| Flag | Description |
|------|-------------|
| `-o, --output <path>` | Output file path (default: `.gip` in the current directory); `-` prints the configuration on stdout |
| `--force` | Overwrite existing file without prompting |
| `--absolute` | Write absolute `local_path` values |
| `--depth <n>` | Maximum directory scan depth (default: 5) |

## completion

Print a shell completion script for `bash`, `zsh` or `fish`.

```bash
source <(gip completion bash)
source <(gip completion zsh)
gip completion fish > ~/.config/fish/completions/gip.fish
```

Add the `source` line to `~/.bashrc` / `~/.zshrc` to enable it permanently.
