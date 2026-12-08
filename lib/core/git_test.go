package core

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/enr/clui"
)

func TestNewGit_GitNotInPath_ReturnsNilAndError(t *testing.T) {
	t.Setenv("PATH", "")
	git, err := NewGit(clui.DefaultClui())
	if err == nil {
		t.Fatal("want an error when git is not found, got nil")
	}
	if git != nil {
		t.Fatalf("want a nil *GitCommands on error, got %v", git)
	}
}

// --- option injection ---

// TestGitCommands_RejectOptionLikeArguments checks that no argument coming
// from the configuration can be read by git as an option.
func TestGitCommands_RejectOptionLikeArguments(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(g *GitCommands) error{
		"Clone repourl": func(g *GitCommands) error { return g.Clone(ctx, "--upload-pack=/tmp/x.sh", "/tmp/gip") },
		"Clone dirpath": func(g *GitCommands) error {
			return g.Clone(ctx, "https://github.com/enr/gip.git", "--work-tree=/tmp/x")
		},
		"Pull":  func(g *GitCommands) error { return g.Pull(ctx, "--myrepo") },
		"Fetch": func(g *GitCommands) error { return g.Fetch(ctx, "--myrepo") },
		"Status": func(g *GitCommands) error {
			_, err := g.Status(ctx, "--myrepo", false)
			return err
		},
		"StatusInfo": func(g *GitCommands) error {
			_, _, err := g.StatusInfo(ctx, "--repo")
			return err
		},
		"CurrentBranch": func(g *GitCommands) error {
			_, err := g.CurrentBranch(ctx, "--myrepo")
			return err
		},
		"LastCommit": func(g *GitCommands) error {
			_, _, err := g.LastCommit(ctx, "--repo")
			return err
		},
		"BranchInfos branch": func(g *GitCommands) error {
			_, err := g.BranchInfos(ctx, "/tmp/r", []string{"--evil"})
			return err
		},
		"BranchInfos dirpath": func(g *GitCommands) error {
			_, err := g.BranchInfos(ctx, "--r", []string{"a"})
			return err
		},
		"FastForwardBranch remote": func(g *GitCommands) error { return g.FastForwardBranch(ctx, "/tmp/r", "-x", "", "rel") },
		"FastForwardBranch branch": func(g *GitCommands) error { return g.FastForwardBranch(ctx, "/tmp/r", "origin", "", "-x") },
		"LatestTag": func(g *GitCommands) error {
			_, err := g.LatestTag(ctx, "--repo", "")
			return err
		},
		"RemoteURLs": func(g *GitCommands) error {
			_, err := g.RemoteURLs(ctx, "--r")
			return err
		},
		"LsRemote":  func(g *GitCommands) error { return g.LsRemote(ctx, "", "--upload-pack=evil") },
		"FetchTags": func(g *GitCommands) error { return g.FetchTags(ctx, "--repo") },
		"UnreachableTags": func(g *GitCommands) error {
			_, err := g.UnreachableTags(ctx, "--repo", "", "")
			return err
		},
		"CountCommits": func(g *GitCommands) error {
			_, err := g.CountCommits(ctx, "/r", "--all", "x")
			return err
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			mock := &mockGitWrapper{}
			g, _ := newTestGit(t, mock)
			if err := call(g); err == nil {
				t.Error("want an error for an argument starting with '-', got nil")
			}
			if len(mock.requests) != 0 {
				t.Errorf("git must not run, got %+v", mock.requests)
			}
		})
	}
}

// --- failures ---

