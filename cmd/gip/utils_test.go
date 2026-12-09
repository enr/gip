package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/urfave/cli/v2"
)

func TestProjectPath(t *testing.T) {
	// "~" is $HOME, like in the shell and in the lookup of ~/.gip.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GIP_TEST_SET", "/base")
	t.Setenv("GIP_TEST_UNSET", "") // restored at the end of the test
	os.Unsetenv("GIP_TEST_UNSET")

	cases := []struct {
		input   string
		want    string
		wantErr bool
	}{
		// bare ~ expands to home
		{"~", home, false},
		// ~/foo expands to home/foo
		{"~/foo", filepath.Join(home, "foo"), false},
		// ~bob/foo must NOT expand using current user's home
		{"~bob/foo", "~bob/foo", false},
		// ~stuff (no slash) must NOT expand
		{"~stuff", "~stuff", false},
		// absolute path passes through
		{"/tmp/bar", "/tmp/bar", false},
		// empty path must not silently resolve to the current directory
		{"", "", true},
		// a set variable is expanded
		{"$GIP_TEST_SET/x", "/base/x", false},
		// an unset variable must not expand to "" ("/x")
		{"$GIP_TEST_UNSET/x", "", true},
		{"  ", "", true},
	}
	for _, tc := range cases {
		got, err := projectPath(tc.input)
		if tc.wantErr && err == nil {
			t.Errorf("projectPath(%q): expected error, got nil", tc.input)
			continue
		}
		if !tc.wantErr && err != nil {
			t.Errorf("projectPath(%q): unexpected error: %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("projectPath(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestRepoProvider(t *testing.T) {
	cases := []struct {
		repo     string
		expected string
	}{
		{"git@github.com:enr/gip.git", "github.com"},
		{"git@gitlab.com:user/repo.git", "gitlab.com"},
		{"https://github.com/enr/gip.git", "github.com"},
		// empty repo → empty provider, no panic
		{"", ""},
		// SCP URL without @ → undetectable, empty
		{"github.com:enr/gip.git", ""},
	}
	for _, tc := range cases {
		p := &gipProject{Name: "test", Repository: tc.repo}
		got := p.repoProvider()
		if got != tc.expected {
			t.Errorf("repoProvider(%q) = %q, want %q", tc.repo, got, tc.expected)
		}
	}
}

func TestProjectsList_MissingRepository_LoadsWithWarning(t *testing.T) {
	withTestGlobals(t)
	fp := filepath.Join(t.TempDir(), "cfg.yml")
	writeFile(t, fp, "- name: norepo\n  local_path: /tmp/norepo\n")

	projects, warnings, err := projectsList(fp)
	if err != nil {
		t.Fatalf("projectsList: %v", err)
	}
	if len(projects) != 1 || projects[0].Name != "norepo" || projects[0].repoProvider() != "" {
		t.Fatalf("want norepo loaded without provider, got %+v", projects)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "norepo") || !strings.Contains(warnings[0], "repository") {
		t.Errorf("want one warning naming norepo and its repository, got %q", warnings)
	}
}

func TestIsProjectDir(t *testing.T) {
	// normal repo: .git is a directory
	dirRepo := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirRepo, ".git"), 0755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if !isProjectDir(dirRepo) {
		t.Errorf("isProjectDir(%q): expected true for dir-based .git, got false", dirRepo)
	}

	// worktree/submodule: .git is a file
	fileRepo := t.TempDir()
	f, err := os.Create(filepath.Join(fileRepo, ".git"))
	if err != nil {
		t.Fatalf("create .git file: %v", err)
	}
	f.Close()
	if !isProjectDir(fileRepo) {
		t.Errorf("isProjectDir(%q): expected true for file-based .git (worktree/submodule), got false", fileRepo)
	}

	// not a repo: no .git at all
	noRepo := t.TempDir()
	if isProjectDir(noRepo) {
		t.Errorf("isProjectDir(%q): expected false for dir without .git, got true", noRepo)
	}
}

func TestProjectsListDuplicateName(t *testing.T) {
	withTestGlobals(t)
	fp := writeConfig(t, filepath.Join(t.TempDir(), "dup.yaml"),
		gipProject{Name: "myproject", LocalPath: "/tmp/a", Repository: "git@github.com:x/a.git"},
		gipProject{Name: "myproject", LocalPath: "/tmp/b", Repository: "git@github.com:x/b.git"})

	_, _, err := projectsList(fp)
	if err == nil {
		t.Fatal("expected error for duplicate project name, got nil")
	}
	if !strings.Contains(err.Error(), fp) {
		t.Errorf("error message should contain the config file path, got: %v", err)
	}
}

// The YAML and JSON examples of testdata describe the same three projects.
func TestConfigParsing_YAMLAndJSONEquivalent(t *testing.T) {
	withTestGlobals(t)
	load := func(fp string) []gipProject {
		t.Helper()
		projects, _, err := projectsList(fp)
		if err != nil {
			t.Fatalf("reading %s: %v", fp, err)
		}
		if len(projects) != 3 {
			t.Fatalf("%s: want 3 projects, got %d", fp, len(projects))
		}
		for i := range projects {
			projects[i].baseDir = "" // the files are in the same directory anyway
		}
		return projects
	}
	fromYAML, fromJSON := load("../../testdata/linux.yaml"), load("../../testdata/linux.json")
	if !reflect.DeepEqual(fromYAML, fromJSON) {
		t.Errorf("YAML and JSON differ:\nyaml: %+v\njson: %+v", fromYAML, fromJSON)
	}
	if p := fromYAML[0]; p.Name == "" || p.LocalPath == "" || p.Repository == "" {
		t.Errorf("first project incomplete: %+v", p)
	}
}

func TestPullPolicy(t *testing.T) {
	cases := []struct {
		policy string
		never  bool
		always bool
		valid  bool
	}{
		{"never", true, false, true},
		{"NEVER", true, false, true},
		{" Never ", true, false, true},
		{"always", false, true, true},
		{"ALWAYS", false, true, true},
		{" Always ", false, true, true},
		{"", false, false, true},
		{"nver", false, false, false},
		{"allways", false, false, false},
		{"unknown", false, false, false},
	}
	for _, tc := range cases {
		p := &gipProject{PullPolicy: tc.policy}
		if got := p.pullNever(); got != tc.never {
			t.Errorf("pullNever(%q) = %v, want %v", tc.policy, got, tc.never)
		}
		if got := p.pullAlways(); got != tc.always {
			t.Errorf("pullAlways(%q) = %v, want %v", tc.policy, got, tc.always)
		}
		if got := p.isValidPullPolicy(); got != tc.valid {
			t.Errorf("isValidPullPolicy(%q) = %v, want %v", tc.policy, got, tc.valid)
		}
	}
}

func TestFilterByTag(t *testing.T) {
	projects := []gipProject{
		{Name: "frontend", Tags: []string{"work", "js"}},
		{Name: "backend", Tags: []string{"work", "go"}},
		{Name: "dotfiles", Tags: []string{"personal"}},
		{Name: "noTags"},
	}

	cases := []struct {
		tag       string
		wantNames []string
	}{
		{"", []string{"frontend", "backend", "dotfiles", "noTags"}}, // no filter → all
		{"work", []string{"frontend", "backend"}},
		{"js", []string{"frontend"}},
		{"personal", []string{"dotfiles"}},
		{"work,personal", []string{"frontend", "backend", "dotfiles"}}, // OR logic
		{"go", []string{"backend"}},
		{"unknown", nil},                              // no match
		{"  work  ", []string{"frontend", "backend"}}, // trim spaces
	}

	for _, tc := range cases {
		got := filterByTag(projects, tc.tag)
		if len(got) != len(tc.wantNames) {
			t.Errorf("filterByTag(%q): got %d results, want %d", tc.tag, len(got), len(tc.wantNames))
			continue
		}
		for i, p := range got {
			if p.Name != tc.wantNames[i] {
				t.Errorf("filterByTag(%q)[%d]: got %q, want %q", tc.tag, i, p.Name, tc.wantNames[i])
			}
		}
	}
}

func TestDefaultConfigFileCascade(t *testing.T) {
	withTestGlobals(t)

	t.Run("GIP_FILE takes precedence over local .gip", func(t *testing.T) {
		tmpDir := t.TempDir()
		envFile := filepath.Join(tmpDir, "env.yaml")
		if err := os.WriteFile(envFile, []byte("[]"), 0644); err != nil {
			t.Fatal(err)
		}
		localFile := filepath.Join(tmpDir, ".gip")
		if err := os.WriteFile(localFile, []byte("[]"), 0644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIP_FILE", envFile)
		t.Chdir(tmpDir)

		got, err := defaultConfigurationFilePath()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != envFile {
			t.Errorf("got %q, want %q", got, envFile)
		}
	})

	t.Run("local .gip found before ~/.gip", func(t *testing.T) {
		tmpDir := t.TempDir()
		localFile := filepath.Join(tmpDir, ".gip")
		if err := os.WriteFile(localFile, []byte("[]"), 0644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIP_FILE", "")
		t.Setenv("HOME", t.TempDir()) // home has no .gip
		t.Chdir(tmpDir)

		got, err := defaultConfigurationFilePath()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != localFile {
			t.Errorf("got %q, want %q", got, localFile)
		}
	})

	t.Run("falls back to ~/.gip when no local file", func(t *testing.T) {
		emptyDir := t.TempDir()
		homeDir := t.TempDir()
		homeFile := filepath.Join(homeDir, ".gip")
		if err := os.WriteFile(homeFile, []byte("[]"), 0644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIP_FILE", "")
		t.Setenv("HOME", homeDir)
		t.Setenv("USERPROFILE", homeDir) // Windows: os.UserHomeDir() reads USERPROFILE, not HOME
		t.Chdir(emptyDir)

		got, err := defaultConfigurationFilePath()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != homeFile {
			t.Errorf("got %q, want %q", got, homeFile)
		}
	})
}

func TestConfigurationFilePathMissing(t *testing.T) {
	// No GIP_FILE, no .gip in the working directory or in the home.
	withTestGlobals(t)
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)
	t.Setenv("GIP_FILE", "")
	t.Chdir(t.TempDir())

	withTestGlobals(t)
	app := &cli.App{}

	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	c := cli.NewContext(app, fs, nil)

	_, err := configurationFilePath(c)
	if err == nil {
		t.Errorf("Expected an error when configuration file is missing, got nil")
	}
}

func TestProjectsListRejectsUnknownKeys(t *testing.T) {
	withTestGlobals(t)
	fp := filepath.Join(t.TempDir(), "cfg.yml")
	cfg := "- name: a\n  repository: https://example.com/a.git\n  local_path: /tmp/a\n  pull-policy: never\n"
	if err := os.WriteFile(fp, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	_, _, err := projectsList(fp)
	if err == nil || !strings.Contains(err.Error(), "pull-policy") {
		t.Fatalf("expected error naming the unknown key, got %v", err)
	}
}

func TestProjectsListEmptyFile(t *testing.T) {
	withTestGlobals(t)
	fp := filepath.Join(t.TempDir(), "cfg.yml")
	if err := os.WriteFile(fp, nil, 0644); err != nil {
		t.Fatal(err)
	}
	projects, _, err := projectsList(fp)
	if err != nil || len(projects) != 0 {
		t.Fatalf("empty config: got %d projects, err %v", len(projects), err)
	}
}

func TestResolvedPathRelativeToConfig(t *testing.T) {
	withTestGlobals(t)
	dir := t.TempDir()
	fp := filepath.Join(dir, "cfg.yml")
	cfg := "- name: rel\n  repository: https://example.com/a.git\n  local_path: sub/repo\n" +
		"- name: abs\n  repository: https://example.com/b.git\n  local_path: /tmp/abs\n"
	if err := os.WriteFile(fp, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	// Run from elsewhere: the result must not depend on the working directory.
	t.Chdir(t.TempDir())
	projects, _, err := projectsList(fp)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"rel": filepath.Join(dir, "sub", "repo"), "abs": filepath.FromSlash("/tmp/abs")}
	for _, p := range projects {
		got, err := p.resolvedPath()
		if err != nil {
			t.Fatalf("%s: %v", p.Name, err)
		}
		if got != want[p.Name] {
			t.Errorf("%s: resolvedPath = %q, want %q", p.Name, got, want[p.Name])
		}
	}
}

func TestTrimProject(t *testing.T) {
	var warnings []string
	warn := func(format string, args ...interface{}) { warnings = append(warnings, fmt.Sprintf(format, args...)) }
	p := gipProject{Name: " web", LocalPath: "/tmp/web\t", Repository: "https://example.com/web.git ",
		PullPolicy: "never ", Tags: []string{" work", "js"}, Branches: []string{"rel "}, DefaultBranch: " develop"}
	trimProject(&p, warn)
	want := gipProject{Name: "web", LocalPath: "/tmp/web", Repository: "https://example.com/web.git",
		PullPolicy: "never", Tags: []string{"work", "js"}, Branches: []string{"rel"}, DefaultBranch: "develop"}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("got %+v, want %+v", p, want)
	}
	if len(warnings) != 7 || !strings.Contains(warnings[1], `project "web": leading or trailing spaces removed from repository "https://example.com/web.git "`) {
		t.Fatalf("expected one warning per trimmed value, got %q", warnings)
	}

	warnings = nil
	trimProject(&p, warn)
	if len(warnings) != 0 {
		t.Fatalf("expected no warning on clean values, got %q", warnings)
	}
}

func TestProjectsListTrimsValues(t *testing.T) {
	withTestGlobals(t)
	cfg := filepath.Join(t.TempDir(), ".gip")
	content := "- name: web\n  local_path: \"/tmp/web \"\n  repository: \"https://example.com/web.git \"\n"
	if err := os.WriteFile(cfg, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	projects, warnings, err := projectsList(cfg)
	if err != nil {
		t.Fatalf("projectsList: %v", err)
	}
	if projects[0].Repository != "https://example.com/web.git" || projects[0].LocalPath != "/tmp/web" {
		t.Fatalf("values not trimmed: %+v", projects[0])
	}
	if len(warnings) != 2 {
		t.Fatalf("expected two warnings, got %q", warnings)
	}
}

func TestValidateProject_DefaultBranch(t *testing.T) {
	withTestGlobals(t)
	for value, invalid := range map[string]bool{"": false, "develop": false, "release/1.x": false, "-x": true, "my branch": true} {
		var warnings []string
		warn := func(format string, args ...interface{}) { warnings = append(warnings, fmt.Sprintf(format, args...)) }
		p := gipProject{Name: "web", LocalPath: "/tmp/web", Repository: "https://example.com/web.git", DefaultBranch: value}
		validateProject(0, p, warn)
		if got := len(warnings) == 1 && strings.Contains(warnings[0], "invalid default_branch"); got != invalid {
			t.Errorf("default_branch %q: warnings %q", value, warnings)
		}
		if want := map[bool]string{false: value, true: ""}[invalid]; p.defaultBranch() != want {
			t.Errorf("default_branch %q: defaultBranch() = %q, want %q", value, p.defaultBranch(), want)
		}
	}
}
