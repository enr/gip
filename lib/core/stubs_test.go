package core

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/enr/clui"
)

// mockGitWrapper records every git request and answers from results, in
// order, then from result; with neither it answers an empty success.
type mockGitWrapper struct {
	requests []runcmdWrapperRequest
	results  []runcmdResult // returned in order, one per exec call; falls back to result
	result   runcmdResult   // returned when results is exhausted; nil means empty success
}

func (m *mockGitWrapper) exec(r runcmdWrapperRequest) runcmdResult {
	m.requests = append(m.requests, r)
	if len(m.results) > 0 {
		res := m.results[0]
		m.results = m.results[1:]
		return res
	}
	if m.result != nil {
		return m.result
	}
	return &runcmdStubResult{success: true}
}

// testOutput is what a GitCommands under test printed.
type testOutput struct {
	stdout, stderr bytes.Buffer
}

// newTestGit returns GitCommands running on the mock, with its output in
// memory (no color) instead of the test log.
func newTestGit(t *testing.T, m *mockGitWrapper) (*GitCommands, *testOutput) {
	t.Helper()
	out := &testOutput{}
	ui := clui.DefaultClui()
	ui.Color = false
	ui.StdWriter, ui.ErrorWriter = &out.stdout, &out.stderr
	return &GitCommands{ui: ui, executor: m}, out
}

// failure is a failed git run with the given exit status and stderr.
func failure(exitStatus int, stderr string) *runcmdStubResult {
	return &runcmdStubResult{success: false, exitStatus: exitStatus, stderr: stderr, err: fmt.Errorf("exit status %d", exitStatus)}
}

// success is a successful git run printing stdout.
func success(stdout string) *runcmdStubResult {
	return &runcmdStubResult{success: true, stdout: stdout}
}

type runcmdStubResult struct {
	success    bool
	stdout     string
	stderr     string
	err        error
	exitStatus int
	stdoutBuf  *bytes.Buffer
	stderrBuf  *bytes.Buffer
}

func (r *runcmdStubResult) Success() bool {
	return r.success
}
func (r *runcmdStubResult) Stderr() *bytes.Buffer {
	if r.stderrBuf == nil {
		r.stderrBuf = bytes.NewBufferString(r.stderr)
	}
	return r.stderrBuf
}

// Stdout returns the underlying buffer with the contents of the output stream.
func (r *runcmdStubResult) Stdout() *bytes.Buffer {
	if r.stdoutBuf == nil {
		r.stdoutBuf = bytes.NewBufferString(r.stdout)
	}
	return r.stdoutBuf
}

func (r *runcmdStubResult) Error() error {
	return r.err
}
func (r *runcmdStubResult) ExitStatus() int {
	return r.exitStatus
}
