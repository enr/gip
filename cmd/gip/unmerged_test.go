package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/enr/gip/lib/core"
)

// setupUnmergedRepo creates a clone of a bare origin with: "feature" (pushed,
// checked out), "wip" (local only), "spike" (remote only), "gone" (upstream
// deleted), "dependabot/npm/x" (remote only), "develop" (configured in
// branches) and "done" (merged). It returns the clone and a config listing
// it as "app", plus a missing project.
func setupUnmergedRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, "-c", "init.defaultBranch=main", "init", "-q", "--bare", "origin.git")
	runGit(t, root, "clone", "-q", "origin.git", "app")
	w := filepath.Join(root, "app")
	n := 0
	commit := func(msg string) {
		n++
		f := fmt.Sprintf("f%d.txt", n)
		if err := os.WriteFile(filepath.Join(w, f), []byte(msg), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, w, "add", f)
		runGit(t, w, "commit", "-q", "-m", msg)
	}
	commit("base")
	runGit(t, w, "push", "-q", "origin", "HEAD:main")
	runGit(t, w, "checkout", "-q", "-B", "main", "origin/main")
	runGit(t, w, "remote", "set-head", "origin", "main")
	branch := func(name string, pushed bool, n int) {
		runGit(t, w, "checkout", "-q", "-b", name, "main")
		for i := 0; i < n; i++ {
			commit(name)
		}
		if pushed {
			runGit(t, w, "push", "-q", "-u", "origin", name)
		}
	}
	branch("wip", false, 1)
	branch("spike", true, 2)
	branch("gone", true, 1)
	branch("dependabot/npm/x", true, 1)
	branch("develop", true, 1)
	branch("done", false, 1)
	branch("feature", true, 3)
	runGit(t, w, "push", "-q", "origin", ":gone")
	runGit(t, w, "fetch", "-q", "--prune")
	runGit(t, w, "branch", "-q", "-D", "spike", "dependabot/npm/x")
	runGit(t, w, "checkout", "-q", "main")
	runGit(t, w, "merge", "-q", "--ff-only", "done")
	runGit(t, w, "push", "-q", "origin", "main")
	runGit(t, w, "checkout", "-q", "feature")
	app := project("app", w)
	app.Branches = []string{"develop"}
	return w, writeConfig(t, filepath.Join(root, ".gip"), app, project("lost", filepath.Join(root, "lost")))
}

func unmergedNames(t *testing.T, cfg string, args ...string) []string {
	t.Helper()
	r := expectExit(t, exitOK, append([]string{"-f", cfg, "-m", "--json", "unmerged"}, args...)...)
	p := mustProject(t, decodeCommandJSON(t, r), "app")
	if p.Unmerged == nil {
		t.Fatalf("unmerged_branches missing: %s", r)
	}
	var names []string
	for _, b := range *p.Unmerged {
		names = append(names, b.Name)
	}
	sort.Strings(names)
	return names
}

func TestUnmerged_JSON(t *testing.T) {
	_, cfg := setupUnmergedRepo(t)
	env := decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "-m", "--json", "unmerged"))
	if env.Command != "unmerged" {
		t.Errorf("command = %q", env.Command)
	}
	p := mustProject(t, env, "app")
	if p.Status != "ok" || p.Into != "origin/main" || p.Unmerged == nil {
		t.Fatalf("app = %+v", p)
	}
	got := map[string]unmergedJSON{}
	for _, b := range *p.Unmerged {
		if b.LastCommit == "" {
			t.Errorf("%s: last_commit missing", b.Name)
		}
		if _, err := time.Parse(time.RFC3339, b.LastCommitDate); err != nil {
			t.Errorf("%s: last_commit_date %q: %v", b.Name, b.LastCommitDate, err)
		}
		b.LastCommit, b.LastCommitDate = "", ""
		got[b.Name] = b
	}
	want := map[string]unmergedJSON{
		"feature":          {Name: "feature", Local: true, Remote: "origin/feature", RemoteName: "origin", CheckedOut: true, Commits: 3},
		"wip":              {Name: "wip", Local: true, OnlyLocal: true, Commits: 1},
		"spike":            {Name: "spike", Remote: "origin/spike", RemoteName: "origin", Commits: 2},
		"gone":             {Name: "gone", Local: true, RemoteName: "origin", UpstreamGone: true, Commits: 1},
		"dependabot/npm/x": {Name: "dependabot/npm/x", Remote: "origin/dependabot/npm/x", RemoteName: "origin", Commits: 1},
	}
	if len(got) != len(want) {
		t.Errorf("branches = %+v, want %+v", got, want)
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %+v, want %+v", name, got[name], w)
		}
	}
	if lost := mustProject(t, env, "lost"); lost.Status != "skipped" || lost.Unmerged != nil {
		t.Errorf("lost = %+v", lost)
	}
}

