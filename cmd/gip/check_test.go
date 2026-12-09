package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestSameRepository(t *testing.T) {
	same := [][2]string{
		{"https://github.com/enr/gip.git", "git@github.com:enr/gip.git"},
		{"https://github.com/enr/gip", "ssh://git@github.com:22/enr/gip.git"},
		{"https://GitHub.com/Enr/Gip/", "https://github.com/enr/gip"},
		{"git@gitlab.com:group/sub/proj.git", "https://user@gitlab.com/group/sub/proj"},
		{"/srv/git/a.git", "file:///srv/git/a.git"},
		{"/srv/git/a.git", "/srv/git/a"},
		{"file://localhost/srv/git/a.git", "/srv/git/a"},
		{`file://C:\srv\git\a.git`, `C:\srv\git\a.git`},
		{"file:///C:/srv/git/a.git", "C:/srv/git/a.git"},
	}
	for _, p := range same {
		if !sameRepository(p[0], p[1]) {
			t.Errorf("sameRepository(%q, %q) = false, want true", p[0], p[1])
		}
	}
	different := [][2]string{
		{"https://github.com/enr/gip.git", "https://github.com/enr/gip2.git"},
		{"https://github.com/enr/gip.git", "https://gitlab.com/enr/gip.git"},
		{"git@github.com:enr/gip.git", "git@github.com:other/gip.git"},
		{"/srv/git/A.git", "/srv/git/a.git"},
	}
	for _, p := range different {
		if sameRepository(p[0], p[1]) {
			t.Errorf("sameRepository(%q, %q) = true, want false", p[0], p[1])
		}
	}
}

// checkFixture is a repository tracking origin.git, a second clone of it and
// a plain directory.
type checkFixture struct {
	root, repo, clone, origin, notGit, cfg string
}

func newCheckFixture(t *testing.T) checkFixture {
	t.Helper()
	requireGit(t)
	root := t.TempDir()
	f := checkFixture{root: root, repo: setupBranchRepo(t, root), origin: filepath.Join(root, "origin.git"),
		clone: filepath.Join(root, "clone"), notGit: filepath.Join(root, "plain"), cfg: filepath.Join(root, ".gip")}
	runGit(t, root, "clone", "-q", f.origin, f.clone)
	makeDir(t, f.notGit)
	return f
}

func (f checkFixture) write(t *testing.T, projects ...gipProject) {
	t.Helper()
	writeConfig(t, f.cfg, projects...)
}

// checkEntry is a project of the check fixture, with its repository URL and
// optional extra branches.
func checkFixtureProject(name, path, repository string, branches ...string) gipProject {
	return gipProject{Name: name, LocalPath: path, Repository: repository, Branches: branches}
}

func disabled(p gipProject) gipProject {
	p.Disabled = true
	return p
}

func decodeCheckJSON(t *testing.T, r gipResult) checkOutputJSON {
	t.Helper()
	var res checkOutputJSON
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, r)
	}
	return res
}

// assertCheckIssue verifies the status of a project and, when message is not
// empty, that one of its issues contains it.
func assertCheckIssue(t *testing.T, p checkProjectJSON, status, message string) {
	t.Helper()
	if p.Status != status {
		t.Errorf("%s: status %q, want %q (issues %+v)", p.Name, p.Status, status, p.Issues)
	}
	if message == "" {
		return
	}
	for _, i := range p.Issues {
		if strings.Contains(i.Message, message) {
			return
		}
	}
	t.Errorf("%s: no issue containing %q in %+v", p.Name, message, p.Issues)
}

func TestCheckJSON_ReportsEachConfigurationProblem(t *testing.T) {
	f := newCheckFixture(t)
	root := f.root
	f.write(t,
		checkFixtureProject("good", f.repo, f.origin, "rel"),
		checkFixtureProject("nobranch", f.clone, "file://"+f.origin, "nope"),
		checkFixtureProject("wrongremote", filepath.Join(root, "work"), "https://example.com/other.git"),
		checkFixtureProject("missing", filepath.Join(root, "missing"), f.origin),
		checkFixtureProject("gone", filepath.Join(root, "gone"), filepath.Join(root, "gone.git")),
		checkFixtureProject("notgit", f.notGit, f.origin),
		checkFixtureProject("dup1", filepath.Join(root, "dup"), f.origin),
		checkFixtureProject("dup2", filepath.Join(root, "dup"), f.origin),
		disabled(checkFixtureProject("off", f.notGit, f.origin)))

	res := decodeCheckJSON(t, expectExit(t, exitFailure, "-f", f.cfg, "--json", "check", "--remote"))
	got := make(map[string]checkProjectJSON)
	for _, p := range res.Projects {
		got[p.Name] = p
	}
	if _, ok := got["off"]; ok {
		t.Errorf("disabled project without local work must not be reported")
	}
	want := map[string][2]string{
		"good":        {"ok", ""},
		"nobranch":    {"warning", "branch nope (in branches) not found locally"},
		"wrongremote": {"error", "no remote points to repository https://example.com/other.git"},
		"missing":     {"warning", "directory missing"},
		"gone":        {"error", "not reachable"},
		"notgit":      {"error", "not a git repository"},
		"dup1":        {"error", "local_path shared with dup2"},
		"dup2":        {"error", "local_path shared with dup1"},
	}
	for name, w := range want {
		if p, ok := got[name]; ok {
			assertCheckIssue(t, p, w[0], w[1])
		} else {
			t.Errorf("%s: not reported", name)
		}
	}
	wantSummary := checkSummaryJSON{Total: len(want), OK: 1, Warnings: 2, Errors: 5, DurationMs: res.Summary.DurationMs}
	if res.Summary != wantSummary {
		t.Errorf("summary = %+v, want %+v", res.Summary, wantSummary)
	}
}

