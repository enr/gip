package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSkipKindOf(t *testing.T) {
	cases := map[string]skipKind{
		reasonNotProjectDir:             skipMissing,
		reasonDirMissing:                skipMissing,
		reasonBranchMissing:             skipMissing,
		reasonBaseMissing + ": develop": skipMissing,
		reasonPullNever:                 skipProtected,
		reasonUncommitted:               skipProtected,
		"not behind":                    skipFiltered,
		"not dirty":                     skipFiltered,
		"in sync":                       skipFiltered,
	}
	for reason, want := range cases {
		if got := skipKindOf(reason); got != want {
			t.Errorf("skipKindOf(%q) = %s, want %s", reason, got, want)
		}
	}
}

func TestStrictResult(t *testing.T) {
	missing := opResult{project: "p", status: opSkipped, reason: reasonDirMissing}
	filtered := opResult{project: "p", status: opSkipped, reason: "not dirty"}

	withTestGlobals(t)
	if r := strictResult(missing); r.status != opSkipped {
		t.Errorf("without --strict a missing directory is skipped, got %v", r.status)
	}
	strictMode = true
	if r := strictResult(missing); r.status != opError || !strings.Contains(r.err.Error(), "--strict") {
		t.Errorf("with --strict a missing directory is an error, got %+v", r)
	}
	if r := strictResult(filtered); r.status != opSkipped {
		t.Errorf("--strict must not change filtered projects, got %v", r.status)
	}
}

func TestCountsSkipDetail(t *testing.T) {
	tr := newTracker(4)
	tr.results = []opResult{
		{status: opOK},
		{status: opSkipped, reason: reasonDirMissing},
		{status: opSkipped, reason: "not dirty"},
		{status: opSkipped, reason: "not ahead"},
	}
	n := tr.counts()
	if n.ok != 1 || n.skipped != 3 || n.skippedBy[skipMissing] != 1 || n.skippedBy[skipProtected] != 0 || n.skippedBy[skipFiltered] != 2 {
		t.Fatalf("counts = %+v", n)
	}
	if got := n.skipDetail(); got != " (missing 1, filtered 2)" {
		t.Errorf("skipDetail = %q", got)
	}
	if got := (resultCounts{}).skipDetail(); got != "" {
		t.Errorf("nothing skipped: skipDetail = %q", got)
	}
}

// exitCodeFixture is a readable repository, a broken one (empty .git) and
// configurations combining them with a missing directory.
type exitCodeFixture struct {
	ok, missing, gone, broken string
}

func newExitCodeFixture(t *testing.T) exitCodeFixture {
	t.Helper()
	root := t.TempDir()
	repo, broken, gone := filepath.Join(root, "repo"), filepath.Join(root, "broken"), filepath.Join(root, "gone")
	runGit(t, root, "init", "-q", repo)
	makeGitRepo(t, broken)
	t.Setenv("GIT_CEILING_DIRECTORIES", root)
	p := func(name, dir string) gipProject { return gipProject{Name: name, LocalPath: dir, Repository: "x"} }
	return exitCodeFixture{
		ok:      writeConfig(t, filepath.Join(root, "ok.yml"), p("repo", repo)),
		missing: writeConfig(t, filepath.Join(root, "missing.yml"), p("repo", repo), p("gone", gone)),
		gone:    writeConfig(t, filepath.Join(root, "gone.yml"), p("gone", gone)),
		broken:  writeConfig(t, filepath.Join(root, "broken.yml"), p("broken", broken)),
	}
}

