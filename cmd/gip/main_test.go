package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// timeoutGuard bounds the runs whose git is stopped by --timeout=1 while the
// fake git would sleep 30 s: far above the timeout, far below the sleep.
const timeoutGuard = 15 * time.Second

func TestMissingConfigFile_ExitsUsageWithoutBanner(t *testing.T) {
	r := expectExit(t, exitUsage, "-f", filepath.Join(t.TempDir(), "nope.yml"), "status")
	if !strings.Contains(r.stderr, "nope.yml") {
		t.Errorf("the error must name the configuration file:\n%s", r)
	}
	if strings.Contains(r.stdout+r.stderr, "Something gone wrong:") {
		t.Errorf("noisy banner in the output:\n%s", r)
	}
}

// --- parallelism and timeouts (fake git, no wall-clock oracle) ---

// parallelProjects creates three projects and a fake git whose subcommand
// sub lasts 300 ms, so that runs started together overlap.
func parallelProjects(t *testing.T, sub string) (*fakeGit, string) {
	t.Helper()
	root := t.TempDir()
	var dirs []string
	for _, n := range []string{"repo1", "repo2", "repo3"} {
		dirs = append(dirs, filepath.Join(root, n))
		makeGitRepo(t, dirs[len(dirs)-1])
	}
	cfg := makeConfig(t, filepath.Join(root, ".gip"), dirs...)
	return installFakeGit(t, fakeGitRules{sub: {Sleep: 300 * time.Millisecond}}), cfg
}

func TestPull_SeveralProjects_RunsGitPullConcurrently(t *testing.T) {
	fake, cfg := parallelProjects(t, "pull")
	// --force: no dirty check, a single git call per project.
	expectExit(t, exitOK, "-f", cfg, "pull", "--force")
	if calls := fake.calls(t, "pull"); len(calls) != 3 {
		t.Fatalf("want 3 git pull runs, got %+v", calls)
	}
	if peak := fake.maxConcurrent(t, "pull"); peak < 2 {
		t.Errorf("git pull runs never overlapped (peak %d): pull is serial", peak)
	}
}

func TestPull_JobsOne_RunsGitPullSerially(t *testing.T) {
	fake, cfg := parallelProjects(t, "pull")
	expectExit(t, exitOK, "-f", cfg, "pull", "--force", "-j", "1")
	if peak := fake.maxConcurrent(t, "pull"); peak != 1 {
		t.Errorf("-j 1: want one git pull at a time, peak %d", peak)
	}
}

func TestFetch_SeveralProjects_RunsGitFetchConcurrently(t *testing.T) {
	fake, cfg := parallelProjects(t, "fetch")
	expectExit(t, exitOK, "-f", cfg, "fetch")
	if calls := fake.calls(t, "fetch"); len(calls) != 3 {
		t.Fatalf("want 3 git fetch runs, got %+v", calls)
	}
	if peak := fake.maxConcurrent(t, "fetch"); peak < 2 {
		t.Errorf("git fetch runs never overlapped (peak %d): fetch is serial", peak)
	}
}

// hungProject is one project whose git subcommand sub hangs for 30 s.
func hungProject(t *testing.T, sub string) (*fakeGit, string) {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "repo1")
	makeGitRepo(t, repo)
	cfg := makeConfig(t, filepath.Join(root, ".gip"), repo)
	return installFakeGit(t, fakeGitRules{sub: {Sleep: 30 * time.Second}}), cfg
}

// assertTimedOut checks that a run stopped by --timeout=1 failed in time
// with an error naming the timeout.
func assertTimedOut(t *testing.T, r gipResult) {
	t.Helper()
	if r.code != exitFailure {
		t.Fatalf("want exit %d for a timed out project, got %s", exitFailure, r)
	}
	if r.elapsed > timeoutGuard {
		t.Errorf("took %v: --timeout=1 not applied", r.elapsed)
	}
	p := mustProject(t, decodeCommandJSON(t, r), "repo1")
	if p.Status != "error" || !strings.Contains(p.Error, "timed out after 1s") {
		t.Errorf("want an error naming the timeout, got %+v", p)
	}
}