func TestCheckText(t *testing.T) {
	f := newCheckFixture(t)
	good := checkFixtureProject("good", f.repo, f.origin)
	good.Tags = []string{"ok"}
	f.write(t, good, checkFixtureProject("notgit", f.notGit, f.origin))

	t.Run("clean selection exits OK", func(t *testing.T) {
		r := expectExit(t, exitOK, "-f", f.cfg, "check", "--tag", "ok")
		if !strings.Contains(r.stdout, "OK: 1   Errors: 0   Warnings: 0") {
			t.Errorf("want a clean check summary:\n%s", r)
		}
	})
	t.Run("error exits failure and is reported", func(t *testing.T) {
		r := expectExit(t, exitFailure, "-f", f.cfg, "check")
		if !strings.Contains(r.stdout, "[ERR]  local_path is not a git repository") {
			t.Errorf("want the error in the text report:\n%s", r)
		}
	})
}

func TestIsAuthError(t *testing.T) {
	auth := []string{
		"exit status 128: fatal: could not read Password for 'https://u@github.com': terminal prompts disabled",
		"exit status 128: git@github.com: Permission denied (publickey).",
		"exit status 128: remote: HTTP Basic: Access denied\nfatal: Authentication failed for 'https://gitlab.com/x.git/'",
	}
	for _, m := range auth {
		if !isAuthError(fmt.Errorf("%s", m)) {
			t.Errorf("isAuthError(%q) = false, want true", m)
		}
	}
	notAuth := "exit status 128: fatal: repository 'https://github.com/enr/nope.git/' not found"
	if isAuthError(fmt.Errorf("%s", notAuth)) {
		t.Errorf("isAuthError(%q) = true, want false: a missing repository is not an authentication error", notAuth)
	}
}

// disabledWorkFixture has an enabled project and disabled ones: with local
// work (frozen), clean, missing and not a repository.
func disabledWorkFixture(t *testing.T) checkFixture {
	t.Helper()
	f := newCheckFixture(t)
	work := filepath.Join(f.root, "frozen")
	runGit(t, f.root, "clone", "-q", f.origin, work)
	runGit(t, work, "commit", "-q", "--allow-empty", "-m", "local")
	writeFile(t, filepath.Join(work, "notes.txt"), "x")
	frozen := disabled(checkFixtureProject("frozen", work, f.origin))
	frozen.Tags = []string{"old"}
	f.write(t,
		checkFixtureProject("good", f.repo, f.origin),
		frozen,
		disabled(checkFixtureProject("cleanoff", f.clone, f.origin)),
		disabled(checkFixtureProject("missingoff", filepath.Join(f.root, "missing"), f.origin)),
		disabled(checkFixtureProject("notgitoff", f.notGit, f.origin)))
	return f
}

func TestCheck_DisabledProjectWithLocalWork_IsWarning(t *testing.T) {
	f := disabledWorkFixture(t)

	res := decodeCheckJSON(t, expectExit(t, exitOK, "-f", f.cfg, "--json", "check"))
	if len(res.Projects) != 2 || res.Projects[0].Name != "good" || res.Projects[1].Name != "frozen" {
		t.Fatalf("want good and frozen only, got %+v", res.Projects)
	}
	frozen := res.Projects[1]
	if !frozen.Disabled || res.Projects[0].Disabled {
		t.Errorf("disabled flags: want good=false frozen=true, got %+v", res.Projects)
	}
	assertCheckIssue(t, frozen, "warning", "disabled project with local work: uncommitted changes, main has 1 commit not pushed")
	if res.Summary.Total != 2 || res.Summary.OK != 1 || res.Summary.Warnings != 1 || res.Summary.Errors != 0 {
		t.Errorf("summary = %+v, want total 2, ok 1, warnings 1, errors 0", res.Summary)
	}
}

func TestCheck_DisabledProjectWithLocalWork_StrictIsError(t *testing.T) {
	f := disabledWorkFixture(t)

	r := expectExit(t, exitFailure, "-f", f.cfg, "--strict", "check", "--tag", "old")
	for _, want := range []string{"frozen (disabled)", "[ERR]  disabled project with local work", "(--strict)"} {
		if !strings.Contains(r.stdout+r.stderr, want) {
			t.Errorf("want %q in the text report:\n%s", want, r)
		}
	}
}

func TestCheck_DefaultBranch(t *testing.T) {
	f := newCheckFixture(t)
	withDefault := func(name, branch string) gipProject {
		p := checkFixtureProject(name, f.repo, f.origin)
		p.DefaultBranch = branch
		return p
	}
	f.write(t, withDefault("found", "rel"))
	res := decodeCheckJSON(t, expectExit(t, exitOK, "-f", f.cfg, "--json", "check"))
	assertCheckIssue(t, res.Projects[0], "ok", "")

	f.write(t, withDefault("lost", "nope"))
	res = decodeCheckJSON(t, expectExit(t, exitOK, "-f", f.cfg, "--json", "check"))
	assertCheckIssue(t, res.Projects[0], "warning", "default_branch nope not found locally or on the remote")
	expectExit(t, exitFailure, "-f", f.cfg, "--strict", "check")
}
