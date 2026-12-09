package core

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/enr/clui"
)

// gitIn runs the real git in dir and fails the test on error.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func commitFile(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "commit", "-q", "-m", name)
}

// unmergedFixture builds a clone of a bare "origin" holding:
//
//	feature   pushed, then one more local commit (local ahead by 1)
//	wip       local only
//	done      merged into main with a merge commit
//	picked    cherry-picked into the local main, not pushed
//	squashed  squash-merged, then deleted on the remote (upstream gone)
//	spike     on the remote only
//	samename  local without upstream, same name on the remote, one commit ahead
//	develop   long-lived branch (excluded by the caller)
func unmergedFixture(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	gitIn(t, root, "init", "-q", "--bare", "origin.git")
	gitIn(t, root, "clone", "-q", "origin.git", "work")
	w := filepath.Join(root, "work")
	commitFile(t, w, "base")
	gitIn(t, w, "push", "-q", "origin", "main")
	branch := func(name string, files ...string) {
		gitIn(t, w, "checkout", "-q", "-b", name, "main")
		for _, f := range files {
			commitFile(t, w, f)
		}
	}
	branch("feature", "f1")
	gitIn(t, w, "push", "-q", "-u", "origin", "feature")
	commitFile(t, w, "f2")
	branch("wip", "w1")
	branch("done", "d1")
	branch("picked", "p1")
	branch("squashed", "s1", "s2")
	gitIn(t, w, "push", "-q", "-u", "origin", "squashed")
	branch("spike", "k1")
	gitIn(t, w, "push", "-q", "origin", "spike")
	branch("samename", "n1")
	gitIn(t, w, "push", "-q", "origin", "samename")
	commitFile(t, w, "n2")
	branch("develop", "v1")
	gitIn(t, w, "push", "-q", "origin", "develop")

	gitIn(t, w, "checkout", "-q", "main")
	gitIn(t, w, "merge", "-q", "--no-ff", "-m", "merge done", "done")
	gitIn(t, w, "merge", "-q", "--squash", "squashed")
	gitIn(t, w, "commit", "-q", "-m", "squash")
	gitIn(t, w, "push", "-q", "origin", "main", ":squashed")
	gitIn(t, w, "fetch", "-q", "--prune")
	gitIn(t, w, "cherry-pick", "picked")
	gitIn(t, w, "branch", "-q", "-D", "spike")
	gitIn(t, w, "checkout", "-q", "feature")
	return w
}