func TestFetch_HungGit_StoppedByTimeout(t *testing.T) {
	_, cfg := hungProject(t, "fetch")
	assertTimedOut(t, runGipIn(t, "", "-f", cfg, "--json", "fetch", "--timeout=1"))
}

func TestPull_HungGit_StoppedByTimeout(t *testing.T) {
	_, cfg := hungProject(t, "pull")
	assertTimedOut(t, runGipIn(t, "", "-f", cfg, "--json", "pull", "--force", "--timeout=1"))
}

func TestExec_HungCommand_StoppedByTimeout(t *testing.T) {
	// The fake git is the hung command run by exec.
	_, cfg := hungProject(t, "status")
	assertTimedOut(t, runGipIn(t, "", "-f", cfg, "--json", "exec", "--timeout=1", "--", "git", "status"))
}

// --- dry run ---

func TestNoop_RunsNoGitCommandAndPrintsDryRunLines(t *testing.T) {
	for _, args := range [][]string{{"pull"}, {"fetch"}, {"exec", "--", "git", "log"}} {
		t.Run(args[0], func(t *testing.T) {
			root := t.TempDir()
			repo := filepath.Join(root, "repo1")
			makeGitRepo(t, repo)
			cfg := makeConfig(t, filepath.Join(root, ".gip"), repo)
			fake := installFakeGit(t, nil)

			r := expectExit(t, exitOK, append([]string{"--noop", "-f", cfg}, args...)...)
			if calls := fake.calls(t, ""); len(calls) != 0 {
				t.Errorf("--noop ran git: %+v", calls)
			}
			if !strings.Contains(r.stdout, "[DRY-RUN]") || !strings.Contains(r.stdout, repo) {
				t.Errorf("want a [DRY-RUN] line naming %s:\n%s", repo, r)
			}
			if !strings.Contains(r.stdout, "DRY-RUN — no operations performed") {
				t.Errorf("want the dry-run note under the summary:\n%s", r)
			}
		})
	}
}

// --- configuration lookup ---

func TestList_PrintsTableWithHeadersAndProject(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "alpha")
	runGit(t, root, "init", "-q", repo)
	cfg := writeConfig(t, filepath.Join(root, ".gip"), project("alpha", repo))

	r := expectExit(t, exitOK, "-f", cfg, "list")
	lines := strings.Split(r.stdout, "\n")
	for _, col := range []string{"NAME", "BRANCH", "STATUS", "PATH", "POLICY", "PROVIDER"} {
		if !strings.Contains(lines[0], col) {
			t.Errorf("header %q missing from %q", col, lines[0])
		}
	}
	row := lineWith(r.stdout, "alpha")
	if !strings.Contains(row, repo) || !strings.Contains(row, "default") || !strings.Contains(row, "example.com") {
		t.Errorf("want alpha's row with its path, policy and provider, got %q\n%s", row, r)
	}
}

// lineWith returns the first line of out starting with prefix, or "".
func lineWith(out, prefix string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, prefix) {
			return l
		}
	}
	return ""
}

func TestConfigLookup_LocalGipFile(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo1")
	makeGitRepo(t, repo)
	workDir := filepath.Join(root, "workspace")
	cfg := makeConfig(t, filepath.Join(workDir, ".gip"), repo)
	installFakeGit(t, nil)

	t.Run("used without -f and announced on stderr", func(t *testing.T) {
		r := runGipIn(t, workDir, "list")
		if r.code != exitOK || !strings.Contains(r.stdout, "repo1") {
			t.Fatalf("want repo1 listed from the local .gip, got %s", r)
		}
		if !strings.Contains(r.stderr, "using configuration "+cfg) {
			t.Errorf("want the configuration path on stderr, got %s", r)
		}
		if strings.Contains(r.stdout, "using configuration") {
			t.Errorf("the configuration path must not go to stdout:\n%s", r)
		}
	})
	t.Run("--quiet hides the announcement", func(t *testing.T) {
		r := runGipIn(t, workDir, "--quiet", "list")
		if r.code != exitOK || strings.Contains(r.stdout+r.stderr, "using configuration") {
			t.Errorf("--quiet must hide the configuration path, got %s", r)
		}
	})
}

