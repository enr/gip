package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/urfave/cli/v2"
)

func testCommands() []*cli.Command {
	return []*cli.Command{
		{Name: "status", Aliases: []string{"s"}, Flags: []cli.Flag{
			&cli.IntFlag{Name: "jobs", Aliases: []string{"j"}},
			&cli.StringSliceFlag{Name: "tag"},
			&cli.BoolFlag{Name: "dirty"},
		}},
		{Name: "exec", Flags: []cli.Flag{
			&cli.IntFlag{Name: "jobs", Aliases: []string{"j"}},
		}},
		{Name: "init", Flags: []cli.Flag{
			&cli.BoolFlag{Name: "force"},
			// Same name as a global flag: the command's one wins.
			&cli.BoolFlag{Name: "quiet"},
		}},
	}
}

func testGlobals() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "file", Aliases: []string{"f"}},
		&cli.BoolFlag{Name: "quiet", Aliases: []string{"q"}},
		&cli.BoolFlag{Name: "json"},
	}
}

func TestHoistGlobalFlags(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"nothing to do", []string{"gip", "status"}, []string{"gip", "status"}},
		{"already before", []string{"gip", "--json", "status"}, []string{"gip", "--json", "status"}},
		{"bool after command", []string{"gip", "status", "--json"}, []string{"gip", "--json", "status"}},
		{"alias after command", []string{"gip", "s", "-q", "--dirty"}, []string{"gip", "-q", "s", "--dirty"}},
		{"value flag after command", []string{"gip", "status", "-f", "x.yml", "-j", "2"}, []string{"gip", "-f", "x.yml", "status", "-j", "2"}},
		{"value with equals", []string{"gip", "status", "--file=x.yml"}, []string{"gip", "--file=x.yml", "status"}},
		{"command flag values skipped", []string{"gip", "status", "-j", "8", "--tag", "work", "--json"}, []string{"gip", "--json", "status", "-j", "8", "--tag", "work"}},
		{"global value before command", []string{"gip", "-f", "status", "exec", "--json"}, []string{"gip", "-f", "status", "--json", "exec"}},
		{"stops at --", []string{"gip", "exec", "-j", "2", "--", "git", "log", "-q", "--json"}, []string{"gip", "exec", "-j", "2", "--", "git", "log", "-q", "--json"}},
		{"hoists before --", []string{"gip", "exec", "--json", "--", "make", "-q"}, []string{"gip", "--json", "exec", "--", "make", "-q"}},
		{"stops at positional", []string{"gip", "exec", "git", "status", "-q"}, []string{"gip", "exec", "git", "status", "-q"}},
		{"command flag wins", []string{"gip", "init", "--quiet", "--json"}, []string{"gip", "--json", "init", "--quiet"}},
		{"unknown command", []string{"gip", "stauts", "--json"}, []string{"gip", "stauts", "--json"}},
		{"unknown flag left", []string{"gip", "status", "--nope", "--json"}, []string{"gip", "--json", "status", "--nope"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hoistGlobalFlags(tc.in, testGlobals(), testCommands())
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("hoistGlobalFlags(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

// gitStderrError builds an error that carries raw git stderr, trailing
// newlines included, as the git wrapper does.
func gitStderrError(msg string) error {
	return errors.New(msg)
}

func TestErrorSummaryLine(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{errors.New("exit status 1"), "exit status 1"},
		{
			gitStderrError("exit status 128: Cloning into '/x'...\nfatal: could not read Username for 'https://github.com': terminal prompts disabled\n"),
			"exit status 128: fatal: could not read Username for 'https://github.com': terminal prompts disabled (hint: authentication required: configure a git credential helper or use an SSH URL)",
		},
		{gitStderrError("exit status 2: first\nsecond\n\n"), "exit status 2: second"},
		{errors.New("ssh: connect\nfatal: Could not resolve host: nowhere"), "ssh: fatal: Could not resolve host: nowhere (hint: host not resolved: check the repository URL and the network)"},
	}
	for _, tc := range cases {
		if got := errorSummaryLine(tc.err); got != tc.want {
			t.Errorf("errorSummaryLine(%q)\n got: %q\nwant: %q", tc.err, got, tc.want)
		}
		if strings.Contains(errorSummaryLine(tc.err), "\n") {
			t.Errorf("errorSummaryLine(%q) is not a single line", tc.err)
		}
	}
	if errorSummaryLine(nil) != "" {
		t.Error("nil error must give an empty line")
	}
}

func TestColorEnabled(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "")
	if colorEnabled(f) {
		t.Error("a regular file is not a terminal: no colors expected")
	}
	t.Setenv("FORCE_COLOR", "1")
	if !colorEnabled(f) {
		t.Error("FORCE_COLOR must enable colors")
	}
	t.Setenv("NO_COLOR", "1")
	if colorEnabled(f) {
		t.Error("NO_COLOR must win over FORCE_COLOR")
	}
}

func TestANSIStripWriter(t *testing.T) {
	var buf bytes.Buffer
	w := ansiStripWriter{w: &buf}
	in := "\x1b[0;33mwarning\n\x1b[0m"
	n, err := w.Write([]byte(in))
	if err != nil || n != len(in) {
		t.Fatalf("Write = %d, %v; want %d, nil", n, err, len(in))
	}
	if buf.String() != "warning\n" {
		t.Fatalf("got %q", buf.String())
	}
}

// hygieneConfig is a project on a self-hosted provider whose directory is
// missing, run with output captured (not a terminal).
func hygieneConfig(t *testing.T) (cfg, missing string) {
	t.Helper()
	root := t.TempDir()
	missing = filepath.Join(root, "missing")
	cfg = writeConfig(t, filepath.Join(root, "gip.yml"),
		gipProject{Name: "selfhosted", Repository: "https://git.internal.example/team/app.git", LocalPath: missing})
	return cfg, missing
}

func TestCLIOutput_NonTerminal_NoColorsNoNoise(t *testing.T) {
	cfg, missing := hygieneConfig(t)

	r := expectExit(t, exitOK, "-f", cfg, "status")
	if strings.Contains(r.stdout+r.stderr, "\x1b[") {
		t.Errorf("ANSI codes written to a non-terminal:\n%q\n%q", r.stdout, r.stderr)
	}
	if strings.Contains(r.stderr, "provider") {
		t.Errorf("provider notice must be shown only with --debug:\n%s", r)
	}
	if strings.Contains(r.stderr, "using configuration") {
		t.Errorf("no configuration banner expected with -f:\n%s", r)
	}
	if !strings.Contains(r.stderr, "selfhosted: "+missing+" does not exist (clone it with 'gip pull --all'") {
		t.Errorf("the missing directory warning must still be printed:\n%s", r)
	}
}

func TestCLIOutput_GlobalFlagsAfterCommand(t *testing.T) {
	cfg, _ := hygieneConfig(t)
	env := decodeCommandJSON(t, expectExit(t, exitOK, "status", "-f", cfg, "--json"))
	if env.Command != "status" || len(env.Projects) != 1 {
		t.Errorf("want the status envelope of one project, got %+v", env)
	}
}

func TestCLIOutput_UnknownCommand_SuggestsAndExitsUsage(t *testing.T) {
	cfg, _ := hygieneConfig(t)
	r := expectExit(t, exitUsage, "-f", cfg, "stauts")
	if !strings.Contains(r.stderr, `unknown command "stauts"`) || !strings.Contains(r.stderr, `"status"`) {
		t.Errorf("want the unknown command and the suggestion:\n%s", r)
	}
}

func TestCLIConfigurationErrors_MissingConfigurationPointsToInit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if r := runGipIn(t, dir, "status"); r.code != exitUsage || !strings.Contains(r.stderr, "gip init") {
		t.Errorf("want exit %d and a pointer to 'gip init', got %s", exitUsage, r)
	}
}

