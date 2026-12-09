package core

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// UnmergedBranch is a branch, local and/or on the remote, carrying commits
// that are not in the base branch. A local branch and the remote branch it
// tracks (or, without upstream, the remote branch with the same name) are
// one entry.
type UnmergedBranch struct {
	// Name is the local branch name, or the remote branch name without the
	// "<remote>/" prefix when the branch exists on the remote only.
	Name string
	// Local is true when the branch exists in the local repository.
	Local bool
	// Remote is the remote-tracking branch (e.g. "origin/feature"), empty
	// when the branch is not on a remote. A local branch may track a branch
	// of a remote other than the main one (e.g. "upstream/feature").
	Remote string
	// RemoteName is the remote of Remote, or of the deleted upstream when
	// UpstreamGone (e.g. "origin").
	RemoteName string
	// CheckedOut is true for the branch checked out in this worktree.
	CheckedOut bool
	// UpstreamGone is true for a local branch whose upstream was deleted on
	// the remote: often a branch merged with squash or rebase and then
	// deleted by the hosting service, but not always.
	UpstreamGone bool
	// Ahead and Behind compare the local branch with Remote (both set).
	Ahead, Behind int
	// Commits counts the commits not in the base branch, leaving out the
	// ones whose change is already there (rebased or cherry-picked).
	Commits int
	// LastCommit is the committer date of the most recent tip.
	LastCommit time.Time
	// LastCommitRelative is LastCommit as git prints it ("3 weeks ago").
	LastCommitRelative string
}

// OnlyLocal reports a branch that exists only in this repository: its commits
// are nowhere else.
func (b UnmergedBranch) OnlyLocal() bool {
	return b.Local && b.Remote == "" && !b.UpstreamGone
}

// UnmergedOptions tunes UnmergedBranches.
type UnmergedOptions struct {
	// Into is the name of the base branch; empty means the default branch
	// of the remote (<remote>/HEAD), else main, else master.
	Into string
	// Exclude, when not nil, leaves out the branches whose name it accepts.
	Exclude func(name string) bool
}

// UnmergedReport is the result of UnmergedBranches.
type UnmergedReport struct {
	// Base is the branch the others are compared to, as it is counted:
	// the remote-tracking branch when it exists ("origin/main"), else the
	// local one ("main").
	Base string
	// Remote is the remote whose branches were read, empty when none.
	Remote   string
	Branches []UnmergedBranch
}

// ErrNoBaseBranch is returned (wrapped) by UnmergedBranches when the base
// branch does not exist, locally or on the remote.
var ErrNoBaseBranch = errors.New("base branch not found")

const unmergedRefFormat = "--format=%(refname)%09%(objectname)%09%(upstream)%09%(upstream:track,nobracket)%09%(HEAD)%09%(committerdate:iso-strict)%09%(committerdate:relative)%09%(symref)%09%(upstream:remotename)%09%(upstream:remoteref)"

// branchRef is one line of for-each-ref with unmergedRefFormat.
type branchRef struct {
	ref, sha, upstream, track string
	// upstreamRemote and upstreamRef are the remote and the branch on it
	// (refs/heads/x) of upstream
	upstreamRemote, upstreamRef string
	head                        bool
	date                        time.Time
	relDate                     string
}

func parseBranchRefs(stdout string) []branchRef {
	var refs []branchRef
	for _, line := range strings.Split(stdout, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) < 10 || f[7] != "" { // symbolic refs (origin/HEAD) are aliases
			continue
		}
		r := branchRef{ref: f[0], sha: f[1], upstream: f[2], track: f[3], head: f[4] == "*", relDate: f[6],
			upstreamRemote: f[8], upstreamRef: f[9]}
		r.date, _ = time.Parse(time.RFC3339, f[5])
		refs = append(refs, r)
	}
	return refs
}

// mainRemote returns "origin" when it exists, else the only remote, else "".
func (g *GitCommands) mainRemote(ctx context.Context, dirpath string) (string, error) {
	r := g.executor.exec(runcmdWrapperRequest{ctx: ctx, args: []string{"remote"}, workingDir: dirpath})
	if !r.Success() {
		return "", gitResultError(r)
	}
	var remotes []string
	for _, line := range strings.Split(r.Stdout().String(), "\n") {
		if name := strings.TrimSpace(line); name != "" {
			if name == "origin" {
				return name, nil
			}
			remotes = append(remotes, name)
		}
	}
	if len(remotes) == 1 {
		return remotes[0], nil
	}
	return "", nil
}