// TestGitCommands_GitFailure_ReturnsItsError checks that a failed git run is
// returned as an error wrapping the run's own error.
func TestGitCommands_GitFailure_ReturnsItsError(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(g *GitCommands) error{
		"Clone": func(g *GitCommands) error { return g.Clone(ctx, "repourl", "dirpath") },
		"Pull":  func(g *GitCommands) error { return g.Pull(ctx, "dirpath") },
		"Status": func(g *GitCommands) error {
			_, err := g.Status(ctx, "dirpath", true)
			return err
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			runErr := errors.New("exit status 4")
			g, _ := newTestGit(t, &mockGitWrapper{result: &runcmdStubResult{stdout: "stdout", stderr: "stderr", exitStatus: 4, err: runErr}})
			if err := call(g); !errors.Is(err, runErr) {
				t.Errorf("want an error wrapping %v, got %v", runErr, err)
			}
		})
	}
}

func TestGitCommands_ShowFailure_PrintsTitleAndGitStderrOnce(t *testing.T) {
	g, out := newTestGit(t, &mockGitWrapper{result: failure(128, "fatal: not a git repository\n")})
	if err := g.Pull(context.Background(), "/r"); err == nil {
		t.Fatal("want an error")
	}
	if want := "git pull failed (exit status 128)\nfatal: not a git repository\n"; out.stderr.String() != want {
		t.Errorf("stderr = %q, want %q", out.stderr.String(), want)
	}
	if !strings.Contains(out.stdout.String(), "/r") {
		t.Errorf("the project title must be printed, stdout = %q", out.stdout.String())
	}
}

// --- arguments of each command ---

// assertOneRequest checks the only git request made: its arguments and
// working directory.
func assertOneRequest(t *testing.T, mock *mockGitWrapper, args []string, dir string) {
	t.Helper()
	if len(mock.requests) != 1 {
		t.Fatalf("want 1 git run, got %d: %+v", len(mock.requests), mock.requests)
	}
	if got := mock.requests[0]; !reflect.DeepEqual(got.args, args) || got.workingDir != dir {
		t.Errorf("git run %v in %q, want %v in %q", got.args, got.workingDir, args, dir)
	}
}

