package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

var releaseRepoNames = []string{"ahead", "ontag", "notag", "empty"}

// setupReleaseRepos creates four repos: "ahead" (2 commits after an annotated
// tag with dashes in its name), "ontag" (HEAD on a lightweight tag), "notag"
// (1 commit, never tagged) and "empty" (no commits); it returns their paths
// and a gip config listing them.
func setupReleaseRepos(t *testing.T, root string) (map[string]string, string) {
	t.Helper()
	repos := map[string]string{}
	var projects []gipProject
	for _, name := range releaseRepoNames {
		repos[name] = filepath.Join(root, name)
		runGit(t, root, "init", "-q", repos[name])
		projects = append(projects, project(name, repos[name]))
	}
	for _, name := range []string{"ahead", "ontag", "notag"} {
		runGit(t, repos[name], "commit", "-q", "--allow-empty", "-m", "c1")
	}
	runGit(t, repos["ahead"], "tag", "-a", "v1.0-rc-1", "-m", "rc")
	runGit(t, repos["ahead"], "commit", "-q", "--allow-empty", "-m", "c2")
	runGit(t, repos["ahead"], "commit", "-q", "--allow-empty", "-m", "c3")
	runGit(t, repos["ontag"], "tag", "v2.0.0")
	return repos, writeConfig(t, filepath.Join(root, ".gip"), projects...)
}

// runReleases runs gip -f cfg with args, expecting success, and returns stdout.
func runReleases(t *testing.T, cfg string, args ...string) string {
	t.Helper()
	return expectExit(t, exitOK, append([]string{"-f", cfg}, args...)...).stdout
}

// releaseProjects runs gip --json releases and returns the projects.
func releaseProjects(t *testing.T, cfg string, args ...string) []projectJSON {
	t.Helper()
	return decodeCommandJSON(t, expectExit(t, exitOK, append([]string{"-f", cfg, "--json", "releases"}, args...)...)).Projects
}

// releaseProjectJSON is the part of a project entry that releases sets.
type releaseProjectJSON struct {
	Name            string
	Status          string
	LastTag         string
	CommitsSinceTag *int
	Unreleased      bool
}

func releaseFields(p projectJSON) releaseProjectJSON {
	return releaseProjectJSON{Name: p.Name, Status: p.Status, LastTag: p.LastTag, CommitsSinceTag: p.CommitsSinceTag, Unreleased: p.Unreleased}
}

// singleRelease returns the only project of a releases run.
func singleRelease(t *testing.T, cfg string, args ...string) projectJSON {
	t.Helper()
	ps := releaseProjects(t, cfg, args...)
	if len(ps) != 1 {
		t.Fatalf("want one project, got %+v", ps)
	}
	return ps[0]
}

func checkReleaseJSON(t *testing.T, p releaseProjectJSON) {
	t.Helper()
	wants := map[string]releaseProjectJSON{
		"ahead": {LastTag: "v1.0-rc-1", CommitsSinceTag: intPtr(2), Unreleased: true},
		"ontag": {LastTag: "v2.0.0", CommitsSinceTag: intPtr(0)},
		"notag": {CommitsSinceTag: intPtr(1), Unreleased: true},
		"empty": {},
	}
	w := wants[p.Name]
	if p.Status != "ok" || p.LastTag != w.LastTag || p.Unreleased != w.Unreleased ||
		fmt.Sprint(derefInt(p.CommitsSinceTag)) != fmt.Sprint(derefInt(w.CommitsSinceTag)) {
		t.Errorf("%s: got %+v (commits %v), want %+v (commits %v)", p.Name, p, derefInt(p.CommitsSinceTag), w, derefInt(w.CommitsSinceTag))
	}
}

func intPtr(n int) *int { return &n }

// derefInt renders a *int as its value, or "nil".
func derefInt(p *int) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

// checkListed verifies which projects appear in the releases output.
func checkListed(t *testing.T, args, out string, repos map[string]string, want map[string]bool) {
	t.Helper()
	for name, listed := range want {
		if strings.Contains(out, repos[name]) != listed {
			t.Errorf("%s: %s listed=%v, want %v:\n%s", args, name, !listed, listed, out)
		}
	}
}

func TestReleases(t *testing.T) {
	requireGit(t)
	repos, cfg := setupReleaseRepos(t, t.TempDir())

	t.Run("json", func(t *testing.T) {
		ps := releaseProjects(t, cfg)
		if len(ps) != len(releaseRepoNames) {
			t.Fatalf("want %d projects, got %+v", len(releaseRepoNames), ps)
		}
		for _, p := range ps {
			checkReleaseJSON(t, releaseFields(p))
		}
	})

	t.Run("pending", func(t *testing.T) {
		out := runReleases(t, cfg, "-q", "releases", "--pending")
		checkListed(t, "--pending", out, repos, map[string]bool{"ahead": true, "notag": true, "ontag": false, "empty": false})
	})

	t.Run("tagged", func(t *testing.T) {
		for args, want := range map[string]map[string]bool{
			"--tagged":           {"ahead": true, "ontag": true, "notag": false, "empty": false},
			"--tagged --pending": {"ahead": true, "ontag": false, "notag": false, "empty": false},
		} {
			out := runReleases(t, cfg, append([]string{"-q", "releases"}, strings.Fields(args)...)...)
			checkListed(t, args, out, repos, want)
		}
	})

	t.Run("min", func(t *testing.T) {
		for args, want := range map[string]map[string]bool{
			"--min 1":          {"ahead": true, "ontag": false, "notag": true, "empty": false},
			"--min 2":          {"ahead": true, "ontag": false, "notag": false, "empty": false},
			"--min 3":          {"ahead": false, "ontag": false, "notag": false, "empty": false},
			"--min 1 --tagged": {"ahead": true, "ontag": false, "notag": false, "empty": false},
			"--min 0":          {"ahead": true, "ontag": true, "notag": true, "empty": true},
		} {
			out := runReleases(t, cfg, append([]string{"-q", "releases"}, strings.Fields(args)...)...)
			checkListed(t, args, out, repos, want)
		}
	})

	t.Run("alias", func(t *testing.T) {
		if out := runReleases(t, cfg, "-q", "r", "--pending"); !strings.Contains(out, repos["ahead"]) {
			t.Errorf("gip r --pending: want ahead in the output:\n%s", out)
		}
	})

	t.Run("match", func(t *testing.T) {
		p := projectsByName(decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "releases", "--match", "v2*")))["ahead"]
		if p.Name != "ahead" || p.LastTag != "" {
			t.Errorf("--match v2*: want ahead without a matching tag, got %+v", p)
		}
		row := lineWith(runReleases(t, cfg, "-q", "releases", "--match", "v2*"), "ahead ")
		if !strings.Contains(row, "(none)") {
			t.Errorf("--match v2*: want ahead's row with (none), got %q", row)
		}
	})
}