func realGit(t *testing.T) *GitCommands {
	t.Helper()
	g, err := NewGit(clui.DefaultClui())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

type branchSummary struct {
	Name, Remote            string
	Local, CheckedOut, Gone bool
	Ahead, Behind, Commits  int
}

func summarize(t *testing.T, bs []UnmergedBranch) []branchSummary {
	t.Helper()
	out := make([]branchSummary, 0, len(bs))
	for _, b := range bs {
		if b.LastCommit.IsZero() || b.LastCommitRelative == "" {
			t.Errorf("%s: missing last commit date", b.Name)
		}
		out = append(out, branchSummary{Name: b.Name, Remote: b.Remote, Local: b.Local, CheckedOut: b.CheckedOut,
			Gone: b.UpstreamGone, Ahead: b.Ahead, Behind: b.Behind, Commits: b.Commits})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func TestGitCommands_UnmergedBranches(t *testing.T) {
	w := unmergedFixture(t)
	g := realGit(t)
	report, err := g.UnmergedBranches(context.Background(), w, UnmergedOptions{Exclude: func(n string) bool { return n == "develop" }})
	if err != nil {
		t.Fatal(err)
	}
	if report.Base != "origin/main" || report.Remote != "origin" {
		t.Errorf("base %q remote %q, want origin/main origin", report.Base, report.Remote)
	}
	want := []branchSummary{
		{Name: "feature", Remote: "origin/feature", Local: true, CheckedOut: true, Ahead: 1, Commits: 2},
		{Name: "samename", Remote: "origin/samename", Local: true, Ahead: 1, Commits: 2},
		{Name: "spike", Remote: "origin/spike", Commits: 1},
		{Name: "squashed", Local: true, Gone: true, Commits: 2},
		{Name: "wip", Local: true, Commits: 1},
	}
	if got := summarize(t, report.Branches); !reflect.DeepEqual(got, want) {
		t.Errorf("branches\n got %+v\nwant %+v", got, want)
	}
	for _, b := range report.Branches {
		if b.OnlyLocal() != (b.Name == "wip") {
			t.Errorf("%s: OnlyLocal = %v", b.Name, b.OnlyLocal())
		}
	}
}

func TestGitCommands_UnmergedBranches_Into(t *testing.T) {
	w := unmergedFixture(t)
	g := realGit(t)
	report, err := g.UnmergedBranches(context.Background(), w, UnmergedOptions{Into: "develop"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Base != "origin/develop" {
		t.Errorf("base = %q, want origin/develop", report.Base)
	}
	for _, b := range report.Branches {
		if b.Name == "develop" {
			t.Error("the base branch must not be listed")
		}
	}
	_, err = g.UnmergedBranches(context.Background(), w, UnmergedOptions{Into: "nope"})
	if !errors.Is(err, ErrNoBaseBranch) {
		t.Errorf("missing --into branch: err = %v, want ErrNoBaseBranch", err)
	}
	if _, err := g.UnmergedBranches(context.Background(), w, UnmergedOptions{Into: "-x"}); err == nil {
		t.Error("an option-like branch name must be refused")
	}
}

func TestGitCommands_UnmergedBranches_NoRemote(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	w := t.TempDir()
	gitIn(t, w, "init", "-q")
	commitFile(t, w, "a")
	gitIn(t, w, "checkout", "-q", "-b", "topic")
	commitFile(t, w, "b")
	g := realGit(t)
	report, err := g.UnmergedBranches(context.Background(), w, UnmergedOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []branchSummary{{Name: "topic", Local: true, CheckedOut: true, Commits: 1}}
	if report.Base != "main" || report.Remote != "" || !reflect.DeepEqual(summarize(t, report.Branches), want) {
		t.Errorf("got base %q remote %q %+v", report.Base, report.Remote, summarize(t, report.Branches))
	}

	gitIn(t, w, "branch", "-q", "-m", "main", "trunk")
	if _, err := g.UnmergedBranches(context.Background(), w, UnmergedOptions{}); !errors.Is(err, ErrNoBaseBranch) {
		t.Errorf("no main/master: err = %v, want ErrNoBaseBranch", err)
	}
}

func TestParseBranchRefs(t *testing.T) {
	out := "refs/heads/a\tsha1\trefs/remotes/origin/a\tahead 2, behind 1\t*\t2024-01-02T03:04:05+00:00\t2 years ago\t\torigin\trefs/heads/a\n" +
		"refs/remotes/origin/HEAD\tsha2\t\t\t \t2024-01-02T03:04:05+00:00\t2 years ago\trefs/remotes/origin/main\t\t\n" +
		"short line\n"
	refs := parseBranchRefs(out)
	if len(refs) != 1 {
		t.Fatalf("want 1 ref (symbolic refs and bad lines skipped), got %+v", refs)
	}
	r := refs[0]
	if r.ref != "refs/heads/a" || r.sha != "sha1" || !r.head || r.track != "ahead 2, behind 1" || r.date.Year() != 2024 || r.relDate != "2 years ago" ||
		r.upstreamRemote != "origin" || r.upstreamRef != "refs/heads/a" {
		t.Errorf("parsed %+v", r)
	}
}

func TestGitCommands_FetchPrune(t *testing.T) {
	mock := &mockGitWrapper{}
	g, _ := newTestGit(t, mock)
	if err := g.FetchPrune(context.Background(), "/work/repo"); err != nil {
		t.Fatal(err)
	}
	assertOneRequest(t, mock, []string{"fetch", "--all", "--prune", "--quiet"}, "/work/repo")
	if !mock.requests[0].remote {
		t.Error("FetchPrune contacts the remote: remote must be set")
	}
	g, _ = newTestGit(t, &mockGitWrapper{result: failure(128, "fatal: unable to access")})
	if err := g.FetchPrune(context.Background(), "/work/repo"); err == nil {
		t.Error("want git's error, got nil")
	}
	if err := g.FetchPrune(context.Background(), "-x"); err == nil {
		t.Error("want an error for an option-like path")
	}
}

func TestGitCommands_BaseBranch(t *testing.T) {
	w := unmergedFixture(t)
	g := realGit(t)
	for into, want := range map[string]string{"": "origin/main", "develop": "origin/develop", "wip": "wip"} {
		if got, err := g.BaseBranch(context.Background(), w, into); err != nil || got != want {
			t.Errorf("BaseBranch(%q) = %q, %v; want %q", into, got, err, want)
		}
	}
	if _, err := g.BaseBranch(context.Background(), w, "nope"); !errors.Is(err, ErrNoBaseBranch) {
		t.Errorf("missing branch: err = %v", err)
	}
	if _, err := g.BaseBranch(context.Background(), w, "-x"); err == nil || errors.Is(err, ErrNoBaseBranch) {
		t.Errorf("option-like name: err = %v", err)
	}
}

// upstreamsFixture adds to unmergedFixture "frombase" (created from
// origin/main, so tracking the base, then pushed without -u) and "forked"
// (tracking a branch of a second remote, one commit ahead of it).
func upstreamsFixture(t *testing.T) string {
	t.Helper()
	w := unmergedFixture(t)
	root := filepath.Dir(w)
	gitIn(t, w, "checkout", "-q", "-b", "frombase", "origin/main")
	commitFile(t, w, "fb1")
	gitIn(t, w, "push", "-q", "origin", "frombase")
	gitIn(t, root, "init", "-q", "--bare", "fork.git")
	gitIn(t, w, "remote", "add", "upstream", filepath.Join(root, "fork.git"))
	gitIn(t, w, "checkout", "-q", "-b", "forked", "main")
	commitFile(t, w, "fk1")
	gitIn(t, w, "push", "-q", "-u", "upstream", "forked")
	commitFile(t, w, "fk2")
	return w
}

// wantRow checks that name is reported once, with the given remote, remote
// name and ahead count, and not as local only.
func wantRow(t *testing.T, report UnmergedReport, name, remote, remoteName string, ahead int) {
	t.Helper()
	var rows []UnmergedBranch
	for _, b := range report.Branches {
		if b.Name == name {
			rows = append(rows, b)
		}
	}
	if len(rows) != 1 {
		t.Fatalf("%s: want one row, got %+v", name, rows)
	}
	b := rows[0]
	if b.Remote != remote || b.RemoteName != remoteName || b.Ahead != ahead || b.OnlyLocal() {
		t.Errorf("%s = %+v; want remote %q (%s), ahead %d, not only local", name, b, remote, remoteName, ahead)
	}
}

// TestGitCommands_UnmergedBranches_Upstreams covers local branches whose
// upstream cannot pair them: the base branch, a branch of another remote.
func TestGitCommands_UnmergedBranches_Upstreams(t *testing.T) {
	w := upstreamsFixture(t)
	g := realGit(t)
	report, err := g.UnmergedBranches(context.Background(), w, UnmergedOptions{Into: "origin/main"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Base != "origin/main" {
		t.Errorf("--into origin/main: base = %q", report.Base)
	}
	wantRow(t, report, "frombase", "origin/frombase", "origin", 0)
	wantRow(t, report, "forked", "upstream/forked", "upstream", 1)

	// Two remotes, none named origin: no branch of a remote is read, but
	// tracked branches are still known to be pushed.
	gitIn(t, w, "remote", "rename", "origin", "github")
	report, err = g.UnmergedBranches(context.Background(), w, UnmergedOptions{Into: "main"})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, report, "feature", "github/feature", "github", 1)
}
