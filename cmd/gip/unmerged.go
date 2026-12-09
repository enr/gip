package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/urfave/cli/v2"

	"github.com/enr/gip/lib/core"
)

// "unmerged": branches, local and on the remote, whose commits are not in the
// default branch, to spot the work left behind.

var unmergedFlags = append(parallelFlags,
	&cli.StringFlag{Name: "into", Usage: "the `BRANCH` the others must be merged into, for every project (default: the project's default_branch, else origin/HEAD, else main, else master)"},
	&cli.BoolFlag{Name: "local", Usage: "only branches that exist locally"},
	&cli.BoolFlag{Name: "remote", Usage: "only branches that exist on the remote"},
	&cli.BoolFlag{Name: "only-local", Usage: "only branches that exist locally and nowhere else (never pushed, or upstream deleted)"},
	&cli.IntFlag{Name: "older-than", Usage: "only branches whose last commit is older than `DAYS` days"},
	&cli.StringSliceFlag{Name: "exclude", Aliases: []string{"x"}, Usage: "leave out branches matching a `GLOB` (comma-separated and/or repeated; * also matches /), e.g. 'dependabot/*'"},
	&cli.BoolFlag{Name: "fetch", Usage: "fetch from the remotes (git fetch --all --prune) before reading the branches"},
)

var commandUnmerged = cli.Command{
	Name:    "unmerged",
	Aliases: []string{"um"},
	Usage:   "show the branches, local and remote, not merged into the default branch",
	Description: `Prints, for every project, the branches whose commits are not in the
default branch: work that risks being forgotten.

A local branch and the remote branch it tracks are one row. WHERE tells
where the branch lives:

   local, origin       on both, same commit (↑N/↓N: local ahead/behind)
   local only          never pushed: the commits exist only on this machine
   local, origin gone  the remote branch was deleted, often after a squash
                       merge: check and delete the local branch
   origin              on the remote only

The default branch is --into, else the project's default_branch, else
origin/HEAD (set by git clone), else main, else master. A project without
it is skipped as missing (an error with --strict). A branch is merged when its last commit
is in the default branch, locally or on the remote, or when every commit
has an equivalent change there (rebase, cherry-pick). Squash merges cannot
be recognised: their branch shows up, usually as "origin gone".

Only the branches of origin (or of the only remote) are read, from the
local refs: use --fetch (or run "gip fetch" first) to see the remote as it
is now; a local branch tracking another remote shows that remote. Branches listed in the project's "branches" are long-lived and not
reported.

   gip unmerged
   gip unmerged --local
   gip unmerged --only-local
   gip unmerged --older-than 30
   gip unmerged --into develop --tag gitflow
   gip unmerged --exclude 'dependabot/*,renovate/*'
   gip unmerged --fetch`,
	Action:       doUnmerged,
	Flags:        unmergedFlags,
	BashComplete: bashCompleteWithFlags(unmergedFlags),
}

type unmergedOptions struct {
	into       string
	fetch      bool
	local      bool
	remote     bool
	onlyLocal  bool
	olderThan  int // days, 0 = no minimum age
	exclude    []*regexp.Regexp
	filter     gitStateFilter
	now        time.Time
	configured map[string]bool // set per project: its long-lived branches
}

