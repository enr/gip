package core

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enr/clui"
)

// The commands run here are the real git: it is required by gip anyway and
// behaves the same on every platform, unlike echo, false, sleep or ls.

func newTestRunner(t *testing.T) (*CommandRunner, string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	ui := clui.DefaultClui()
	ui.Color = false
	ui.StdWriter, ui.ErrorWriter = &strings.Builder{}, &strings.Builder{}
	return NewCommandRunner(ui), git
}

func TestCommandRunner_Run_Success_ReturnsStdoutAndZeroExit(t *testing.T) {
	runner, git := newTestRunner(t)
	res, err := runner.Run(context.Background(), t.TempDir(), git, []string{"--version"})
	if err != nil || res.ExitCode != 0 || !strings.HasPrefix(res.Stdout, "git version") || res.Stderr != "" {
		t.Fatalf("Run(git --version) = %+v, %v; want exit 0 and the version on stdout", res, err)
	}
}

func TestCommandRunner_Run_RunsInWorkingDirectory(t *testing.T) {
	runner, git := newTestRunner(t)
	dir := t.TempDir()
	if out, err := exec.Command(git, "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	res, err := runner.Run(context.Background(), dir, git, []string{"rev-parse", "--show-toplevel"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := filepath.EvalSymlinks(filepath.FromSlash(strings.TrimSpace(res.Stdout)))
	want, _ := filepath.EvalSymlinks(dir)
	if got != want {
		t.Errorf("command ran in %q, want %q", got, want)
	}
}

func TestCommandRunner_Run_FailingCommand_ReturnsExitCodeAndStderr(t *testing.T) {
	runner, git := newTestRunner(t)
	res, err := runner.Run(context.Background(), t.TempDir(), git, []string{"rev-parse", "HEAD"})
	if err == nil || res.ExitCode <= 0 || res.Stderr == "" {
		t.Fatalf("Run(git rev-parse HEAD) outside a repository = %+v, %v; want an error, a positive exit code and stderr", res, err)
	}
}

func TestCommandRunner_Run_CommandNotFound_ExitCodeMinusOne(t *testing.T) {
	runner, _ := newTestRunner(t)
	res, err := runner.Run(context.Background(), t.TempDir(), "gip-nonexistent-cmd-xyz", nil)
	if err == nil || res.ExitCode != -1 {
		t.Fatalf("Run(missing command) = %+v, %v; want an error and exit code -1", res, err)
	}
}

func TestCommandRunner_Run_OptionLikeCommand_Rejected(t *testing.T) {
	runner, _ := newTestRunner(t)
	res, err := runner.Run(context.Background(), t.TempDir(), "--malicious", nil)
	if err == nil || res.ExitCode != -1 {
		t.Fatalf("Run(--malicious) = %+v, %v; want an error before anything runs", res, err)
	}
}

func TestCommandRunner_Run_CancelledContext_NotStarted(t *testing.T) {
	runner, git := newTestRunner(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := runner.Run(ctx, t.TempDir(), git, []string{"--version"})
	if !errors.Is(err, context.Canceled) || res.ExitCode != -1 || res.Stdout != "" {
		t.Fatalf("Run with a cancelled context = %+v, %v; want context.Canceled and exit code -1", res, err)
	}
}
