package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enr/gip/lib/core"
)

// setupFilterRepos creates three clones of the same origin: "ahead" (one local
// commit), "stash" (in sync, clean tree, one stash entry) and "untracked" (in
// sync, one untracked file). It returns the config file listing them.
func setupFilterRepos(t *testing.T, root string) string {
	t.Helper()
	origin := filepath.Join(root, "origin.git")
	runGit(t, root, "init", "-q", "--bare", "-b", "main", origin)
	seed := filepath.Join(root, "seed")
	runGit(t, root, "clone", "-q", origin, seed)
	runGit(t, seed, "checkout", "-q", "-b", "main")
	writeFile(t, filepath.Join(seed, "f"), "1")
	runGit(t, seed, "add", "f")
	runGit(t, seed, "commit", "-q", "-m", "c1")
	runGit(t, seed, "push", "-q", "origin", "main")

	var projects []gipProject
	for _, name := range []string{"ahead", "stash", "untracked"} {
		dir := filepath.Join(root, name)
		runGit(t, root, "clone", "-q", origin, dir)
		projects = append(projects, project(name, dir))
	}
	runGit(t, filepath.Join(root, "ahead"), "commit", "-q", "--allow-empty", "-m", "local")
	stash := filepath.Join(root, "stash")
	writeFile(t, filepath.Join(stash, "f"), "2")
	runGit(t, stash, "stash", "-q")
	writeFile(t, filepath.Join(root, "untracked", "new"), "x")
	return writeConfig(t, filepath.Join(root, ".gip"), projects...)
}

// runJSON runs gip --json with args, expecting success, and indexes the
// projects of the envelope by name.
func runJSON(t *testing.T, cfg string, args ...string) map[string]projectJSON {
	t.Helper()
	return projectsByName(decodeCommandJSON(t, expectExit(t, exitOK, append([]string{"-f", cfg, "--json"}, args...)...)))
}

// assertProjectStatus checks the status and, when not empty, the reason.
func assertProjectStatus(t *testing.T, ps map[string]projectJSON, name, status, reason string) {
	t.Helper()
	p, ok := ps[name]
	if !ok {
		t.Fatalf("%s: not in the output %+v", name, ps)
	}
	if p.Status != status || (reason != "" && p.Reason != reason) {
		t.Errorf("%s: got status %q reason %q, want %q %q", name, p.Status, p.Reason, status, reason)
	}
}

// branch --unsynced matches a repo that is only ahead (not only diverged
// ones), as the other commands do.
func TestBranch_SyncFilters_UseOrLogic(t *testing.T) {
	requireGit(t)
	cfg := setupFilterRepos(t, t.TempDir())

	t.Run("--unsynced", func(t *testing.T) {
		ps := runJSON(t, cfg, "branch", "--unsynced")
		assertProjectStatus(t, ps, "ahead", "ok", "")
		assertProjectStatus(t, ps, "stash", "skipped", "not ahead or behind")
	})
	t.Run("--behind", func(t *testing.T) {
		assertProjectStatus(t, runJSON(t, cfg, "branch", "--behind"), "ahead", "skipped", "not behind")
	})
	t.Run("--ahead", func(t *testing.T) {
		assertProjectStatus(t, runJSON(t, cfg, "branch", "--ahead"), "ahead", "ok", "")
	})
}

// list --dirty uses the same notion of "dirty" as the other commands: a
// stash alone does not count.
func TestDirtyFilter_StashOnlyIsNotDirty(t *testing.T) {
	requireGit(t)
	cfg := setupFilterRepos(t, t.TempDir())

	t.Run("list", func(t *testing.T) {
		names := map[string]bool{}
		for _, p := range decodeListJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "list", "--dirty")).Projects {
			names[p.Name] = true
		}
		if names["stash"] || !names["untracked"] {
			t.Errorf("list --dirty: want untracked listed and stash not, got %v", names)
		}
	})
	t.Run("branch", func(t *testing.T) {
		ps := runJSON(t, cfg, "branch", "--dirty")
		assertProjectStatus(t, ps, "stash", "skipped", "not dirty")
		assertProjectStatus(t, ps, "untracked", "ok", "")
	})
}

func TestGitStateFilterSkipReason(t *testing.T) {
	clean := repoState{}
	stashOnly := repoState{dirty: core.DirtyStatus{Stashed: true}}
	untracked := repoState{dirty: core.DirtyStatus{Untracked: true}}
	ahead := repoState{sync: core.BranchSyncStatus{Ahead: 1}}
	behind := repoState{sync: core.BranchSyncStatus{Behind: 2}}
	diverged := repoState{sync: core.BranchSyncStatus{Ahead: 1, Behind: 2}}
	noRemote := repoState{sync: core.BranchSyncStatus{NoRemote: true}}
	unsynced := gitStateFilter{behind: true, ahead: true}

	cases := []struct {
		name   string
		filter gitStateFilter
		state  repoState
		want   string
	}{
		{"no filter", gitStateFilter{}, clean, ""},
		{"dirty: stash alone", gitStateFilter{dirty: true}, stashOnly, "not dirty"},
		{"dirty: untracked", gitStateFilter{dirty: true}, untracked, ""},
		{"behind: ahead only", gitStateFilter{behind: true}, ahead, "not behind"},
		{"ahead: behind only", gitStateFilter{ahead: true}, behind, "not ahead"},
		{"unsynced: ahead only", unsynced, ahead, ""},
		{"unsynced: behind only", unsynced, behind, ""},
		{"unsynced: diverged", unsynced, diverged, ""},
		{"unsynced: in sync", unsynced, clean, "not ahead or behind"},
		{"unsynced: no upstream", unsynced, noRemote, "not ahead or behind"},
		{"dirty and behind: clean", gitStateFilter{dirty: true, behind: true}, behind, "not dirty"},
	}
	for _, tc := range cases {
		if got := tc.filter.skipReason(tc.state); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// list reports a repository whose state cannot be read instead of showing it
// as if nothing was wrong.
func TestList_UnreadableRepository_ReportedAsError(t *testing.T) {
	root := t.TempDir()
	broken := filepath.Join(root, "broken")
	makeGitRepo(t, broken) // an empty .git: gip accepts it, git status fails
	cfg := makeConfig(t, filepath.Join(root, ".gip"), broken)
	t.Setenv("GIT_CEILING_DIRECTORIES", root)

	env := decodeListJSON(t, expectExit(t, exitFailure, "-f", cfg, "--json", "list"))
	if len(env.Projects) != 1 || env.Projects[0].Error == "" {
		t.Fatalf("want the error in the project entry, got %+v", env.Projects)
	}
}

// A repository whose git status outlives --timeout is shown as TIMEOUT, with
// an error naming the timeout rather than the "signal: killed" of the stopped
// git process.
func TestList_HungStatus_ShownAsTimeout(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	repo := filepath.Join(root, "slow")
	runGit(t, root, "init", "-q", repo)
	cfg := makeConfig(t, filepath.Join(root, ".gip"), repo)
	installFakeGit(t, fakeGitRules{"status": {Sleep: 30 * time.Second}, "*": {Real: true}})

	r := expectExit(t, exitFailure, "-f", cfg, "list", "--timeout", "1")
	if r.elapsed > timeoutGuard {
		t.Errorf("took %v: --timeout=1 not applied", r.elapsed)
	}
	if !strings.Contains(r.stdout, "TIMEOUT") {
		t.Errorf("want TIMEOUT in the table:\n%s", r)
	}
	if !strings.Contains(r.stderr, "timed out after 1s") {
		t.Errorf("want the timeout in the error:\n%s", r)
	}
}