// TestReleasesTagSelection pins the documented rules for picking the latest
// tag: closest in HEAD's history (not highest version), tags on unmerged
// branches ignored, annotated preferred over lightweight on the same commit.
func TestReleasesTagSelection(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	runGit(t, root, "init", "-q", "-b", "main", repo)
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "c1")
	runGit(t, repo, "tag", "v9.0.0")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "c2")
	runGit(t, repo, "tag", "a-light")
	runGit(t, repo, "tag", "-a", "v1.0.0", "-m", "annotated")
	runGit(t, repo, "checkout", "-q", "-b", "maint")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "m1")
	runGit(t, repo, "tag", "v1.0.1")
	runGit(t, repo, "checkout", "-q", "main")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "c3")

	cfg := writeConfig(t, filepath.Join(root, ".gip"), project("repo", repo))
	p := singleRelease(t, cfg)
	if p.LastTag != "v1.0.0" || derefInt(p.CommitsSinceTag) != "1" {
		t.Errorf("got tag=%q commits=%s, want v1.0.0 and 1 (closest annotated tag, maint's v1.0.1 unmerged)", p.LastTag, derefInt(p.CommitsSinceTag))
	}
}

// TestReleasesFetch checks that --fetch picks up a tag pushed to the remote
// by someone else, which plain releases (local refs only) does not see.
func TestReleasesFetch(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	other := filepath.Join(root, "other")
	repo := filepath.Join(root, "repo")
	runGit(t, root, "init", "-q", "--bare", origin)
	runGit(t, root, "clone", "-q", origin, other)
	runGit(t, other, "commit", "-q", "--allow-empty", "-m", "c1")
	runGit(t, other, "push", "-q", "origin", "HEAD")
	runGit(t, root, "clone", "-q", origin, repo)
	runGit(t, other, "tag", "v1.0.0")
	runGit(t, other, "push", "-q", "origin", "v1.0.0")

	cfg := writeConfig(t, filepath.Join(root, ".gip"), gipProject{Name: "repo", LocalPath: repo, Repository: origin})

	if got := singleRelease(t, cfg).LastTag; got != "" {
		t.Errorf("without --fetch: got tag %q, want none (not fetched yet)", got)
	}
	if got := singleRelease(t, cfg, "--fetch").LastTag; got != "v1.0.0" {
		t.Errorf("--fetch: got tag %q, want v1.0.0", got)
	}
}

// TestReleasesUnreachableTag reproduces a release tagged on a commit that was
// rewritten before being merged: the tag is not reachable from HEAD, COMMITS
// is counted from the previous tag and a warning names the unreachable tag.
func TestReleasesUnreachableTag(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	runGit(t, root, "init", "-q", "-b", "main", repo)
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "c1")
	runGit(t, repo, "tag", "-a", "v0.3.0", "-m", "0.3.0")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "c2")
	runGit(t, repo, "checkout", "-q", "-b", "release")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "release 0.4.0")
	runGit(t, repo, "tag", "-a", "v0.4.0", "-m", "0.4.0")
	runGit(t, repo, "checkout", "-q", "main")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "c3")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "release 0.4.0 (rewritten)")
	runGit(t, repo, "branch", "-q", "-D", "release")

	cfg := writeConfig(t, filepath.Join(root, ".gip"), project("repo", repo))
	r := expectExit(t, exitOK, "-f", cfg, "--json", "releases")
	p := mustProject(t, decodeCommandJSON(t, r), "repo")
	if p.LastTag != "v0.3.0" || derefInt(p.CommitsSinceTag) != "3" || fmt.Sprint(p.UnreachableTags) != "[v0.4.0]" {
		t.Errorf("got tag=%q commits=%s unreachable=%v, want v0.3.0, 3, [v0.4.0]", p.LastTag, derefInt(p.CommitsSinceTag), p.UnreachableTags)
	}
	if !strings.Contains(r.stderr, "repo: tag v0.4.0 not reachable from HEAD") {
		t.Errorf("missing warning on stderr:\n%s", r)
	}
	// --match excluding the unreachable tag silences the warning.
	if p := singleRelease(t, cfg, "--match", "v0.3*"); len(p.UnreachableTags) != 0 {
		t.Errorf("--match v0.3*: unexpected unreachable_tags %v", p.UnreachableTags)
	}
}
