package main

// Shared test infrastructure of package main:
//   - TestMain isolates the tests from the developer's environment (git
//     configuration, HOME, GIP_FILE, colors) and builds the gip binary once;
//   - the test binary doubles as a portable fake git (installFakeGit);
//   - writeConfig builds configuration files from gipProject values;
//   - runGip, runGit and decodeCommandJSON run the binaries and read results.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/enr/clui"
	"gopkg.in/yaml.v3"
)

var (
	// gipBin is the gip binary built once by TestMain.
	gipBin string
	// realGit is the git executable found before any fake git is installed.
	realGit string
	// fakeGitDir holds a "git" executable that is the test binary itself.
	fakeGitDir string
)

const (
	envFakeGit      = "GIP_TEST_FAKE_GIT" // "1": the test binary acts as git
	envFakeGitRules = "GIP_TEST_FAKE_GIT_RULES"
	envFakeGitLog   = "GIP_TEST_FAKE_GIT_LOG"
	envFakeGitReal  = "GIP_TEST_FAKE_GIT_REAL"
	// envE2ECoverDir, when set, builds the binary with -cover and collects the
	// coverage of every gip run there (go tool covdata percent -i=<dir>).
	envE2ECoverDir = "GIP_E2E_COVERDIR"
)

func TestMain(m *testing.M) {
	if os.Getenv(envFakeGit) == "1" {
		os.Exit(fakeGitMain(os.Args[1:]))
	}
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	tmp, err := os.MkdirTemp("", "gip-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(tmp)

	if err := isolateEnvironment(filepath.Join(tmp, "home")); err != nil {
		fmt.Fprintln(os.Stderr, "isolating the environment:", err)
		return 1
	}
	realGit, _ = exec.LookPath("git")
	gipBin = filepath.Join(tmp, binaryName("gip"))
	if err := buildGip(gipBin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fakeGitDir = filepath.Join(tmp, "fakegit")
	if err := installTestBinaryAsGit(fakeGitDir); err != nil {
		fmt.Fprintln(os.Stderr, "installing the fake git:", err)
		return 1
	}
	return m.Run()
}

// isolateEnvironment keeps the developer's configuration out of the tests and
// of every process they start: no global or system git configuration (signing,
// pull.rebase, hooks, insteadOf), a fixed identity, an empty home without
// ~/.gip, no GIP_FILE and no color settings.
func isolateEnvironment(home string) error {
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "gip test",
		"GIT_AUTHOR_EMAIL":    "test@example.com",
		"GIT_COMMITTER_NAME":  "gip test",
		"GIT_COMMITTER_EMAIL": "test@example.com",
		"GIT_TERMINAL_PROMPT": "0",
		"HOME":                home,
		"USERPROFILE":         home,
	} {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	for _, k := range []string{"GIP_FILE", "NO_COLOR", "FORCE_COLOR", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_DIR", "GIT_WORK_TREE"} {
		if err := os.Unsetenv(k); err != nil {
			return err
		}
	}
	return nil
}

func buildGip(out string) error {
	args := []string{"build", "-mod", "vendor", "-o", out}
	if dir := os.Getenv(envE2ECoverDir); dir != "" {
		args = append(args, "-cover", "-coverpkg=github.com/enr/gip/...")
		if err := os.Setenv("GOCOVERDIR", dir); err != nil {
			return err
		}
	}
	if b, err := exec.Command("go", append(args, ".")...).CombinedOutput(); err != nil {
		return fmt.Errorf("building gip: %v\n%s", err, b)
	}
	return nil
}

func binaryName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// installTestBinaryAsGit makes dir/git (git.exe on Windows) run this test
// binary: a symbolic link where possible, else a copy.
func installTestBinaryAsGit(dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	target := filepath.Join(dir, binaryName("git"))
	if os.Symlink(self, target) == nil || os.Link(self, target) == nil {
		return nil
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// gipBinary returns the gip binary built by TestMain.
func gipBinary(t *testing.T) string {
	t.Helper()
	if gipBin == "" {
		t.Fatal("gip binary not built: TestMain did not run")
	}
	return gipBin
}

// requireGit skips the test when no real git is installed.
func requireGit(t *testing.T) {
	t.Helper()
	if realGit == "" {
		t.Skip("git not available")
	}
}

// --- fake git ---

// fakeGitRule is what the fake git does for one subcommand.
type fakeGitRule struct {
	Stdout string        `json:"stdout,omitempty"`
	Stderr string        `json:"stderr,omitempty"`
	Exit   int           `json:"exit,omitempty"`
	Sleep  time.Duration `json:"sleep,omitempty"`
	Real   bool          `json:"real,omitempty"` // run the real git with the same arguments
}

// fakeGitRules maps a git subcommand ("status", "pull", "version"...) to its
// rule; "*" applies to the others. Without a rule the fake git exits 0
// silently.
type fakeGitRules map[string]fakeGitRule

// fakeGit is an installed fake git and the log of its calls.
type fakeGit struct {
	log string
}

// fakeGitCall is one run of the fake git, in start order.
type fakeGitCall struct {
	pid      string
	sub, dir string
	ended    bool
}

// installFakeGit puts a fake git first in PATH for the processes the test
// starts (gip and what gip runs). Every run is logged, so the test can check
// which git commands ran, where, and how many at the same time.
func installFakeGit(t *testing.T, rules fakeGitRules) *fakeGit {
	t.Helper()
	data, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeGit{log: filepath.Join(t.TempDir(), "fakegit.log")}
	t.Setenv(envFakeGit, "1")
	t.Setenv(envFakeGitRules, string(data))
	t.Setenv(envFakeGitLog, f.log)
	t.Setenv(envFakeGitReal, realGit)
	t.Setenv("PATH", fakeGitDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return f
}

// calls returns the runs of subcommand sub ("" for all), in start order.
func (f *fakeGit) calls(t *testing.T, sub string) []fakeGitCall {
	t.Helper()
	file, err := os.Open(f.log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var all []fakeGitCall
	index := map[string]int{}
	sc := bufio.NewScanner(file)
	for sc.Scan() {
		fields := strings.SplitN(sc.Text(), "\t", 4)
		if len(fields) != 4 {
			t.Fatalf("malformed fake git log line %q", sc.Text())
		}
		switch fields[0] {
		case "start":
			index[fields[1]] = len(all)
			all = append(all, fakeGitCall{pid: fields[1], sub: fields[2], dir: fields[3]})
		case "end":
			all[index[fields[1]]].ended = true
		}
	}
	var out []fakeGitCall
	for _, c := range all {
		if sub == "" || c.sub == sub {
			out = append(out, c)
		}
	}
	return out
}

// maxConcurrent is the largest number of runs of subcommand sub that were
// running at the same time, read from the start/end order of the log.
func (f *fakeGit) maxConcurrent(t *testing.T, sub string) int {
	t.Helper()
	data, err := os.ReadFile(f.log)
	if err != nil {
		t.Fatalf("no fake git call logged: %v", err)
	}
	running, peak := map[string]bool{}, 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.SplitN(line, "\t", 4)
		if len(fields) != 4 || fields[2] != sub {
			continue
		}
		if fields[0] == "start" {
			running[fields[1]] = true
		} else {
			delete(running, fields[1])
		}
		if len(running) > peak {
			peak = len(running)
		}
	}
	return peak
}

// fakeGitMain is the fake git: it applies the rule of the subcommand and logs
// "start" and "end" lines (one write each, appended) to the log file.
func fakeGitMain(args []string) int {
	var rules fakeGitRules
	if err := json.Unmarshal([]byte(os.Getenv(envFakeGitRules)), &rules); err != nil {
		fmt.Fprintln(os.Stderr, "fake git: bad rules:", err)
		return 2
	}
	sub := gitSubcommand(args)
	rule, ok := rules[sub]
	if !ok {
		rule = rules["*"]
	}
	dir, _ := os.Getwd()
	pid := fmt.Sprint(os.Getpid())
	fakeGitLog("start", pid, sub, dir)
	defer fakeGitLog("end", pid, sub, dir)

	time.Sleep(rule.Sleep)
	if rule.Real {
		cmd := exec.Command(os.Getenv(envFakeGitReal), args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		cmd.Env = withoutFakeGit(os.Environ())
		var ee *exec.ExitError
		if err := cmd.Run(); errors.As(err, &ee) {
			return ee.ExitCode()
		} else if err != nil {
			fmt.Fprintln(os.Stderr, "fake git:", err)
			return 2
		}
		return 0
	}
	fmt.Fprint(os.Stdout, rule.Stdout)
	fmt.Fprint(os.Stderr, rule.Stderr)
	return rule.Exit
}

func fakeGitLog(event, pid, sub, dir string) {
	f, err := os.OpenFile(os.Getenv(envFakeGitLog), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(event + "\t" + pid + "\t" + sub + "\t" + dir + "\n")
}

// withoutFakeGit drops the fake git from the environment of the real git, so
// that hooks or helpers it runs find the real one.
func withoutFakeGit(env []string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, envFakeGit+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// gitSubcommand is the git subcommand in args, after the global options gip
// passes before it ("-c key=value", "-C dir").
func gitSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c" || a == "-C":
			i++
		case a == "--version":
			return "version"
		case strings.HasPrefix(a, "-"):
		default:
			return a
		}
	}
	return ""
}

func TestGitSubcommand(t *testing.T) {
	cases := map[string][]string{
		"status":  {"-c", "core.quotepath=off", "status", "--porcelain"},
		"pull":    {"pull"},
		"version": {"--version"},
		"log":     {"-C", "/r", "log", "-1"},
		"":        {"-c", "a=b"},
	}
	for want, args := range cases {
		if got := gitSubcommand(args); got != want {
			t.Errorf("gitSubcommand(%q) = %q, want %q", args, got, want)
		}
	}
}

// --- configuration files ---

// project returns a project named name at dir, with a repository URL that is
// never contacted.
func project(name, dir string) gipProject {
	return gipProject{Name: name, LocalPath: dir, Repository: "https://example.com/" + name + ".git"}
}

// numberedProjects returns repo1..repoN at the given directories.
func numberedProjects(dirs ...string) []gipProject {
	ps := make([]gipProject, 0, len(dirs))
	for i, d := range dirs {
		ps = append(ps, project(fmt.Sprintf("repo%d", i+1), d))
	}
	return ps
}

// writeConfig writes the projects as a YAML configuration file at path, with
// the YAML encoder (paths with spaces, colons or backslashes stay intact).
func writeConfig(t *testing.T, path string, projects ...gipProject) string {
	t.Helper()
	if projects == nil {
		projects = []gipProject{}
	}
	data, err := yaml.Marshal(projects)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data))
	return path
}

// makeConfig writes a configuration listing repo1..repoN at dirs.
func makeConfig(t *testing.T, path string, dirs ...string) string {
	t.Helper()
	return writeConfig(t, path, numberedProjects(dirs...)...)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// makeGitRepo creates a directory that looks like a git repository (an empty
// .git directory): enough for gip to treat it as a project, not for git.
func makeGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatalf("creating %s: %v", dir, err)
	}
}

// --- running processes ---

// runGit runs the real git in dir and returns its output.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	requireGit(t)
	cmd := exec.Command(realGit, args...)
	cmd.Dir = dir
	cmd.Env = withoutFakeGit(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return string(out)
}

// gipResult is the outcome of a gip run.
type gipResult struct {
	stdout, stderr string
	code           int
	elapsed        time.Duration
}

func (r gipResult) String() string {
	return fmt.Sprintf("exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
}

// runGipIn runs the gip binary in dir ("" for the current directory).
func runGipIn(t *testing.T, dir string, args ...string) gipResult {
	t.Helper()
	cmd := exec.Command(gipBinary(t), args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	res := gipResult{stdout: stdout.String(), stderr: stderr.String(), elapsed: time.Since(start)}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running gip %v: %v", args, err)
	}
	return res
}

// expectExit runs gip and fails the test unless it exits with want.
func expectExit(t *testing.T, want int, args ...string) gipResult {
	t.Helper()
	r := runGipIn(t, "", args...)
	if r.code != want {
		t.Fatalf("gip %q: want exit %d, got %s", args, want, r)
	}
	return r
}

// decodeCommandJSON decodes the JSON envelope of a gip command.
func decodeCommandJSON(t *testing.T, r gipResult) commandOutputJSON {
	t.Helper()
	var env commandOutputJSON
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, r)
	}
	return env
}

// projectsByName indexes the projects of a JSON envelope.
func projectsByName(env commandOutputJSON) map[string]projectJSON {
	m := make(map[string]projectJSON, len(env.Projects))
	for _, p := range env.Projects {
		m[p.Name] = p
	}
	return m
}

// mustProject returns the named project of the envelope or fails the test.
func mustProject(t *testing.T, env commandOutputJSON, name string) projectJSON {
	t.Helper()
	for _, p := range env.Projects {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("project %q not in the output: %+v", name, env.Projects)
	return projectJSON{}
}

// --- package globals ---

// withTestGlobals sets the package-level globals for an in-process test and
// restores them when the test ends, so tests do not depend on their order.
func withTestGlobals(t *testing.T) {
	t.Helper()
	oldUI, oldStrict, oldQuiet, oldNoop, oldJSON, oldIgnore := ui, strictMode, quietMode, noopMode, jsonMode, ignoreMissingDirs
	t.Cleanup(func() {
		ui, strictMode, quietMode, noopMode, jsonMode, ignoreMissingDirs = oldUI, oldStrict, oldQuiet, oldNoop, oldJSON, oldIgnore
	})
	u, err := clui.NewClui(func(u *clui.Clui) { u.VerbosityLevel = clui.VerbosityLevelLow })
	if err != nil {
		t.Fatal(err)
	}
	u.StdWriter, u.ErrorWriter = io.Discard, io.Discard
	ui, strictMode, quietMode, noopMode, jsonMode, ignoreMissingDirs = u, false, false, false, false, false
}