func TestConfigLookup_GIPFILE(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo1")
	makeGitRepo(t, repo)
	installFakeGit(t, nil)

	t.Run("used without -f", func(t *testing.T) {
		t.Setenv("GIP_FILE", makeConfig(t, filepath.Join(root, "custom.yaml"), repo))
		if r := expectExit(t, exitOK, "list"); !strings.Contains(r.stdout, "repo1") {
			t.Errorf("want repo1 from the GIP_FILE configuration:\n%s", r)
		}
	})
	t.Run("missing file is a usage error", func(t *testing.T) {
		t.Setenv("GIP_FILE", filepath.Join(root, "nope.yaml"))
		if r := expectExit(t, exitUsage, "list"); !strings.Contains(r.stderr, "GIP_FILE") {
			t.Errorf("want the error to name GIP_FILE:\n%s", r)
		}
	})
}

// --- summary ---

func TestStatus_PrintsSummaryLine(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo1")
	makeGitRepo(t, repo)
	cfg := makeConfig(t, filepath.Join(root, ".gip"), repo)
	installFakeGit(t, nil)

	r := expectExit(t, exitOK, "-f", cfg, "status")
	if !strings.Contains(r.stdout, "OK: 1   Errors: 0   Skipped: 0   Duration:") {
		t.Errorf("want the summary line with one project OK:\n%s", r)
	}
}

// errorProjects returns a configuration with a readable repository ("good")
// and one git cannot read ("broken", an empty .git directory).
func errorProjects(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	good, broken := filepath.Join(root, "good"), filepath.Join(root, "broken")
	runGit(t, root, "init", "-q", good)
	makeGitRepo(t, broken)
	t.Setenv("GIT_CEILING_DIRECTORIES", root)
	return writeConfig(t, filepath.Join(root, ".gip"), project("good", good), project("broken", broken))
}

func TestStatus_ErrorsLast_ListsErrorsAfterSummary(t *testing.T) {
	cfg := errorProjects(t)

	r := expectExit(t, exitFailure, "-f", cfg, "status", "--errors-last")
	summary, section := strings.Index(r.stdout, "OK: 1   Errors: 1"), strings.Index(r.stdout, "── Errors")
	errLine := strings.Index(r.stdout, "[ERR] broken")
	if summary < 0 || section < summary || errLine < section {
		t.Errorf("want the summary, then the Errors section with broken:\n%s", r)
	}
	if strings.Contains(r.stdout[section:], "good") {
		t.Errorf("the Errors section must list only failed projects:\n%s", r)
	}
}

func TestStatus_WithoutErrorsLast_NoErrorsSection(t *testing.T) {
	cfg := errorProjects(t)
	if r := expectExit(t, exitFailure, "-f", cfg, "status"); strings.Contains(r.stdout, "── Errors") {
		t.Errorf("Errors section printed without --errors-last:\n%s", r)
	}
}

// --- filters ---

func TestStatus_TagFilter_ProcessesOnlyTaggedProjects(t *testing.T) {
	root := t.TempDir()
	work, personal := project("repo1", filepath.Join(root, "repo1")), project("repo2", filepath.Join(root, "repo2"))
	work.Tags, personal.Tags = []string{"work"}, []string{"personal"}
	makeGitRepo(t, work.LocalPath)
	makeGitRepo(t, personal.LocalPath)
	cfg := writeConfig(t, filepath.Join(root, ".gip"), work, personal)
	fake := installFakeGit(t, nil)

	env := decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "status", "--tag", "work"))
	if len(env.Projects) != 1 || env.Projects[0].Name != "repo1" || env.Projects[0].Status != "ok" {
		t.Fatalf("want only repo1, processed; got %+v", env.Projects)
	}
	for _, c := range fake.calls(t, "") {
		if c.dir == personal.LocalPath {
			t.Errorf("git ran in the filtered-out project: %+v", c)
		}
	}
}