func TestCLIConfigurationErrors_InvalidYAMLReportedOnce(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.yml")
	writeFile(t, bad, "- name: x\n  local_path: [\n")
	r := expectExit(t, exitUsage, "-f", bad, "list")
	if n := strings.Count(r.stderr, "did not find expected node content"); n != 1 {
		t.Errorf("want the parse error once, got %d times:\n%s", n, r)
	}
}

func TestCLIConfigurationErrors_InvalidJSONIsUsageError(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	writeFile(t, bad, `[{"name": "x", "local_path": "/tmp/x"`)
	if r := expectExit(t, exitUsage, "-f", bad, "list"); !strings.Contains(r.stderr, "bad.json") {
		t.Errorf("want the error to name the file:\n%s", r)
	}
}

func TestMoveFlagsBeforeArgs(t *testing.T) {
	commands := []*cli.Command{
		{Name: "init", Flags: []cli.Flag{
			&cli.StringFlag{Name: "output", Aliases: []string{"o"}},
			&cli.BoolFlag{Name: "force"},
			&cli.IntFlag{Name: "depth"},
		}},
		{Name: "status"},
	}
	cases := []struct{ in, want []string }{
		{[]string{"gip", "init", "dir", "-o", "x", "--force"}, []string{"gip", "init", "-o", "x", "--force", "dir"}},
		{[]string{"gip", "init", "--depth", "3", "dir"}, []string{"gip", "init", "--depth", "3", "dir"}},
		{[]string{"gip", "-f", "c", "init", "dir", "--output=x"}, []string{"gip", "-f", "c", "init", "--output=x", "dir"}},
		{[]string{"gip", "init"}, []string{"gip", "init"}},
		{[]string{"gip", "status", "x", "-q"}, []string{"gip", "status", "x", "-q"}},
	}
	for _, tc := range cases {
		if got := moveFlagsBeforeArgs(tc.in, testGlobals(), commands); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("moveFlagsBeforeArgs(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
		}
	}
}