// remoteDefaultBranch returns the branch <remote>/HEAD points to ("main"), or
// "" when it is not set (repositories not created by clone).
func (g *GitCommands) remoteDefaultBranch(ctx context.Context, dirpath, remote string) string {
	if remote == "" {
		return ""
	}
	r := g.executor.exec(runcmdWrapperRequest{
		ctx:        ctx,
		args:       []string{"symbolic-ref", "-q", "refs/remotes/" + remote + "/HEAD"},
		workingDir: dirpath,
	})
	if !r.Success() {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(r.Stdout().String()), "refs/remotes/"+remote+"/")
}

// noMergedRefs returns the refs (local branches and branches of remote) whose
// tip is not reachable from base.
func (g *GitCommands) noMergedRefs(ctx context.Context, dirpath, base string, patterns []string) (map[string]bool, error) {
	args := append([]string{"for-each-ref", "--format=%(refname)", "--no-merged=" + base}, patterns...)
	r := g.executor.exec(runcmdWrapperRequest{ctx: ctx, args: args, workingDir: dirpath})
	if !r.Success() {
		return nil, gitResultError(r)
	}
	set := make(map[string]bool)
	for _, line := range strings.Split(r.Stdout().String(), "\n") {
		if ref := strings.TrimSpace(line); ref != "" {
			set[ref] = true
		}
	}
	return set, nil
}