func TestUnmerged_Filters(t *testing.T) {
	_, cfg := setupUnmergedRepo(t)
	cases := []struct {
		args []string
		want string
	}{
		{nil, "dependabot/npm/x feature gone spike wip"},
		{[]string{"--local"}, "feature gone wip"},
		{[]string{"--remote"}, "dependabot/npm/x feature spike"},
		{[]string{"--only-local"}, "gone wip"},
		{[]string{"--exclude", "dependabot/*", "--exclude", "w?p"}, "feature gone spike"},
		{[]string{"-x", "dependabot/*,feature"}, "gone spike wip"},
		{[]string{"--older-than", "1"}, ""},
		{[]string{"--into", "develop"}, "dependabot/npm/x done feature gone main spike wip"},
	}
	for _, c := range cases {
		if got := strings.Join(unmergedNames(t, cfg, c.args...), " "); got != c.want {
			t.Errorf("unmerged %v = %q, want %q", c.args, got, c.want)
		}
	}
}

func TestUnmerged_Table(t *testing.T) {
	_, cfg := setupUnmergedRepo(t)
	r := expectExit(t, exitOK, "-f", cfg, "-m", "unmerged")
	for _, want := range []string{
		"NAME", "WHERE", "INTO",
		"feature (current)", "local, origin  ",
		"local only", "local, origin gone", "origin/main",
		"5 unmerged branches in 1 project",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "develop") || strings.Contains(r.stdout, "done") {
		t.Errorf("configured and merged branches must not be listed:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "\x1b[") {
		t.Errorf("no colors without a TTY:\n%q", r.stdout)
	}

	none := expectExit(t, exitOK, "-f", cfg, "-m", "unmerged", "--older-than", "365")
	if !strings.Contains(none.stdout, "No unmerged branches.") {
		t.Errorf("want the empty message, got:\n%s", none.stdout)
	}
	if q := expectExit(t, exitOK, "-f", cfg, "-m", "-q", "unmerged"); !strings.Contains(q.stdout, "local only") {
		t.Errorf("--quiet keeps the table, as for releases:\n%s", q.stdout)
	}
}

func TestUnmerged_NoBaseBranch(t *testing.T) {
	w, cfg := setupUnmergedRepo(t)
	r := expectExit(t, exitOK, "-f", cfg, "-m", "--json", "unmerged", "--into", "release")
	if p := mustProject(t, decodeCommandJSON(t, r), "app"); p.Status != "skipped" || p.Skip != skipMissing || p.Reason != "base branch not found: release" {
		t.Errorf("app = %+v", p)
	}
	if notes := expectExit(t, exitOK, "-f", cfg, "-m", "unmerged", "--into", "release").stdout; !strings.Contains(notes, "missing: app (base branch not found: release)") {
		t.Errorf("the skip notes name the project without the --into branch:\n%s", notes)
	}
	expectExit(t, exitFailure, "-f", cfg, "-m", "--strict", "unmerged", "--into", "release")
	if into := mustProject(t, decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "-m", "--json", "unmerged", "--into", "origin/main")), "app").Into; into != "origin/main" {
		t.Errorf("--into origin/main: into = %q", into)
	}
	if strings.Contains(r.stderr, "base branch not found") {
		t.Errorf("an explicit --into missing in a project is not a warning:\n%s", r.stderr)
	}

	runGit(t, w, "remote", "remove", "origin")
	runGit(t, w, "branch", "-q", "-m", "main", "trunk")
	r = expectExit(t, exitOK, "-f", cfg, "-m", "unmerged")
	if !strings.Contains(r.stderr, "app: base branch not found") || !strings.Contains(r.stderr, "set default_branch in the configuration, or use --into") {
		t.Errorf("want a warning naming --into, got:\n%s", r)
	}
}

