package main

import (
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPortableLocalPath(t *testing.T) {
	home := filepath.FromSlash("/home/u")
	work := filepath.Join(home, "work")
	cases := []struct {
		repo, configDir, want string
	}{
		{filepath.Join(work, "api"), work, "api"},
		{filepath.Join(work, "team", "api"), work, "team/api"},
		{filepath.Join(home, "other", "x"), work, "~/other/x"},
		{filepath.Join(home, "work", "api"), home, "~/work/api"},
		{filepath.Join(home, "x"), "", "~/x"},
		{filepath.FromSlash("/srv/repo"), work, filepath.FromSlash("/srv/repo")},
		{filepath.Join(home+"2", "x"), "", filepath.Join(home+"2", "x")},
	}
	for _, tc := range cases {
		if got := portableLocalPath(tc.repo, tc.configDir, home); got != tc.want {
			t.Errorf("portableLocalPath(%q, %q) = %q, want %q", tc.repo, tc.configDir, got, tc.want)
		}
	}
}

// makeOriginRepo creates a git repository with an origin remote.
func makeOriginRepo(t *testing.T, dir string) {
	t.Helper()
	makeDir(t, dir)
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "remote", "add", "origin", "https://example.com/"+filepath.Base(dir)+".git")
}

func readInitEntries(t *testing.T, data []byte) map[string]string {
	t.Helper()
	var entries []initEntry
	if err := yaml.Unmarshal(data, &entries); err != nil {
		t.Fatalf("invalid YAML: %v\n%s", err, data)
	}
	m := map[string]string{}
	for _, e := range entries {
		m[e.Name] = e.LocalPath
	}
	return m
}

// initFixture is a home with a repository under work/ and one directly in
// home, both with an origin.
func initFixture(t *testing.T) (root, home, work string) {
	t.Helper()
	root = t.TempDir()
	home = filepath.Join(root, "home")
	work = filepath.Join(home, "work")
	makeOriginRepo(t, filepath.Join(work, "api"))
	makeOriginRepo(t, filepath.Join(home, "dotfiles"))
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return root, home, work
}

func TestInit_OutputFile_PathsRelativeToItOrHome(t *testing.T) {
	_, home, work := initFixture(t)
	cfg := filepath.Join(work, ".gip")

	expectExit(t, exitOK, "init", home, "-o", cfg)
	got := readInitEntries(t, []byte(readFile(t, cfg)))
	if got["api"] != "api" || got["dotfiles"] != "~/dotfiles" {
		t.Errorf("local_path values = %v, want api: api, dotfiles: ~/dotfiles", got)
	}
	// The generated file works from any directory.
	expectExit(t, exitOK, "-f", cfg, "--strict", "list")
}

func TestInit_ExistingFileWithoutTerminal_ExitsUsage(t *testing.T) {
	_, home, work := initFixture(t)
	cfg := filepath.Join(work, ".gip")
	expectExit(t, exitOK, "init", home, "-o", cfg)

	r := expectExit(t, exitUsage, "init", home, "-o", cfg)
	if !strings.Contains(r.stderr, "--force") || !strings.Contains(r.stderr, "-o -") {
		t.Errorf("want the ways out (--force, -o -):\n%s", r)
	}
}

func TestInit_Stdout_YAMLOnStdoutProgressOnStderr(t *testing.T) {
	_, home, _ := initFixture(t)

	r := expectExit(t, exitOK, "init", home, "-o", "-")
	if !strings.Contains(r.stderr, "found api") || strings.Contains(r.stdout, "found") {
		t.Errorf("want progress on stderr only:\n%s", r)
	}
	if got := readInitEntries(t, []byte(r.stdout)); got["api"] != "~/work/api" {
		t.Errorf("local_path values = %v, want api: ~/work/api", got)
	}
}

func TestInit_Absolute_KeepsAbsolutePaths(t *testing.T) {
	_, home, work := initFixture(t)

	r := expectExit(t, exitOK, "init", home, "-o", "-", "--absolute")
	if got := readInitEntries(t, []byte(r.stdout)); got["api"] != filepath.Join(work, "api") {
		t.Errorf("local_path values = %v, want api: %s", got, filepath.Join(work, "api"))
	}
}

func TestInit_MissingDirectory_ExitsUsage(t *testing.T) {
	root, _, _ := initFixture(t)
	expectExit(t, exitUsage, "init", filepath.Join(root, "nope"))
}
