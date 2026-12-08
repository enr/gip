package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// setupBranchRepo creates a clone whose branches rel (behind), dev (ahead) and
// main (checked out) track an origin, and returns its path.
func setupBranchRepo(t *testing.T, root string) string {
	t.Helper()
	origin := filepath.Join(root, "origin.git")
	runGit(t, root, "init", "-q", "--bare", "-b", "main", origin)
	work := filepath.Join(root, "work")
	runGit(t, root, "clone", "-q", origin, work)
	runGit(t, work, "checkout", "-q", "-b", "main")
	runGit(t, work, "commit", "-q", "--allow-empty", "-m", "c1")
	runGit(t, work, "push", "-q", "origin", "main")
	for _, b := range []string{"rel", "dev"} {
		runGit(t, work, "checkout", "-q", "-b", b, "main")
		runGit(t, work, "push", "-q", "origin", b)
	}
	repo := filepath.Join(root, "repo")
	runGit(t, root, "clone", "-q", origin, repo)
	runGit(t, repo, "branch", "rel", "origin/rel")
	runGit(t, repo, "branch", "dev", "origin/dev")
	// origin moves rel forward; local dev gets a commit of its own.
	runGit(t, work, "checkout", "-q", "rel")
	runGit(t, work, "commit", "-q", "--allow-empty", "-m", "r2")
	runGit(t, work, "push", "-q", "origin", "rel")
	runGit(t, repo, "checkout", "-q", "dev")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "local")
	runGit(t, repo, "checkout", "-q", "main")
	runGit(t, repo, "fetch", "-q")
	return repo
}

// branchProject is the project of setupBranchRepo with extra branches.
func branchFixture(t *testing.T, branches ...string) (repo, cfg string) {
	t.Helper()
	requireGit(t)
	root := t.TempDir()
	repo = setupBranchRepo(t, root)
	p := project("with", repo)
	p.Branches = branches
	return repo, writeConfig(t, filepath.Join(root, ".gip"), p)
}

func revParse(t *testing.T, repo, ref string) string {
	t.Helper()
	return strings.TrimSpace(runGit(t, repo, "rev-parse", ref))
}

func TestStatus_ExtraBranches_ReportsSyncPerBranch(t *testing.T) {
	_, cfg := branchFixture(t, "rel", "dev", "nope")

	r := expectExit(t, exitOK, "-f", cfg, "status")
	for _, want := range []string{"[rel]  ↓1", "[dev]  ↑1"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("want %q in the status output:\n%s", want, r)
		}
	}
}

func TestPull_ExtraBranches_FastForwardsBehindAndSkipsAhead(t *testing.T) {
	repo, cfg := branchFixture(t, "rel", "dev")
	devBefore := revParse(t, repo, "dev")

	r := expectExit(t, exitOK, "-f", cfg, "pull")
	if !strings.Contains(r.stdout, "Errors: 0") {
		t.Errorf("ahead-only branch must be skipped, not failed:\n%s", r)
	}
	if got, want := revParse(t, repo, "rel"), revParse(t, repo, "origin/rel"); got != want {
		t.Errorf("rel not fast-forwarded: %s, want %s", got, want)
	}
	if got := revParse(t, repo, "dev"); got != devBefore {
		t.Errorf("dev (ahead) moved from %s to %s", devBefore, got)
	}
	if cur := strings.TrimSpace(runGit(t, repo, "branch", "--show-current")); cur != "main" {
		t.Errorf("current branch changed to %q", cur)
	}
}

func TestExtraBranches_NoneConfigured_Empty(t *testing.T) {
	p := gipProject{}
	if got := p.extraBranches("main"); len(got) != 0 {
		t.Fatalf("want no extra branches, got %v", got)
	}
}

func TestExtraBranches_DropsCurrentDuplicatesBlanksAndOptions(t *testing.T) {
	p := gipProject{Branches: []string{"main", " rel ", "rel", "", "-x", "dev"}}
	if got, want := p.extraBranches("main"), []string{"rel", "dev"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("extraBranches(main) = %v, want %v", got, want)
	}
}

// The --behind/--ahead filters must be evaluated per extra branch, not on the
// checked-out branch (which pull has just updated, or which is in sync).
func TestPull_BehindFilter_AppliedPerExtraBranch(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	repo := setupBranchRepo(t, root)
	// hot tracks origin/rel: the upstream name differs from the local one.
	runGit(t, repo, "branch", "hot", "rel")
	runGit(t, repo, "branch", "-q", "-u", "origin/rel", "hot")
	p := project("with", repo)
	p.Branches = []string{"rel", "dev", "hot"}
	cfg := writeConfig(t, filepath.Join(root, ".gip"), p)

	expectExit(t, exitOK, "-f", cfg, "pull", "--behind")
	want := revParse(t, repo, "origin/rel")
	for _, b := range []string{"rel", "hot"} {
		if got := revParse(t, repo, b); got != want {
			t.Errorf("%s (behind origin/rel) not fast-forwarded by pull --behind: %s, want %s", b, got, want)
		}
	}
}
