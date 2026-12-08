package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/enr/gip/lib/core"
)

func TestParsePorcelain(t *testing.T) {
	out := " M changed.go\nA  added.go\n?? new file.txt\nR  old.go -> renamed.go\n?? \"caf\\303\\251.txt\"\nMM both.go\n"
	want := []statusFile{
		{Path: "changed.go", Index: ".", Worktree: "M"},
		{Path: "added.go", Index: "A", Worktree: "."},
		{Path: "new file.txt", Index: "?", Worktree: "?"},
		{Path: "renamed.go", OrigPath: "old.go", Index: "R", Worktree: "."},
		{Path: "café.txt", Index: "?", Worktree: "?"},
		{Path: "both.go", Index: "M", Worktree: "M"},
	}
	if got := parsePorcelain(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("parsePorcelain:\n got: %+v\nwant: %+v", got, want)
	}
	if got := parsePorcelain(""); got == nil || len(got) != 0 {
		t.Fatalf("a clean tree must give an empty, non-nil slice, got %#v", got)
	}
}

func TestOpResultToJSON_CommandResults(t *testing.T) {
	st := repoState{
		sync:  core.BranchSyncStatus{Ahead: 0, Behind: 2},
		dirty: core.DirtyStatus{Untracked: true},
	}
	r := opResult{project: "p", status: opOK, state: &st, files: []statusFile{}, execRes: &core.ExecResult{ExitCode: 3, Stdout: "o"},
		pull: &pullInfo{from: "a", to: "b", commits: 2}}
	noFiles := []fileJSON{}
	want := projectJSON{
		Name:   "p",
		Status: "ok",
		State:  &stateJSON{Upstream: true, Behind: 2, Dirty: true, Untracked: true},
		Files:  &noFiles,
		Exec:   &execJSON{ExitCode: 3, Stdout: "o"},
		Pull:   &pullJSON{Updated: true, From: "a", To: "b", Commits: 2},
	}
	if got := r.toJSON(); !reflect.DeepEqual(got, want) {
		t.Errorf("toJSON:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestOpResultToJSON_CleanTreeHasEmptyFilesArray(t *testing.T) {
	data, err := json.Marshal(opResult{project: "p", status: opOK, files: []statusFile{}}.toJSON())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"files":[]`) {
		t.Errorf(`want "files": [] for a clean tree, got %s`, data)
	}
}

func TestOpResultToJSON_NoTopLevelStateFields(t *testing.T) {
	st := repoState{sync: core.BranchSyncStatus{Ahead: 1}, dirty: core.DirtyStatus{Staged: true}}
	data, _ := json.Marshal(opResult{project: "p", status: opOK, state: &st}.toJSON())
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"dirty", "ahead", "behind", "no_remote"} {
		if _, ok := keys[k]; ok {
			t.Errorf("schema %d has no top-level %q: %s", jsonSchemaVersion, k, data)
		}
	}
}

func TestOpResultToJSON_UnreadDataOmitted(t *testing.T) {
	data, _ := json.Marshal(opResult{project: "q", status: opSkipped}.toJSON())
	if want := `{"name":"q","local_path":"","status":"skipped","skip":"filtered"}`; string(data) != want {
		t.Errorf("got %s, want %s", data, want)
	}
}

// checkEnvelope verifies the envelope metadata and the order of the projects.
func checkEnvelope(t *testing.T, env commandOutputJSON, command string) {
	t.Helper()
	if env.SchemaVersion != jsonSchemaVersion || env.Command != command {
		t.Fatalf("envelope: schema_version=%d command=%q, want %d %q", env.SchemaVersion, env.Command, jsonSchemaVersion, command)
	}
	if !sort.SliceIsSorted(env.Projects, func(a, b int) bool { return env.Projects[a].Name < env.Projects[b].Name }) {
		t.Errorf("projects not sorted by name: %+v", env.Projects)
	}
}

// filesOf returns the files of a project, failing when the field is absent.
func filesOf(t *testing.T, p projectJSON) []fileJSON {
	t.Helper()
	if p.Files == nil {
		t.Fatalf("%s: no \"files\" field: %+v", p.Name, p)
	}
	return *p.Files
}

func stateOf(t *testing.T, p projectJSON) stateJSON {
	t.Helper()
	if p.State == nil {
		t.Fatalf("%s: no \"state\" field: %+v", p.Name, p)
	}
	return *p.State
}

func TestStatusfullJSON_CarriesFilesAndState(t *testing.T) {
	requireGit(t)
	cfg := setupFilterRepos(t, t.TempDir())

	env := decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "statusfull"))
	checkEnvelope(t, env, "statusfull")
	ps := projectsByName(env)

	untracked := ps["untracked"]
	if files := filesOf(t, untracked); !reflect.DeepEqual(files, []fileJSON{{Path: "new", Index: "?", Worktree: "?"}}) {
		t.Errorf("untracked: files = %+v, want the new file", files)
	}
	if st := stateOf(t, untracked); !st.Dirty || !st.Untracked {
		t.Errorf("untracked: state = %+v, want dirty and untracked", st)
	}
	ahead := ps["ahead"]
	if files := filesOf(t, ahead); len(files) != 0 {
		t.Errorf("ahead (clean, unsynced): files = %+v, want none", files)
	}
	if st := stateOf(t, ahead); st.Ahead != 1 || st.Dirty {
		t.Errorf("ahead: state = %+v, want ahead 1, not dirty", st)
	}
	// A clean repository in sync is OK with nothing to list.
	if stash := ps["stash"]; stash.Status != "ok" || len(filesOf(t, stash)) != 0 {
		t.Errorf("stash (clean, in sync): want ok with no files, got %+v", stash)
	}
}

func TestStatusJSON_UntrackedFilesNotListed(t *testing.T) {
	requireGit(t)
	cfg := setupFilterRepos(t, t.TempDir())

	ps := projectsByName(decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "status")))
	if files := filesOf(t, ps["untracked"]); len(files) != 0 {
		t.Errorf("status: untracked files must not be listed, got %+v", files)
	}
}

func TestExecJSON_ReportsOutputAndExitCode(t *testing.T) {
	requireGit(t)
	cfg := setupFilterRepos(t, t.TempDir())

	t.Run("success", func(t *testing.T) {
		p := mustProject(t, decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "exec", "--", "git", "rev-parse", "--abbrev-ref", "HEAD")), "ahead")
		if p.Exec == nil || p.Exec.ExitCode != 0 || p.Exec.Stdout != "main\n" {
			t.Errorf("want exit code 0 and stdout main, got %+v", p.Exec)
		}
	})
	t.Run("failure", func(t *testing.T) {
		p := mustProject(t, decodeCommandJSON(t, expectExit(t, exitFailure, "-f", cfg, "--json", "exec", "--", "git", "rev-parse", "--verify", "nope")), "ahead")
		if p.Status != "error" || p.Exec == nil || p.Exec.ExitCode <= 0 || p.Exec.Stderr == "" {
			t.Errorf("want an error with a positive exit code and stderr, got %+v (exec %+v)", p, p.Exec)
		}
	})
}

func TestPullJSON_ReportsCommitsAndClones(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	setupFilterRepos(t, root)
	seed := filepath.Join(root, "seed")
	for i := 0; i < 2; i++ {
		runGit(t, seed, "commit", "-q", "--allow-empty", "-m", fmt.Sprintf("remote %d", i))
	}
	runGit(t, seed, "push", "-q", "origin", "main")
	// Only the repositories that can fast-forward ("ahead" has diverged).
	cfg := writeConfig(t, filepath.Join(root, "pull.yml"),
		gipProject{Name: "untracked", LocalPath: filepath.Join(root, "untracked"), Repository: "x"},
		gipProject{Name: "missing", LocalPath: filepath.Join(root, "clone"), Repository: filepath.Join(root, "origin.git")})

	env := decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "pull", "--force", "--all"))
	if pl := mustProject(t, env, "untracked").Pull; pl == nil || !pl.Updated || pl.Commits != 2 || pl.From == pl.To {
		t.Errorf("pull: want updated by 2 commits, got %+v", pl)
	}
	if cl := mustProject(t, env, "missing").Pull; cl == nil || !cl.Cloned || cl.To == "" {
		t.Errorf("clone: want cloned with a HEAD, got %+v", cl)
	}

	// A second pull changes nothing.
	env = decodeCommandJSON(t, expectExit(t, exitOK, "-f", cfg, "--json", "pull", "--force"))
	if pl := mustProject(t, env, "untracked").Pull; pl == nil || pl.Updated || pl.Commits != 0 {
		t.Errorf("pull up to date: want not updated, 0 commits, got %+v", pl)
	}
}