// globRegexp turns a branch glob into an anchored regexp: * matches any
// sequence (/ included), ? a single character.
func globRegexp(glob string) *regexp.Regexp {
	var sb strings.Builder
	sb.WriteString("^")
	for _, r := range glob {
		switch r {
		case '*':
			sb.WriteString(".*")
		case '?':
			sb.WriteString(".")
		default:
			sb.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	sb.WriteString("$")
	return regexp.MustCompile(sb.String())
}

func parseExcludes(values []string) []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, v := range values {
		for _, g := range strings.Split(v, ",") {
			if g = strings.TrimSpace(g); g != "" {
				out = append(out, globRegexp(g))
			}
		}
	}
	return out
}

// excluded reports a branch left out by --exclude or by the project's
// "branches".
func (o unmergedOptions) excluded(name string) bool {
	if o.configured[name] {
		return true
	}
	for _, re := range o.exclude {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

// keep applies --local, --remote, --only-local and --older-than.
func (o unmergedOptions) keep(b core.UnmergedBranch) bool {
	switch {
	case o.local && !b.Local, o.remote && b.Remote == "", o.onlyLocal && b.Remote != "":
		return false
	case o.olderThan > 0 && o.now.Sub(b.LastCommit) < time.Duration(o.olderThan)*24*time.Hour:
		return false
	}
	return true
}

func newUnmergedOptions(c *cli.Context) (unmergedOptions, error) {
	o := unmergedOptions{
		into: strings.TrimSpace(c.String("into")), fetch: c.Bool("fetch"),
		local: c.Bool("local"), remote: c.Bool("remote"), onlyLocal: c.Bool("only-local"),
		olderThan: c.Int("older-than"), exclude: parseExcludes(c.StringSlice("exclude")),
		filter: newGitStateFilter(c), now: time.Now(),
	}
	if o.olderThan < 0 {
		return o, fmt.Errorf("--older-than must be >= 0, got %d", o.olderThan)
	}
	if o.into != "" && strings.HasPrefix(o.into, "-") {
		return o, fmt.Errorf("--into: invalid branch name %q", o.into)
	}
	if o.onlyLocal && o.remote {
		return o, fmt.Errorf("--only-local and --remote exclude each other")
	}
	return o, nil
}

type unmergedEntry struct {
	project string
	path    string
	base    string
	branch  core.UnmergedBranch
}

func doUnmerged(c *cli.Context) error {
	configurationFile, err := configurationFilePath(c)
	if err != nil {
		return configurationError(c, err)
	}
	projects, warnings, err := projectsList(configurationFile)
	if err != nil {
		return usageErrorf("gip: %v", err)
	}
	projects = filterByTag(projects, tagFilterValue(c))
	projects = filterDisabled(projects)
	jobs, err := resolveJobs(c)
	if err != nil {
		return usageErrorf("%v", err)
	}
	opts, err := newUnmergedOptions(c)
	if err != nil {
		return usageErrorf("%v", err)
	}
	t := newTracker(len(projects))
	git, err := core.NewGit(ui, core.WithSharedOutput(t.sharedOutput()))
	if err != nil {
		return gitUnavailable(err)
	}

	var entriesMu sync.Mutex
	var entries []unmergedEntry
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	for _, project := range projects {
		project := project
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			found := unmergedProject(c, git, t, project, opts)
			entriesMu.Lock()
			entries = append(entries, found...)
			entriesMu.Unlock()
		}()
	}
	wg.Wait()
	if jsonMode {
		t.printJSON("unmerged", warnings)
	} else {
		if !noopMode {
			printUnmergedTable(entries, t)
		}
		t.printSummary(c.Bool("errors-last"), c.Bool("show-skipped"))
	}
	return trackerError(c, t)
}

// unmergedProject reads the unmerged branches of one project, records its
// outcome and returns its table rows.
func unmergedProject(c *cli.Context, git *core.GitCommands, t *tracker, project gipProject, opts unmergedOptions) []unmergedEntry {
	line, err := project.resolvedPath()
	if err != nil {
		t.record(opResult{project: project.Name, status: opError, err: err})
		return nil
	}
	if !isProjectDir(line) {
		t.withOutput(func() { warnMissingDir(project.Name, line) })
		if noopMode {
			t.printNoop("%s → SKIPPED  (directory missing)", project.Name)
		}
		t.record(opResult{project: project.Name, localPath: line, status: opSkipped, reason: missingReason(line)})
		return nil
	}
	fetch := opts.fetch && !project.pullNever()
	if noopMode {
		if fetch {
			t.printNoop("%s → git fetch --all --prune  (in %s)", project.Name, line)
		}
		t.printNoop("%s → git for-each-ref --no-merged  (in %s)", project.Name, line)
		t.record(opResult{project: project.Name, localPath: line, status: opOK})
		return nil
	}
	ctx, cancel := opContext(c)
	defer cancel()
	fail := func(err error) []unmergedEntry {
		t.record(opResult{project: project.Name, localPath: line, status: opError, err: err})
		return nil
	}
	if fetch {
		if err := git.FetchPrune(ctx, line); err != nil {
			return fail(fmt.Errorf("fetching: %w", err))
		}
	}
	reason, err := opts.filter.check(ctx, git, line)
	if err != nil {
		return fail(err)
	}
	if reason != "" {
		t.record(opResult{project: project.Name, localPath: line, status: opSkipped, reason: reason})
		return nil
	}
	return readUnmerged(ctx, git, t, project, line, opts)
}

// readUnmerged reads the branches of an existing repository, after --fetch
// and the git-state filters.
func readUnmerged(ctx context.Context, git *core.GitCommands, t *tracker, project gipProject, line string, opts unmergedOptions) []unmergedEntry {
	opts.configured = make(map[string]bool)
	for _, b := range project.Branches {
		opts.configured[b] = true
	}
	into := opts.into
	if into == "" {
		into = project.defaultBranch()
	}
	report, err := git.UnmergedBranches(ctx, line, core.UnmergedOptions{Into: into, Exclude: opts.excluded})
	if errors.Is(err, core.ErrNoBaseBranch) {
		// --into may name a branch only some projects have: the skip notes
		// list them. A missing default_branch or default branch is a
		// configuration problem: warn where it happens.
		if opts.into == "" {
			t.withOutput(func() { ui.Warnf("%s: %v (%s)", project.Name, err, baseHint(project)) })
		}
		reason := reasonBaseMissing + strings.TrimPrefix(err.Error(), core.ErrNoBaseBranch.Error())
		t.record(opResult{project: project.Name, localPath: line, status: opSkipped, reason: reason})
		return nil
	}
	if err != nil {
		t.record(opResult{project: project.Name, localPath: line, status: opError, err: err})
		return nil
	}
	found := []core.UnmergedBranch{}
	var rows []unmergedEntry
	for _, b := range report.Branches {
		if opts.keep(b) {
			found = append(found, b)
			rows = append(rows, unmergedEntry{project: project.Name, path: line, base: report.Base, branch: b})
		}
	}
	t.record(opResult{project: project.Name, localPath: line, status: opOK, into: report.Base, unmerged: found})
	return rows
}

// baseHint says how to fix a default branch that cannot be found.
func baseHint(project gipProject) string {
	if project.defaultBranch() != "" {
		return "fix default_branch in the configuration, or use --into"
	}
	return "set default_branch in the configuration, or use --into"
}

// unmergedWhere is the WHERE cell: where the branch lives and, for a pair,
// how the local branch compares to the remote one.
func unmergedWhere(b core.UnmergedBranch, t *tracker) string {
	remote := b.RemoteName
	switch {
	case b.UpstreamGone:
		return t.applyStyle(styleMag, "local, "+remote+" gone")
	case b.OnlyLocal():
		return t.applyStyle(styleSkip, "local only")
	case !b.Local:
		return remote
	}
	where := "local, " + remote
	var sync string
	if b.Ahead > 0 {
		sync += "↑" + strconv.Itoa(b.Ahead)
	}
	if b.Behind > 0 {
		sync += "↓" + strconv.Itoa(b.Behind)
	}
	if sync != "" {
		where += " " + t.applyStyle(styleSkip, sync)
	}
	return where
}

func printUnmergedTable(entries []unmergedEntry, t *tracker) {
	t.clearProgress() // erase the progress bar before the table prints to stdout
	if len(entries) == 0 {
		fmt.Println("No unmerged branches.")
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].project != entries[j].project {
			return entries[i].project < entries[j].project
		}
		return entries[i].branch.Name < entries[j].branch.Name
	})
	table := [][]string{{"NAME", "BRANCH", "COMMITS", "WHERE", "LAST COMMIT", "INTO"}}
	projects := map[string]bool{}
	for _, e := range entries {
		projects[e.project] = true
		branch := e.branch.Name
		if e.branch.CheckedOut {
			branch += " (current)"
		}
		table = append(table, []string{e.project, branch, strconv.Itoa(e.branch.Commits),
			unmergedWhere(e.branch, t), e.branch.LastCommitRelative, e.base})
	}
	renderTable(table, 2)
	branches := "1 unmerged branch"
	if len(entries) != 1 {
		branches = fmt.Sprintf("%d unmerged branches", len(entries))
	}
	fmt.Printf("\n%s in %s\n", branches, plural(len(projects), "project"))
}