// TestExitCodes checks the three exit statuses: 0 success, 1 failed projects
// (or missing ones with --strict), 2 usage and configuration errors.
func TestExitCodes(t *testing.T) {
	f := newExitCodeFixture(t)
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"success", []string{"-f", f.ok, "status"}, exitOK},
		{"missing directory is skipped", []string{"-f", f.missing, "status"}, exitOK},
		{"missing directory with --strict", []string{"-f", f.missing, "--strict", "status"}, exitFailure},
		{"--strict after the command", []string{"-f", f.missing, "branch", "--strict"}, exitFailure},
		{"list with --strict", []string{"-f", f.missing, "--strict", "list"}, exitFailure},
		{"check warns about a missing directory", []string{"-f", f.gone, "check"}, exitOK},
		{"check with --strict", []string{"-f", f.gone, "check", "--strict"}, exitFailure},
		{"failed project", []string{"-f", f.broken, "status"}, exitFailure},
		{"configuration not found", []string{"status"}, exitUsage},
		{"configuration file not readable", []string{"-f", filepath.Join(t.TempDir(), "nope.yml"), "status"}, exitUsage},
		{"bad flag value", []string{"-f", f.ok, "status", "--jobs", "0"}, exitUsage},
		{"unknown flag", []string{"-f", f.ok, "status", "--nope"}, exitUsage},
		{"unknown command", []string{"-f", f.ok, "stauts"}, exitUsage},
		{"missing exec command", []string{"-f", f.ok, "exec"}, exitUsage},
		{"releases --min below zero", []string{"-f", f.ok, "releases", "--min", "-1"}, exitUsage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectExit(t, tc.want, tc.args...)
		})
	}
}

func TestSummary_SplitsSkippedCountByKind(t *testing.T) {
	f := newExitCodeFixture(t)
	if r := expectExit(t, exitOK, "-f", f.missing, "status"); !strings.Contains(r.stdout, "Skipped: 1 (missing 1)") {
		t.Errorf("want the skipped count split by kind:\n%s", r)
	}
}

func TestJSON_MissingDirectory_SkippedAsMissing(t *testing.T) {
	f := newExitCodeFixture(t)
	env := decodeCommandJSON(t, expectExit(t, exitOK, "-f", f.missing, "--json", "status"))
	if env.Summary.SkippedBy[skipMissing] != 1 {
		t.Errorf("summary.skipped_by = %v, want missing: 1", env.Summary.SkippedBy)
	}
	if p := mustProject(t, env, "gone"); p.Status != "skipped" || p.Skip != skipMissing {
		t.Errorf("gone: want skipped as %q, got %+v", skipMissing, p)
	}
}

func TestJSON_StrictMissingDirectory_CountedAsError(t *testing.T) {
	f := newExitCodeFixture(t)
	env := decodeCommandJSON(t, expectExit(t, exitFailure, "-f", f.missing, "--json", "--strict", "status"))
	if env.Summary.Errors != 1 || env.Summary.Skipped != 0 {
		t.Errorf("summary = %+v, want errors 1, skipped 0", env.Summary)
	}
	for _, k := range skipKinds {
		if n, ok := env.Summary.SkippedBy[k]; !ok || n != 0 {
			t.Errorf("summary.skipped_by[%s] = %d (present %v), want 0", k, n, ok)
		}
	}
	if p := mustProject(t, env, "gone"); p.Status != "error" || !strings.Contains(p.Error, "--strict") {
		t.Errorf("gone: want an error mentioning --strict, got %+v", p)
	}
}

func TestMissingReason(t *testing.T) {
	root := t.TempDir()
	if got := missingReason(filepath.Join(root, "nope")); got != reasonDirMissing {
		t.Errorf("missing directory: %q", got)
	}
	if got := missingReason(root); got != reasonNotProjectDir {
		t.Errorf("directory without .git: %q", got)
	}
}

func TestSkipNotes(t *testing.T) {
	skipped := []opResult{
		{project: "z", status: opSkipped, reason: reasonDirMissing},
		{project: "b", status: opSkipped, reason: "not dirty"},
		{project: "a", status: opSkipped, reason: reasonNotProjectDir},
		{project: "p", status: opSkipped, reason: reasonUncommitted},
	}
	want := []string{
		"  missing: a (not a git repository), z (directory does not exist)",
		"  protected: p (uncommitted changes, use --force)",
	}
	if got := skipNotes(skipped); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("skipNotes:\n got: %q\nwant: %q", got, want)
	}
	if got := skipNotes([]opResult{{project: "b", reason: "not dirty"}}); len(got) != 0 {
		t.Errorf("filtered projects need no note, got %q", got)
	}

	var many []opResult
	for i := 0; i < maxSkipNotes+2; i++ {
		many = append(many, opResult{project: string(rune('a' + i)), reason: reasonDirMissing})
	}
	got := skipNotes(many)
	if len(got) != 1 || !strings.HasSuffix(got[0], ", +2 more (--show-skipped)") {
		t.Errorf("long list must be capped: %q", got)
	}
}