func TestBranch_PrintsTableWithCurrentBranch(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo1")
	makeGitRepo(t, repo)
	cfg := makeConfig(t, filepath.Join(root, ".gip"), repo)
	installFakeGit(t, fakeGitRules{"*": {Stdout: "main\n"}})

	r := expectExit(t, exitOK, "-f", cfg, "branch")
	if !strings.Contains(r.stdout, "NAME") {
		t.Errorf("want the table header:\n%s", r)
	}
	if row := lineWith(r.stdout, "repo1"); !strings.Contains(row, "main") {
		t.Errorf("want repo1 on branch main, got row %q\n%s", row, r)
	}
}

// --- init ---

func TestInit_RepositoryWithOrigin_WritesProjectEntry(t *testing.T) {
	root := t.TempDir()
	repoDir := filepath.Join(root, "myproject")
	runGit(t, root, "init", "-q", repoDir)
	runGit(t, repoDir, "remote", "add", "origin", "https://example.com/myproject.git")
	out := filepath.Join(root, "out.yaml")

	expectExit(t, exitOK, "init", "--output", out, "--force", repoDir)
	entries := readInitEntries(t, []byte(readFile(t, out)))
	if len(entries) != 1 || entries["myproject"] == "" {
		t.Fatalf("want one entry named myproject, got %v", entries)
	}
	if data := readFile(t, out); !strings.Contains(data, "repository: https://example.com/myproject.git") {
		t.Errorf("want the origin URL as repository:\n%s", data)
	}
}

func TestInit_NoRepositories_ExitsOK(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "empty")
	makeDir(t, empty)
	expectExit(t, exitOK, "init", "--output", filepath.Join(root, "out.yaml"), "--force", empty)
}

func TestInit_SameDirectoryNames_GetDistinctProjectNames(t *testing.T) {
	root := t.TempDir()
	scan := filepath.Join(root, "work")
	for _, sub := range []string{"a", "b"} {
		repo := filepath.Join(scan, sub, "api")
		makeDir(t, repo)
		runGit(t, repo, "init", "-q")
		runGit(t, repo, "remote", "add", "origin", "https://example.com/"+sub+"/api.git")
	}
	out := filepath.Join(root, "out.yaml")

	expectExit(t, exitOK, "init", "--output", out, "--force", scan)
	expectExit(t, exitOK, "-f", out, "list")
	entries := readInitEntries(t, []byte(readFile(t, out)))
	if _, a := entries["a/api"]; !a {
		t.Errorf("want a project named a/api, got %v", entries)
	}
	if _, b := entries["b/api"]; !b {
		t.Errorf("want a project named b/api, got %v", entries)
	}
}

// --- fetch ---

func TestFetch_PullPolicyNever_SkipsWithoutGit(t *testing.T) {
	root := t.TempDir()
	p := project("repo1", filepath.Join(root, "repo1"))
	p.PullPolicy = "never"
	makeGitRepo(t, p.LocalPath)
	cfg := writeConfig(t, filepath.Join(root, ".gip"), p)
	fake := installFakeGit(t, nil)

	env := decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "fetch"))
	if got := mustProject(t, env, "repo1"); got.Status != "skipped" || got.Reason != reasonPullNever {
		t.Errorf("want repo1 skipped for %q, got %+v", reasonPullNever, got)
	}
	if calls := fake.calls(t, "fetch"); len(calls) != 0 {
		t.Errorf("git fetch ran on a pull_policy: never project: %+v", calls)
	}
}

// --- exec ---

func singleProject(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "repo1")
	makeGitRepo(t, repo)
	return repo, makeConfig(t, filepath.Join(root, ".gip"), repo)
}

func TestExec_RunsCommandInProjectDirectory(t *testing.T) {
	repo, cfg := singleProject(t)
	fake := installFakeGit(t, fakeGitRules{"log": {Stdout: "hello-gip\n"}})

	r := expectExit(t, exitOK, "-f", cfg, "exec", "--", "git", "log")
	if !strings.Contains(r.stdout, "hello-gip") {
		t.Errorf("want the command output:\n%s", r)
	}
	if calls := fake.calls(t, "log"); len(calls) != 1 || !samePath(calls[0].dir, repo) {
		t.Errorf("want one run in %s, got %+v", repo, calls)
	}
}