// revListCount runs "git rev-list --count <args>" and parses the number(s).
func (g *GitCommands) revListCount(ctx context.Context, dirpath string, args ...string) ([]int, error) {
	r := g.executor.exec(runcmdWrapperRequest{
		ctx:        ctx,
		args:       append([]string{"rev-list", "--count"}, args...),
		workingDir: dirpath,
	})
	if !r.Success() {
		return nil, gitResultError(r)
	}
	var out []int
	for _, field := range strings.Fields(r.Stdout().String()) {
		var n int
		if _, err := fmt.Sscanf(field, "%d", &n); err != nil {
			return nil, fmt.Errorf("unexpected git rev-list output %q", r.Stdout().String())
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("unexpected git rev-list output %q", r.Stdout().String())
	}
	return out, nil
}

// unmergedScan holds the state of one UnmergedBranches call.
type unmergedScan struct {
	remote                string
	localBase, remoteBase string // full ref names, empty when missing
	baseName              string // base branch name, without remote
	refs                  map[string]branchRef
}

// resolveBase picks the base branch: into, else <remote>/HEAD, else main,
// else master; it must exist locally or on the remote. into may name the
// remote-tracking branch ("origin/main"), as the report prints it.
func (s *unmergedScan) resolveBase(into, remoteHead string) error {
	for _, name := range s.baseCandidates(into, remoteHead) {
		if name == "" {
			continue
		}
		if _, ok := s.refs["refs/heads/"+name]; ok {
			s.localBase = "refs/heads/" + name
		}
		if _, ok := s.refs[s.remotePrefix()+name]; ok && s.remote != "" {
			s.remoteBase = s.remotePrefix() + name
		}
		if s.localBase != "" || s.remoteBase != "" {
			s.baseName = name
			return nil
		}
	}
	if into != "" {
		return fmt.Errorf("%w: %s", ErrNoBaseBranch, into)
	}
	return fmt.Errorf("%w: no %s/HEAD, main or master", ErrNoBaseBranch, s.remoteOrDefault())
}

// baseCandidates lists the names resolveBase tries, in order.
func (s *unmergedScan) baseCandidates(into, remoteHead string) []string {
	if into == "" {
		return []string{remoteHead, "main", "master"}
	}
	if name, ok := strings.CutPrefix(into, s.remote+"/"); ok && s.remote != "" {
		return []string{into, name}
	}
	return []string{into}
}

func (s *unmergedScan) remotePrefix() string { return "refs/remotes/" + s.remote + "/" }

func (s *unmergedScan) remoteOrDefault() string {
	if s.remote == "" {
		return "origin"
	}
	return s.remote
}

// primaryBase is the base commits are counted against: the remote one when
// it exists, since that is where the work is shared.
func (s *unmergedScan) primaryBase() string {
	if s.remoteBase != "" {
		return s.remoteBase
	}
	return s.localBase
}

func (s *unmergedScan) isBase(ref string) bool {
	return ref == s.localBase || ref == s.remoteBase
}

// candidate is a logical branch before counting: its local and remote refs.
type candidate struct {
	branch        UnmergedBranch
	local, remote string // full ref names, empty when missing
	trackPaired   bool   // remote is the upstream, Ahead/Behind already known
}

// sortedRefs returns the ref names in order, for a stable pairing.
func (s *unmergedScan) sortedRefs() []string {
	names := make([]string, 0, len(s.refs))
	for ref := range s.refs {
		names = append(names, ref)
	}
	sort.Strings(names)
	return names
}

// pair builds the logical branches from the local and remote refs.
func (s *unmergedScan) pair(exclude func(string) bool) []candidate {
	if exclude == nil {
		exclude = func(string) bool { return false }
	}
	names := s.sortedRefs()
	paired := make(map[string]bool)
	out := s.localCandidates(names, exclude, paired)
	return append(out, s.remoteCandidates(names, exclude, paired)...)
}

func (s *unmergedScan) localCandidates(names []string, exclude func(string) bool, paired map[string]bool) []candidate {
	var out []candidate
	for _, ref := range names {
		if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok && !s.isBase(ref) && !exclude(name) {
			out = append(out, s.localCandidate(ref, name, paired))
		}
	}
	return out
}

// remoteCandidates returns the remote branches not paired with a local one.
func (s *unmergedScan) remoteCandidates(names []string, exclude func(string) bool, paired map[string]bool) []candidate {
	if s.remote == "" {
		return nil
	}
	var out []candidate
	for _, ref := range names {
		name, ok := strings.CutPrefix(ref, s.remotePrefix())
		if ok && !paired[ref] && !s.isBase(ref) && !exclude(name) {
			out = append(out, candidate{branch: UnmergedBranch{Name: name, Remote: shortRef(ref), RemoteName: s.remote}, remote: ref})
		}
	}
	return out
}

// upstreamUsable reports whether the upstream of a local branch is a remote
// branch other than the base: "git checkout -b x origin/main" tracks the
// base, which says nothing about where x was pushed.
func (s *unmergedScan) upstreamUsable(r branchRef) bool {
	return strings.HasPrefix(r.upstream, "refs/remotes/") && r.upstreamRef != "refs/heads/"+s.baseName
}

// sameNameRemote returns the branch of the main remote with the name of a
// local branch, when it exists and is still free.
func (s *unmergedScan) sameNameRemote(name string, paired map[string]bool) string {
	same := s.remotePrefix() + name
	if _, exists := s.refs[same]; !exists || s.remote == "" || paired[same] || s.isBase(same) {
		return ""
	}
	return same
}

// localCandidate pairs a local branch with its upstream or, when that is not
// usable (none, the base, already taken), with the branch of the main remote
// with the same name. An upstream on another remote is reported without
// being read: only the main remote's branches are loaded.
func (s *unmergedScan) localCandidate(ref, name string, paired map[string]bool) candidate {
	r := s.refs[ref]
	c := candidate{branch: UnmergedBranch{Name: name, Local: true, CheckedOut: r.head}, local: ref}
	usable := s.upstreamUsable(r) && !paired[r.upstream]
	_, loaded := s.refs[r.upstream]
	switch {
	case usable && strings.TrimSpace(r.track) == "gone":
		c.branch.UpstreamGone, c.branch.RemoteName = true, r.upstreamRemote
		return c
	case usable && loaded:
		c.remote, c.trackPaired = r.upstream, true
		c.branch.Ahead, c.branch.Behind, _ = parseTrack(r.track)
	case usable && r.upstreamRemote != s.remote:
		c.branch.Remote, c.branch.RemoteName = shortRef(r.upstream), r.upstreamRemote
		c.branch.Ahead, c.branch.Behind, _ = parseTrack(r.track)
		return c
	default:
		c.remote = s.sameNameRemote(name, paired)
	}
	if c.remote != "" {
		paired[c.remote] = true
		c.branch.Remote, c.branch.RemoteName = shortRef(c.remote), s.remote
	}
	return c
}

// UnmergedBranches lists the local branches, and the branches of the main
// remote (origin, else the only one), whose commits are not in the base
// branch. A branch is merged when its tip is in the base branch locally or on
// the remote, or when each of its commits has an equivalent change there
// (rebase, cherry-pick). Squash merges are not recognised: see
// UnmergedBranch.UpstreamGone. It reads local refs only: run a fetch first to
// see the current state of the remote.
func (g *GitCommands) UnmergedBranches(ctx context.Context, dirpath string, opts UnmergedOptions) (UnmergedReport, error) {
	s, patterns, err := g.resolveScan(ctx, dirpath, opts.Into)
	if err != nil {
		return UnmergedReport{}, err
	}
	report := UnmergedReport{Base: shortRef(s.primaryBase()), Remote: s.remote}
	unmerged, err := g.unmergedRefs(ctx, dirpath, s, patterns)
	if err != nil {
		return UnmergedReport{}, err
	}
	report.Branches, err = g.countAll(ctx, dirpath, s, s.pair(opts.Exclude), unmerged)
	return report, err
}

// resolveScan validates the arguments, reads the branches and resolves the
// base branch; it returns the ref patterns read.
func (g *GitCommands) resolveScan(ctx context.Context, dirpath, into string) (*unmergedScan, []string, error) {
	if strings.HasPrefix(dirpath, "-") {
		return nil, nil, fmt.Errorf("invalid dirpath: cannot start with '-'")
	}
	if into != "" && !validRefArg(into) {
		return nil, nil, fmt.Errorf("invalid branch name %q", into)
	}
	remote, err := g.mainRemote(ctx, dirpath)
	if err != nil {
		return nil, nil, err
	}
	s, patterns, err := g.loadScan(ctx, dirpath, remote)
	if err != nil {
		return nil, nil, err
	}
	var remoteHead string
	if into == "" {
		remoteHead = g.remoteDefaultBranch(ctx, dirpath, remote)
	}
	if err := s.resolveBase(into, remoteHead); err != nil {
		return nil, nil, err
	}
	return s, patterns, nil
}

// loadScan reads the local branches and those of remote.
func (g *GitCommands) loadScan(ctx context.Context, dirpath, remote string) (*unmergedScan, []string, error) {
	s := &unmergedScan{remote: remote, refs: make(map[string]branchRef)}
	patterns := []string{"refs/heads"}
	if remote != "" {
		patterns = append(patterns, "refs/remotes/"+remote)
	}
	r := g.executor.exec(runcmdWrapperRequest{
		ctx:        ctx,
		args:       append([]string{"for-each-ref", unmergedRefFormat}, patterns...),
		workingDir: dirpath,
	})
	if !r.Success() {
		return nil, nil, gitResultError(r)
	}
	for _, ref := range parseBranchRefs(r.Stdout().String()) {
		s.refs[ref.ref] = ref
	}
	return s, patterns, nil
}

// countAll counts the candidates with an unmerged tip and keeps the ones
// with at least one commit whose change is not in the base.
func (g *GitCommands) countAll(ctx context.Context, dirpath string, s *unmergedScan, candidates []candidate, unmerged map[string]bool) ([]UnmergedBranch, error) {
	var out []UnmergedBranch
	for _, c := range candidates {
		if !unmerged[c.local] && !unmerged[c.remote] {
			continue
		}
		b, err := g.countUnmerged(ctx, dirpath, s, c, unmerged)
		if err != nil {
			return nil, err
		}
		if b.Commits > 0 {
			out = append(out, b)
		}
	}
	return out, nil
}

// BaseBranch returns the branch UnmergedBranches would compare with, as it
// counts it ("origin/main", else "main"), or an error wrapping
// ErrNoBaseBranch when into (or, empty, the default branch) does not exist
// locally or on the main remote. It reads local refs only.
func (g *GitCommands) BaseBranch(ctx context.Context, dirpath, into string) (string, error) {
	s, _, err := g.resolveScan(ctx, dirpath, into)
	if err != nil {
		return "", err
	}
	return shortRef(s.primaryBase()), nil
}

func shortRef(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/")
}

// unmergedRefs returns the refs not reachable from any of the bases.
func (g *GitCommands) unmergedRefs(ctx context.Context, dirpath string, s *unmergedScan, patterns []string) (map[string]bool, error) {
	var result map[string]bool
	for _, base := range []string{s.localBase, s.remoteBase} {
		if base == "" {
			continue
		}
		set, err := g.noMergedRefs(ctx, dirpath, base, patterns)
		if err != nil {
			return nil, err
		}
		if result == nil {
			result = set
			continue
		}
		for ref := range result {
			if !set[ref] {
				delete(result, ref)
			}
		}
	}
	return result, nil
}

// uniqueCommits counts the commits of tip whose change is in none of the
// bases (git rev-list --cherry-pick): the fewest over the bases, so that a
// branch merged locally but not pushed yet counts as merged, as it does for
// reachability.
func (g *GitCommands) uniqueCommits(ctx context.Context, dirpath string, s *unmergedScan, tip string) (int, error) {
	best := -1
	seen := map[string]bool{}
	for _, ref := range []string{s.primaryBase(), s.localBase} {
		base := s.refs[ref].sha
		if ref == "" || seen[base] {
			continue
		}
		seen[base] = true
		n, err := g.revListCount(ctx, dirpath, "--right-only", "--cherry-pick", base+"..."+tip)
		if err != nil {
			return 0, err
		}
		if best < 0 || n[0] < best {
			best = n[0]
		}
		if best == 0 {
			break
		}
	}
	return best, nil
}

// pairDelta sets Ahead/Behind of a local branch paired by name with a remote
// branch: without upstream git does not track it.
func (g *GitCommands) pairDelta(ctx context.Context, dirpath string, s *unmergedScan, c candidate, b *UnmergedBranch) error {
	local, remote := s.refs[c.local].sha, s.refs[c.remote].sha
	if local == remote {
		return nil
	}
	n, err := g.revListCount(ctx, dirpath, "--left-right", local+"..."+remote)
	if err != nil {
		return err
	}
	if len(n) == 2 {
		b.Ahead, b.Behind = n[0], n[1]
	}
	return nil
}

// countUnmerged fills Commits, LastCommit and, for a pair matched by name,
// Ahead/Behind. Commits is the highest count of the two tips.
func (g *GitCommands) countUnmerged(ctx context.Context, dirpath string, s *unmergedScan, c candidate, unmerged map[string]bool) (UnmergedBranch, error) {
	b := c.branch
	for _, ref := range []string{c.local, c.remote} {
		if ref == "" {
			continue
		}
		tip := s.refs[ref]
		if b.LastCommitRelative == "" || tip.date.After(b.LastCommit) {
			b.LastCommit, b.LastCommitRelative = tip.date, tip.relDate
		}
		n, err := g.tipCommits(ctx, dirpath, s, c, ref, unmerged)
		if err != nil {
			return b, err
		}
		b.Commits = max(b.Commits, n)
	}
	if c.local != "" && c.remote != "" && !c.trackPaired {
		return b, g.pairDelta(ctx, dirpath, s, c, &b)
	}
	return b, nil
}

// tipCommits counts the commits of one tip of c; 0 when the tip is merged or
// is the same commit as the local tip (already counted).
func (g *GitCommands) tipCommits(ctx context.Context, dirpath string, s *unmergedScan, c candidate, ref string, unmerged map[string]bool) (int, error) {
	tip := s.refs[ref].sha
	if !unmerged[ref] || (ref == c.remote && tip == s.refs[c.local].sha) {
		return 0, nil
	}
	return g.uniqueCommits(ctx, dirpath, s, tip)
}

// FetchPrune updates the remote-tracking branches of every remote
// (git fetch --all --prune) without printing anything: branches deleted on a
// remote disappear, so their local branches show their upstream as gone.
func (g *GitCommands) FetchPrune(ctx context.Context, dirpath string) error {
	if strings.HasPrefix(dirpath, "-") {
		return fmt.Errorf("invalid dirpath: cannot start with '-'")
	}
	r := g.executor.exec(runcmdWrapperRequest{
		ctx:        ctx,
		args:       []string{"fetch", "--all", "--prune", "--quiet"},
		workingDir: dirpath,
		remote:     true,
	})
	if !r.Success() {
		return gitResultError(r)
	}
	return nil
}