func TestGitCommands_Clone_Arguments(t *testing.T) {
	mock := &mockGitWrapper{}
	g, _ := newTestGit(t, mock)
	if err := g.Clone(context.Background(), "https://github.com/enr/gip.git", "/work/gip"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertOneRequest(t, mock, []string{"clone", "--", "https://github.com/enr/gip.git", "/work/gip"}, "")
	if !mock.requests[0].remote {
		t.Error("clone contacts a remote: want remote set")
	}
}

func TestGitCommands_Pull_Arguments(t *testing.T) {
	mock := &mockGitWrapper{}
	g, _ := newTestGit(t, mock)
	if err := g.Pull(context.Background(), "/work/myrepo"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertOneRequest(t, mock, []string{"pull"}, "/work/myrepo")
}

func TestGitCommands_Fetch_Arguments(t *testing.T) {
	mock := &mockGitWrapper{}
	g, _ := newTestGit(t, mock)
	if err := g.Fetch(context.Background(), "/work/myrepo"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertOneRequest(t, mock, []string{"fetch", "--all", "--prune"}, "/work/myrepo")
}

func TestGitCommands_Status_Arguments(t *testing.T) {
	cases := map[bool][]string{
		false: append(append([]string{}, statusConfig...), "status", "--porcelain", "--untracked-files=no"),
		true:  append(append([]string{}, statusConfig...), "status", "--porcelain", "--untracked-files"),
	}
	for untracked, want := range cases {
		mock := &mockGitWrapper{}
		g, _ := newTestGit(t, mock)
		if _, err := g.Status(context.Background(), "/work/myrepo", untracked); err != nil {
			t.Fatalf("untracked=%v: unexpected error: %v", untracked, err)
		}
		assertOneRequest(t, mock, want, "/work/myrepo")
	}
}

func TestStatusArguments_UntrackedFlag(t *testing.T) {
	has := func(args []string) bool {
		for _, a := range args {
			if a == "--untracked-files=no" {
				return true
			}
		}
		return false
	}
	if has(statusArguments(true)) {
		t.Errorf("statusArguments(true) = %v: must not hide untracked files", statusArguments(true))
	}
	if !has(statusArguments(false)) {
		t.Errorf("statusArguments(false) = %v: want --untracked-files=no", statusArguments(false))
	}
}

func TestGitCommands_Status_ReturnsPorcelainOutput(t *testing.T) {
	g, _ := newTestGit(t, &mockGitWrapper{result: success(" M a.go\n")})
	if out, err := g.Status(context.Background(), "/work/myrepo", false); err != nil || out != " M a.go\n" {
		t.Fatalf("Status = %q, %v; want the porcelain output", out, err)
	}
}

func TestGitCommands_Status_FailureReturnsNoOutput(t *testing.T) {
	g, _ := newTestGit(t, &mockGitWrapper{result: &runcmdStubResult{stdout: "partial", exitStatus: 128, err: errors.New("exit status 128")}})
	if out, err := g.Status(context.Background(), "/work/myrepo", false); err == nil || out != "" {
		t.Fatalf("failed Status = %q, %v; want empty output and an error", out, err)
	}
}

func TestGitCommands_CurrentBranch(t *testing.T) {
	t.Run("returns branch name", func(t *testing.T) {
		mock := &mockGitWrapper{result: success("main\n")}
		g, _ := newTestGit(t, mock)
		branch, err := g.CurrentBranch(context.Background(), "/work/myrepo")
		if err != nil || branch != "main" {
			t.Fatalf("CurrentBranch = %q, %v; want main", branch, err)
		}
		assertOneRequest(t, mock, []string{"rev-parse", "--abbrev-ref", "HEAD"}, "/work/myrepo")
	})
	t.Run("detached HEAD becomes (detached)", func(t *testing.T) {
		g, _ := newTestGit(t, &mockGitWrapper{result: success("HEAD\n")})
		if branch, err := g.CurrentBranch(context.Background(), "/work/myrepo"); err != nil || branch != "(detached)" {
			t.Fatalf("CurrentBranch = %q, %v; want (detached)", branch, err)
		}
	})
}

// --- StatusInfo ---

type statusInfoCase struct {
	name         string
	statusOutput string
	stashOutput  string
	remoteRefs   string // for-each-ref refs/remotes output, read only without upstream
	wantSync     BranchSyncStatus
	wantLabel    string
	wantDirty    DirtyStatus
}

// checkStatusInfo runs StatusInfo against a git without "# stash" in
// porcelain v2 and checks the result and the git calls made.
func checkStatusInfo(t *testing.T, tc statusInfoCase) {
	t.Helper()
	mock := &mockGitWrapper{
		results: []runcmdResult{
			// A git without "# stash" in porcelain v2: stash list is run.
			success("git version 2.34.1\n"),
			success(tc.statusOutput),
			success(tc.stashOutput),
			success(tc.remoteRefs),
		},
	}
	g, _ := newTestGit(t, mock)
	sync, dirty, err := g.StatusInfo(context.Background(), "/work/repo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sync != tc.wantSync {
		t.Errorf("sync = %+v, want %+v", sync, tc.wantSync)
	}
	if dirty != tc.wantDirty {
		t.Errorf("dirty = %+v, want %+v", dirty, tc.wantDirty)
	}
	if tc.wantLabel != "" && sync.SyncLabel() != tc.wantLabel {
		t.Errorf("label = %q, want %q", sync.SyncLabel(), tc.wantLabel)
	}
	// The remote branches are listed only for a branch without upstream.
	wantCalls := 3
	if sync.NoRemote && sync.Upstream == "" && sync.Branch != "(detached)" {
		wantCalls = 4
	}
	if len(mock.requests) != wantCalls {
		t.Errorf("want %d git calls (version, status, stash list[, remote refs]), got %d", wantCalls, len(mock.requests))
	}
}

func TestGitCommands_StatusInfo(t *testing.T) {
	porcelainSynced := "# branch.oid abc123\n# branch.head main\n# branch.upstream origin/main\n# branch.ab +0 -0\n"
	porcelainAhead := "# branch.oid abc123\n# branch.head feature\n# branch.upstream origin/feature\n# branch.ab +2 -0\n" +
		"1 M. N... 100644 100644 100644 aaa bbb file.go\n"
	porcelainBehind := "# branch.oid abc123\n# branch.head main\n# branch.upstream origin/main\n# branch.ab +0 -3\n"
	porcelainDiverged := "# branch.oid abc123\n# branch.head main\n# branch.upstream origin/main\n# branch.ab +1 -2\n? untracked.go\n"
	porcelainNoRemote := "# branch.oid abc123\n# branch.head local-only\n"

	tests := []statusInfoCase{
		{name: "synced no changes", statusOutput: porcelainSynced,
			wantSync: BranchSyncStatus{Branch: "main", Upstream: "origin/main"}},
		{name: "ahead with staged file", statusOutput: porcelainAhead,
			wantSync: BranchSyncStatus{Branch: "feature", Ahead: 2, Upstream: "origin/feature"}, wantDirty: DirtyStatus{Staged: true}},
		{name: "behind no changes", statusOutput: porcelainBehind,
			wantSync: BranchSyncStatus{Branch: "main", Behind: 3, Upstream: "origin/main"}},
		{name: "diverged with untracked", statusOutput: porcelainDiverged,
			wantSync: BranchSyncStatus{Branch: "main", Ahead: 1, Behind: 2, Upstream: "origin/main"}, wantDirty: DirtyStatus{Untracked: true}},
		{name: "no upstream, never pushed", statusOutput: porcelainNoRemote, remoteRefs: "main\nHEAD\n",
			wantSync: BranchSyncStatus{Branch: "local-only", NoRemote: true}, wantLabel: SyncLocalOnly},
		{name: "no upstream, pushed but not tracked", statusOutput: porcelainNoRemote, remoteRefs: "main\nlocal-only\n",
			wantSync: BranchSyncStatus{Branch: "local-only", NoRemote: true, OnRemote: true}, wantLabel: SyncNoUpstream},
		{name: "upstream gone", statusOutput: "# branch.oid abc\n# branch.head feat\n# branch.upstream origin/feat\n",
			wantSync: BranchSyncStatus{Branch: "feat", NoRemote: true, Upstream: "origin/feat"}, wantLabel: SyncUpstreamGone},
		{name: "stash present", statusOutput: porcelainSynced, stashOutput: "stash@{0}: WIP on main: abc fix\n",
			wantSync: BranchSyncStatus{Branch: "main", Upstream: "origin/main"}, wantDirty: DirtyStatus{Stashed: true}},
		{name: "detached head", statusOutput: "# branch.oid abc\n# branch.head (detached)\n",
			wantSync: BranchSyncStatus{Branch: "(detached)", NoRemote: true}, wantLabel: SyncDetached},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { checkStatusInfo(t, tc) })
	}
}

// With git >= 2.35 the stash comes from the "# stash N" line of status, with
// no "git stash list" call, and the version is asked once.
func TestGitCommands_StatusInfo_StashFromShowStash(t *testing.T) {
	synced := "# branch.oid abc123\n# branch.head main\n# branch.upstream origin/main\n# branch.ab +0 -0\n"
	mock := &mockGitWrapper{results: []runcmdResult{
		success("git version 2.43.0\n"),
		success(synced + "# stash 2\n"),
		success(synced),
	}}
	g, _ := newTestGit(t, mock)

	if _, dirty, err := g.StatusInfo(context.Background(), "/work/repo"); err != nil || !dirty.Stashed {
		t.Fatalf("first StatusInfo = %+v, %v; want Stashed from the # stash line", dirty, err)
	}
	if _, dirty, err := g.StatusInfo(context.Background(), "/work/repo"); err != nil || dirty.Stashed {
		t.Fatalf("second StatusInfo = %+v, %v; want no stash without the # stash line", dirty, err)
	}
	if len(mock.requests) != 3 {
		t.Fatalf("want 3 git calls (version, status, status), got %d", len(mock.requests))
	}
	want := append(append([]string{}, statusConfig...), "status", "--porcelain=v2", "--branch", "--show-stash")
	if got := mock.requests[1].args; !reflect.DeepEqual(got, want) {
		t.Errorf("status args = %v, want %v", got, want)
	}
}

func TestGitVersionAtLeast(t *testing.T) {
	tests := []struct {
		output string
		want   bool
	}{
		{"git version 2.35.0\n", true},
		{"git version 2.43.0", true},
		{"git version 3.0.0", true},
		{"git version 2.41.0.windows.1", true},
		{"git version 2.39.3 (Apple Git-146)", true},
		{"git version 2.34.1", false},
		{"git version 1.99.0", false},
		{"", false},
		{"garbage", false},
	}
	for _, tc := range tests {
		if got := gitVersionAtLeast(tc.output, 2, 35); got != tc.want {
			t.Errorf("gitVersionAtLeast(%q, 2, 35) = %v, want %v", tc.output, got, tc.want)
		}
	}
}

// --- LastCommit ---

func TestGitCommands_LastCommit(t *testing.T) {
	t.Run("returns subject and relative date", func(t *testing.T) {
		mock := &mockGitWrapper{result: success("fix: handle edge case\n2 days ago\n")}
		g, _ := newTestGit(t, mock)
		subject, relDate, err := g.LastCommit(context.Background(), "/work/repo")
		if err != nil || subject != "fix: handle edge case" || relDate != "2 days ago" {
			t.Fatalf("LastCommit = %q, %q, %v; want the subject and 2 days ago", subject, relDate, err)
		}
		assertOneRequest(t, mock, []string{"log", "-1", "--format=%s%n%cr"}, "/work/repo")
	})
	t.Run("no commits returns placeholder", func(t *testing.T) {
		g, _ := newTestGit(t, &mockGitWrapper{result: success("")})
		subject, relDate, err := g.LastCommit(context.Background(), "/work/repo")
		if err != nil || subject != "(no commits)" || relDate != "" {
			t.Fatalf("LastCommit = %q, %q, %v; want (no commits) and no date", subject, relDate, err)
		}
	})
}

// --- branches ---

func TestGitCommands_BranchInfos(t *testing.T) {
	out := "dev\torigin/dev\torigin\tahead 1\t \trefs/heads/dev\n" +
		"rel\torigin/rel-1.x\torigin\tbehind 2\t \trefs/heads/rel-1.x\n" +
		"main\torigin/main\torigin\t\t*\trefs/heads/main\n" +
		"gone\torigin/gone\torigin\tgone\t \trefs/heads/gone\n" +
		"local\t\t\t\t \t\n" +
		"pushed\t\t\t\t \t\n"
	mock := &mockGitWrapper{results: []runcmdResult{success(out), success("main\npushed\n")}}
	g, _ := newTestGit(t, mock)

	infos, err := g.BranchInfos(context.Background(), "/work/r", []string{"dev", "rel", "main", "gone", "local", "pushed", "missing"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []BranchInfo{
		{Name: "dev", Exists: true, Upstream: "origin/dev", Remote: "origin", RemoteRef: "refs/heads/dev", Ahead: 1},
		{Name: "rel", Exists: true, Upstream: "origin/rel-1.x", Remote: "origin", RemoteRef: "refs/heads/rel-1.x", Behind: 2},
		{Name: "main", Exists: true, Upstream: "origin/main", Remote: "origin", RemoteRef: "refs/heads/main", CheckedOut: true},
		{Name: "gone", Exists: true, Upstream: "origin/gone", Remote: "origin", RemoteRef: "refs/heads/gone", NoRemote: true},
		{Name: "local", Exists: true, NoRemote: true},
		{Name: "pushed", Exists: true, NoRemote: true, OnRemote: true},
		{Name: "missing"},
	}
	if !reflect.DeepEqual(infos, want) {
		t.Fatalf("BranchInfos:\n got %+v\nwant %+v", infos, want)
	}
	if len(mock.requests) != 2 {
		t.Fatalf("want 2 git calls (branches, remote refs once), got %d", len(mock.requests))
	}
	if got := mock.requests[0].args[len(mock.requests[0].args)-1]; got != "refs/heads/missing" {
		t.Errorf("last pattern = %q, want refs/heads/missing", got)
	}
}

func TestGitCommands_FastForwardBranch_Arguments(t *testing.T) {
	cases := []struct {
		remoteRef string
		want      []string
	}{
		{"", []string{"fetch", "origin", "refs/heads/rel:refs/heads/rel"}},
		{"refs/heads/rel-1.x", []string{"fetch", "origin", "refs/heads/rel-1.x:refs/heads/rel"}},
	}
	for _, tc := range cases {
		mock := &mockGitWrapper{}
		g, _ := newTestGit(t, mock)
		if err := g.FastForwardBranch(context.Background(), "/work/r", "origin", tc.remoteRef, "rel"); err != nil {
			t.Fatalf("remoteRef %q: unexpected error: %v", tc.remoteRef, err)
		}
		assertOneRequest(t, mock, tc.want, "/work/r")
	}
}

// --- tags ---

func TestParseDescribeLong(t *testing.T) {
	cases := []struct {
		in    string
		tag   string
		count int
		ok    bool
	}{
		{"v1.2.0-5-gabc1234\n", "v1.2.0", 5, true},
		{"v1.0-rc-1-0-g9635036", "v1.0-rc-1", 0, true},
		{"release-2024-12-3-gdeadbee", "release-2024-12", 3, true},
		{"garbage", "", 0, false},
		{"v1-x-gabc", "", 0, false},
	}
	for _, c := range cases {
		tag, count, err := parseDescribeLong(c.in)
		if (err == nil) != c.ok {
			t.Errorf("parseDescribeLong(%q): err = %v, want ok = %v", c.in, err, c.ok)
			continue
		}
		if c.ok && (tag != c.tag || count != c.count) {
			t.Errorf("parseDescribeLong(%q) = (%q, %d), want (%q, %d)", c.in, tag, count, c.tag, c.count)
		}
	}
}

var latestTagNoTag = failure(128, "fatal: No names found, cannot describe anything.")

func latestTag(t *testing.T, mock *mockGitWrapper, match string) TagInfo {
	t.Helper()
	g, _ := newTestGit(t, mock)
	info, err := g.LatestTag(context.Background(), "/work/repo", match)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return info
}

func TestGitCommands_LatestTag_CommitsAfterTag(t *testing.T) {
	mock := &mockGitWrapper{results: []runcmdResult{success("v1.2.0-5-gabc1234\n"), success("3 weeks ago\n")}}
	info := latestTag(t, mock, "v*")
	if want := (TagInfo{Tag: "v1.2.0", CommitsSince: 5, TagDate: "3 weeks ago"}); info != want || !info.Unreleased() {
		t.Errorf("LatestTag = %+v (unreleased=%v), want %+v (unreleased)", info, info.Unreleased(), want)
	}
	if got, want := mock.requests[0].args, []string{"describe", "--tags", "--long", "--match=v*"}; !reflect.DeepEqual(got, want) {
		t.Errorf("describe args = %v, want %v", got, want)
	}
	if got, want := mock.requests[1].args, []string{"for-each-ref", "--format=%(creatordate:relative)", "refs/tags/v1.2.0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("date args = %v, want %v", got, want)
	}
}

func TestGitCommands_LatestTag_HeadOnTag(t *testing.T) {
	mock := &mockGitWrapper{results: []runcmdResult{success("v2.0.0-0-gabc1234\n")}}
	info := latestTag(t, mock, "")
	if info.Tag != "v2.0.0" || info.CommitsSince != 0 || info.Unreleased() {
		t.Errorf("LatestTag = %+v, want v2.0.0, 0 commits, released", info)
	}
	if got, want := mock.requests[0].args, []string{"describe", "--tags", "--long"}; !reflect.DeepEqual(got, want) {
		t.Errorf("describe args = %v, want %v", got, want)
	}
}

func TestGitCommands_LatestTag_NoTag(t *testing.T) {
	info := latestTag(t, &mockGitWrapper{results: []runcmdResult{latestTagNoTag, success("42\n")}}, "")
	if info.Tag != "" || info.CommitsSince != 42 || !info.Unreleased() {
		t.Errorf("LatestTag = %+v, want no tag, 42 commits, unreleased", info)
	}
}

func TestGitCommands_LatestTag_EmptyRepository(t *testing.T) {
	fail := failure(128, "")
	info := latestTag(t, &mockGitWrapper{results: []runcmdResult{latestTagNoTag, fail, fail}}, "")
	if !info.NoCommits || info.Unreleased() {
		t.Errorf("LatestTag = %+v, want NoCommits and not unreleased", info)
	}
}

func TestGitCommands_LatestTag_GitError(t *testing.T) {
	g, _ := newTestGit(t, &mockGitWrapper{result: failure(128, "fatal: not a git repository")})
	if _, err := g.LatestTag(context.Background(), "/work/repo", ""); err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("want git's message in the error, got %v", err)
	}
}

func TestGitCommands_FetchTags(t *testing.T) {
	t.Run("arguments", func(t *testing.T) {
		mock := &mockGitWrapper{}
		g, _ := newTestGit(t, mock)
		if err := g.FetchTags(context.Background(), "/work/repo"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertOneRequest(t, mock, []string{"fetch", "--all", "--tags", "--quiet"}, "/work/repo")
		if !mock.requests[0].remote {
			t.Error("fetch contacts a remote: want remote set")
		}
	})
	t.Run("git error", func(t *testing.T) {
		g, _ := newTestGit(t, &mockGitWrapper{result: failure(128, "fatal: unable to access")})
		if err := g.FetchTags(context.Background(), "/work/repo"); err == nil || !strings.Contains(err.Error(), "unable to access") {
			t.Errorf("want git's message in the error, got %v", err)
		}
	})
}

func TestGitCommands_UnreachableTags(t *testing.T) {
	full := []string{"tag", "--list", "--no-merged=HEAD", "--sort=-creatordate", "--contains=refs/tags/v0.3.0", "--", "v*"}
	t.Run("with base and match", func(t *testing.T) {
		mock := &mockGitWrapper{result: success("v0.5.0\nv0.4.0\n")}
		g, _ := newTestGit(t, mock)
		tags, err := g.UnreachableTags(context.Background(), "/work/repo", "v*", "v0.3.0")
		if err != nil || !reflect.DeepEqual(tags, []string{"v0.5.0", "v0.4.0"}) {
			t.Errorf("UnreachableTags = %v, %v; want [v0.5.0 v0.4.0]", tags, err)
		}
		assertOneRequest(t, mock, full, "/work/repo")
	})
	t.Run("without base and match", func(t *testing.T) {
		mock := &mockGitWrapper{}
		g, _ := newTestGit(t, mock)
		if tags, err := g.UnreachableTags(context.Background(), "/work/repo", "", ""); err != nil || tags != nil {
			t.Errorf("UnreachableTags = %v, %v; want none", tags, err)
		}
		assertOneRequest(t, mock, full[:4], "/work/repo")
	})
	t.Run("git error", func(t *testing.T) {
		g, _ := newTestGit(t, &mockGitWrapper{result: failure(128, "fatal: not a git repository")})
		if _, err := g.UnreachableTags(context.Background(), "/work/repo", "", ""); err == nil {
			t.Error("want git's error, got nil")
		}
	})
}

// --- remotes ---

func TestGitCommands_RemoteURLs(t *testing.T) {
	t.Run("lists every remote", func(t *testing.T) {
		out := "remote.origin.url git@github.com:enr/gip.git\nremote.my.fork.url https://example.com/x.git\n"
		g, _ := newTestGit(t, &mockGitWrapper{result: success(out)})
		urls, err := g.RemoteURLs(context.Background(), "/work/r")
		want := map[string]string{"origin": "git@github.com:enr/gip.git", "my.fork": "https://example.com/x.git"}
		if err != nil || !reflect.DeepEqual(urls, want) {
			t.Fatalf("RemoteURLs = %v, %v; want %v", urls, err, want)
		}
	})
	t.Run("exit 1 without stderr means no remote", func(t *testing.T) {
		g, _ := newTestGit(t, &mockGitWrapper{result: failure(1, "")})
		if urls, err := g.RemoteURLs(context.Background(), "/work/r"); err != nil || len(urls) != 0 {
			t.Fatalf("RemoteURLs = %v, %v; want no remotes and no error", urls, err)
		}
	})
	t.Run("outside a repository is an error", func(t *testing.T) {
		g, _ := newTestGit(t, &mockGitWrapper{result: failure(128, "fatal: not a git repository")})
		if _, err := g.RemoteURLs(context.Background(), "/work/r"); err == nil {
			t.Fatal("want an error outside a repository")
		}
	})
}

func TestGitCommands_LsRemote(t *testing.T) {
	t.Run("arguments", func(t *testing.T) {
		mock := &mockGitWrapper{}
		g, _ := newTestGit(t, mock)
		if err := g.LsRemote(context.Background(), "/work/r", "https://example.com/x.git"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertOneRequest(t, mock, []string{"ls-remote", "https://example.com/x.git", "HEAD"}, "/work/r")
		if !mock.requests[0].remote {
			t.Error("ls-remote contacts a remote: want remote set")
		}
	})
	t.Run("git error carries git's message", func(t *testing.T) {
		g, _ := newTestGit(t, &mockGitWrapper{result: failure(128, "fatal: repository not found")})
		if err := g.LsRemote(context.Background(), "", "https://example.com/gone.git"); err == nil || !strings.Contains(err.Error(), "repository not found") {
			t.Fatalf("want git's message in the error, got %v", err)
		}
	})
}

// --- pull results ---

func TestGitCommands_Head(t *testing.T) {
	t.Run("returns the commit", func(t *testing.T) {
		mock := &mockGitWrapper{result: success("abc123\n")}
		g, _ := newTestGit(t, mock)
		if head, err := g.Head(context.Background(), "/r"); err != nil || head != "abc123" {
			t.Fatalf("Head = %q, %v; want abc123", head, err)
		}
		assertOneRequest(t, mock, []string{"rev-parse", "--verify", "--quiet", "HEAD"}, "/r")
	})
	t.Run("unborn branch is an error", func(t *testing.T) {
		g, _ := newTestGit(t, &mockGitWrapper{result: failure(1, "")})
		if _, err := g.Head(context.Background(), "/r"); err == nil {
			t.Error("want an error on an unborn branch")
		}
	})
}

func TestGitCommands_CountCommits(t *testing.T) {
	mock := &mockGitWrapper{result: success("3\n")}
	g, _ := newTestGit(t, mock)
	if n, err := g.CountCommits(context.Background(), "/r", "aaa", "bbb"); err != nil || n != 3 {
		t.Fatalf("CountCommits = %d, %v; want 3", n, err)
	}
	assertOneRequest(t, mock, []string{"rev-list", "--count", "aaa..bbb"}, "/r")
}