func TestExec_NoCommand_ExitsUsage(t *testing.T) {
	_, cfg := singleProject(t)
	if r := expectExit(t, exitUsage, "-f", cfg, "exec"); r.stderr == "" {
		t.Errorf("want an explanation on stderr:\n%s", r)
	}
}

func TestExec_FailingCommand_ExitsFailureWithItsExitCode(t *testing.T) {
	_, cfg := singleProject(t)
	installFakeGit(t, fakeGitRules{"*": {Exit: 3, Stderr: "boom\n"}})

	p := mustProject(t, decodeCommandJSON(t, expectExit(t, exitFailure, "-f", cfg, "--json", "exec", "--", "git", "log")), "repo1")
	if p.Status != "error" || p.Exec == nil || p.Exec.ExitCode != 3 || p.Exec.Stderr != "boom\n" {
		t.Errorf("want an error with exit code 3 and the stderr, got %+v (exec %+v)", p, p.Exec)
	}
}

func TestExec_FilterCheckFails_CommandNotRun(t *testing.T) {
	_, cfg := singleProject(t)
	fake := installFakeGit(t, fakeGitRules{"status": {Exit: 128, Stderr: "fatal: not a git repository\n"}})

	r := expectExit(t, exitFailure, "-f", cfg, "exec", "--dirty", "--", "git", "log")
	if calls := fake.calls(t, "log"); len(calls) != 0 {
		t.Errorf("the command ran although the repository state could not be read: %+v", calls)
	}
	if !strings.Contains(r.stdout+r.stderr, "checking repository state") {
		t.Errorf("want the filter-check error:\n%s", r)
	}
}

func TestExec_EmptyLocalPath_ReportedNotResolvedToCwd(t *testing.T) {
	root := t.TempDir()
	cwdRepo := filepath.Join(root, "cwdrepo")
	makeGitRepo(t, cwdRepo)
	cfg := writeConfig(t, filepath.Join(root, "cfg.yml"), project("x", ""))
	fake := installFakeGit(t, nil)

	// Run from inside a repository: an empty path must not resolve to it.
	r := runGipIn(t, cwdRepo, "-f", cfg, "--json", "exec", "--", "git", "log")
	if r.code != exitFailure {
		t.Fatalf("want exit %d, got %s", exitFailure, r)
	}
	if !strings.Contains(r.stdout+r.stderr, "empty local_path") {
		t.Errorf("want the empty local_path error:\n%s", r)
	}
	if calls := fake.calls(t, ""); len(calls) != 0 {
		t.Errorf("the command ran for a project without local_path: %+v", calls)
	}
}

// --- pull and the working tree ---

// dirtyStatus is a porcelain v2 status with one unstaged modified file.
const dirtyStatus = "# branch.head main\n1 .M N... 100644 100644 100644 aaa bbb file.txt\n"

func TestPull_DirtyRepository_SkippedWithoutForce(t *testing.T) {
	_, cfg := singleProject(t)
	fake := installFakeGit(t, fakeGitRules{"status": {Stdout: dirtyStatus}})

	p := mustProject(t, decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "pull")), "repo1")
	if p.Status != "skipped" || p.Reason != reasonUncommitted {
		t.Errorf("want repo1 skipped for %q, got %+v", reasonUncommitted, p)
	}
	if calls := fake.calls(t, "pull"); len(calls) != 0 {
		t.Errorf("git pull ran on a dirty repository: %+v", calls)
	}
}

func TestPull_DirtyRepository_PulledWithForce(t *testing.T) {
	repo, cfg := singleProject(t)
	fake := installFakeGit(t, fakeGitRules{"status": {Stdout: dirtyStatus}})

	expectExit(t, exitOK, "-f", cfg, "pull", "--force")
	if calls := fake.calls(t, "pull"); len(calls) != 1 || !samePath(calls[0].dir, repo) {
		t.Errorf("want one git pull in %s, got %+v", repo, calls)
	}
}

