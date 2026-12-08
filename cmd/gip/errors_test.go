package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestErrorHint(t *testing.T) {
	cases := map[string]string{
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled": "authentication required",
		"git@github.com: Permission denied (publickey).":                                     "SSH key rejected",
		"Host key verification failed.":                                                      "unknown SSH host key",
		"fatal: unable to access 'https://x/': Could not resolve host: x":                    "host not resolved",
		"ssh: connect to host x port 22: Connection timed out":                               "server not reachable",
		"fatal: unable to access 'https://x/': SSL certificate problem: self-signed":         "TLS certificate",
		"remote: Repository not found.\nfatal: repository 'https://x/y.git/' not found":      "repository not found",
		"fatal: repository 'x' does not exist":                                               "repository not found",
		"fatal: destination path '/a' already exists and is not an empty directory.":         "local_path is not empty",
		"fatal: not a git repository (or any of the parent directories): .git":               "not a git repository",
		"fatal: Unable to create '/r/.git/index.lock': File exists.":                         "another git process",
		"There is no tracking information for the current branch.":                           "no upstream",
		"You are not currently on a branch.":                                                 "detached HEAD",
		"error: Your local changes to the following files would be overwritten by merge":     "commit or stash",
		"fatal: Not possible to fast-forward, aborting.":                                     "branches diverged",
		"fatal: couldn't find remote ref main":                                               "no longer exists on the remote",
		`exec: "nosuchcmd": executable file not found in $PATH`:                              "command not found",
		"exit status 1": "",
	}
	for msg, want := range cases {
		got := errorHint(msg)
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("errorHint(%q) = %q, want it to mention %q", msg, got, want)
		}
	}
}

// actionableFixture is a configuration with a missing directory ("gone") and
// a directory that is not a repository ("notgit").
func actionableFixture(t *testing.T) (root, cfg, notGit string) {
	t.Helper()
	root = t.TempDir()
	notGit = filepath.Join(root, "notgit")
	makeDir(t, notGit)
	cfg = writeConfig(t, filepath.Join(root, "gip.yml"),
		gipProject{Name: "gone", LocalPath: filepath.Join(root, "gone"), Repository: "x"},
		gipProject{Name: "notgit", LocalPath: notGit, Repository: "x"})
	return root, cfg, notGit
}

// The errors a user meets first say what to do.
func TestActionableErrors_UnexpectedArgumentSuggestsTag(t *testing.T) {
	_, cfg, _ := actionableFixture(t)
	for _, cmd := range []string{"status", "statusfull", "list", "pull", "fetch", "branch", "releases", "check"} {
		t.Run(cmd, func(t *testing.T) {
			r := expectExit(t, exitUsage, "-f", cfg, cmd, "frontend")
			if !strings.Contains(r.stderr, `unexpected argument "frontend"`) || !strings.Contains(r.stderr, "--tag") {
				t.Errorf("want the argument named and --tag suggested:\n%s", r)
			}
		})
	}
}

func TestActionableErrors_MissingAndNonGitDirectoriesExplained(t *testing.T) {
	root, cfg, notGit := actionableFixture(t)
	installFakeGit(t, nil)

	r := expectExit(t, exitOK, "-f", cfg, "status")
	if want := "gone: " + filepath.Join(root, "gone") + " does not exist (clone it with 'gip pull --all'"; !strings.Contains(r.stderr, want) {
		t.Errorf("want %q:\n%s", want, r)
	}
	if want := "notgit: " + notGit + " is not a git repository"; !strings.Contains(r.stderr, want) {
		t.Errorf("want %q:\n%s", want, r)
	}
}

func TestActionableErrors_IgnoreMissingHidesWarning(t *testing.T) {
	_, cfg, _ := actionableFixture(t)
	installFakeGit(t, nil)

	if r := expectExit(t, exitOK, "-f", cfg, "-m", "status"); strings.Contains(r.stderr, "does not exist") {
		t.Errorf("-m must hide the missing directory warning:\n%s", r)
	}
}

func TestActionableErrors_GitNotInPath(t *testing.T) {
	root, cfg, _ := actionableFixture(t)
	t.Setenv("PATH", root) // no git here

	r := expectExit(t, exitFailure, "-f", cfg, "status")
	if !strings.Contains(r.stderr, "git executable not found in PATH: install git") {
		t.Errorf("want the install hint:\n%s", r)
	}
}