func TestUnmerged_Fetch(t *testing.T) {
	w, cfg := setupUnmergedRepo(t)
	origin := filepath.Join(filepath.Dir(w), "origin.git")
	runGit(t, origin, "branch", "-D", "spike")
	if names := unmergedNames(t, cfg, "--remote"); !contains(names, "spike") {
		t.Fatalf("before the fetch the stale ref is still there: %v", names)
	}
	if names := unmergedNames(t, cfg, "--remote", "--fetch"); contains(names, "spike") {
		t.Errorf("--fetch prunes the deleted branch, got %v", names)
	}
}

func TestUnmerged_UsageErrors(t *testing.T) {
	_, cfg := setupUnmergedRepo(t)
	for _, args := range [][]string{
		{"--older-than", "-1"},
		{"--only-local", "--remote"},
		{"--into=-x"},
		{"extra"},
	} {
		expectExit(t, exitUsage, append([]string{"-f", cfg, "unmerged"}, args...)...)
	}
}

func TestUnmerged_Noop(t *testing.T) {
	_, cfg := setupUnmergedRepo(t)
	r := expectExit(t, exitOK, "-f", cfg, "-m", "--noop", "unmerged", "--fetch")
	if !strings.Contains(r.stdout, "git fetch --all --prune") || !strings.Contains(r.stdout, "for-each-ref --no-merged") {
		t.Errorf("noop output:\n%s", r.stdout)
	}
}

func TestUnmergedOptions_Keep(t *testing.T) {
	now := time.Now()
	old := core.UnmergedBranch{Name: "a", Local: true, LastCommit: now.Add(-48 * time.Hour)}
	recent := core.UnmergedBranch{Name: "b", Remote: "origin/b", LastCommit: now}
	o := unmergedOptions{olderThan: 1, now: now}
	if !o.keep(old) || o.keep(recent) {
		t.Error("--older-than 1 keeps only branches older than a day")
	}
	if (unmergedOptions{local: true}).keep(recent) || !(unmergedOptions{remote: true}).keep(recent) {
		t.Error("--local/--remote")
	}
}

func TestGlobRegexp(t *testing.T) {
	cases := map[string]map[string]bool{
		"dependabot/*": {"dependabot/npm/x": true, "dependabot": false, "x/dependabot/y": false},
		"w?p":          {"wip": true, "wiip": false},
		"a.b":          {"a.b": true, "axb": false},
	}
	for glob, names := range cases {
		re := globRegexp(glob)
		for name, want := range names {
			if re.MatchString(name) != want {
				t.Errorf("%q matches %q: got %v", glob, name, !want)
			}
		}
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestUnmerged_Completion(t *testing.T) {
	cmds := expectExit(t, exitOK, "--generate-bash-completion").stdout
	for _, want := range []string{"\nunmerged\n", "\num\n"} {
		if !strings.Contains(cmds, want) {
			t.Errorf("command completion lacks %q:\n%s", strings.TrimSpace(want), cmds)
		}
	}
	flags := expectExit(t, exitOK, "unmerged", "--generate-bash-completion").stdout
	for _, want := range []string{"--into", "--local", "--remote", "--only-local", "--older-than", "--exclude", "--fetch", "--tag"} {
		if !strings.Contains(flags, want+"\n") {
			t.Errorf("flag completion lacks %s:\n%s", want, flags)
		}
	}
	fish := expectExit(t, exitOK, "completion", "fish").stdout
	if !strings.Contains(fish, "__fish_seen_subcommand_from unmerged um' -f -l only-local") {
		t.Errorf("fish completion lacks unmerged flags")
	}
}

func TestUnmerged_DefaultBranch(t *testing.T) {
	w, cfg := setupUnmergedRepo(t)
	app := project("app", w)
	app.DefaultBranch = "develop"
	writeConfig(t, cfg, app)
	if names := strings.Join(unmergedNames(t, cfg), " "); names != "dependabot/npm/x done feature gone main spike wip" {
		t.Errorf("default_branch develop: %q", names)
	}
	env := decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "unmerged"))
	if into := mustProject(t, env, "app").Into; into != "origin/develop" {
		t.Errorf("into = %q, want origin/develop", into)
	}
	env = decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "unmerged", "--into", "main"))
	if into := mustProject(t, env, "app").Into; into != "origin/main" {
		t.Errorf("--into overrides default_branch: into = %q", into)
	}

	app.DefaultBranch = "nope"
	writeConfig(t, cfg, app)
	r := expectExit(t, exitOK, "-f", cfg, "unmerged")
	if !strings.Contains(r.stderr, "app: base branch not found: nope (fix default_branch") {
		t.Errorf("want a warning about default_branch:\n%s", r)
	}
}