func TestPull_DirtyCheckFails_ErrorAndNoPull(t *testing.T) {
	_, cfg := singleProject(t)
	fake := installFakeGit(t, fakeGitRules{"status": {Exit: 128, Stderr: "fatal: index file corrupt\n"}})

	p := mustProject(t, decodeCommandJSON(t, expectExit(t, exitFailure, "-f", cfg, "--json", "pull")), "repo1")
	if p.Status != "error" || !strings.Contains(p.Error, "checking repository state") {
		t.Errorf("want the dirty-check error, got %+v", p)
	}
	if calls := fake.calls(t, "pull"); len(calls) != 0 {
		t.Errorf("git pull ran although the dirty check failed: %+v", calls)
	}
}

func TestPull_DirtyFilterWithoutForce_ExitsUsage(t *testing.T) {
	_, cfg := singleProject(t)
	if r := expectExit(t, exitUsage, "-f", cfg, "pull", "--dirty"); !strings.Contains(r.stderr, "--force") {
		t.Errorf("want the error to mention --force:\n%s", r)
	}
}

func TestPull_AllWithFailingClone_ReportsProjectError(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	p := project("gone", filepath.Join(root, "gone"))
	p.Repository = filepath.Join(root, "no-such-origin.git")
	cfg := writeConfig(t, filepath.Join(root, ".gip"), p)

	got := mustProject(t, decodeCommandJSON(t, expectExit(t, exitFailure, "-f", cfg, "--json", "pull", "--all")), "gone")
	if got.Status != "error" || got.Error == "" {
		t.Errorf("want the clone error on the project, got %+v", got)
	}
}

func TestPull_ShowSkipped_ListsSkippedProjectsWithReason(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo1")
	makeGitRepo(t, repo)
	cfg := makeConfig(t, filepath.Join(root, ".gip"), repo, filepath.Join(root, "missing"))
	installFakeGit(t, nil)

	t.Run("without --show-skipped", func(t *testing.T) {
		if r := expectExit(t, exitOK, "-f", cfg, "pull"); strings.Contains(r.stdout, "[SKIP]") {
			t.Errorf("skipped section printed without --show-skipped:\n%s", r)
		}
	})
	t.Run("with --show-skipped", func(t *testing.T) {
		r := expectExit(t, exitOK, "-f", cfg, "pull", "--show-skipped")
		if !strings.Contains(r.stdout, "[SKIP] repo2 — "+reasonDirMissing) {
			t.Errorf("want repo2 listed with its reason:\n%s", r)
		}
		if strings.Contains(r.stdout, "[SKIP] repo1") {
			t.Errorf("pulled project listed as skipped:\n%s", r)
		}
	})
}

// --- list ---

func TestListJSON_ReportsResolvedLocalPath(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "-q", filepath.Join(root, "repo1"))
	cfg := writeConfig(t, filepath.Join(root, "cfg.yml"), project("repo1", "repo1"))

	got := decodeListJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "list"))
	if want := filepath.Join(root, "repo1"); len(got.Projects) != 1 || got.Projects[0].LocalPath != want {
		t.Fatalf("want local_path %q, got %+v", want, got.Projects)
	}
}

func TestList_All_ShowsDisabledProjects(t *testing.T) {
	root := t.TempDir()
	on, off := project("on", filepath.Join(root, "on")), project("off", filepath.Join(root, "off"))
	off.Disabled = true
	runGit(t, root, "init", "-q", on.LocalPath)
	runGit(t, root, "init", "-q", off.LocalPath)
	cfg := writeConfig(t, filepath.Join(root, ".gip"), on, off)

	if got := decodeListJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "list")); len(got.Projects) != 1 || got.Projects[0].Name != "on" {
		t.Errorf("without --all: want only the enabled project, got %+v", got.Projects)
	}
	got := decodeListJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "list", "--all"))
	disabled := map[string]bool{}
	for _, p := range got.Projects {
		disabled[p.Name] = p.Disabled
	}
	if len(disabled) != 2 || disabled["on"] || !disabled["off"] {
		t.Errorf("--all: want on and off (disabled), got %+v", got.Projects)
	}
}

func decodeListJSON(t *testing.T, r gipResult) listOutputJSON {
	t.Helper()
	var out listOutputJSON
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, r)
	}
	return out
}

// --- small helpers ---

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}

func makeDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

// samePath compares two paths after resolving symbolic links (macOS /tmp).
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}
