package core

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/enr/clui"
)

// A git run stopped by its context fails with the context's cause, not with
// the bare error of the killed process.
func TestDefaultGitWrapper_CancelledContext_ReportsCause(t *testing.T) {
	g := newTestGitWrapper(t)
	g.ui = clui.DefaultClui()
	g.ui.StdWriter, g.ui.ErrorWriter = io.Discard, io.Discard
	cause := errors.New("timed out after 1s")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	r := g.exec(runcmdWrapperRequest{ctx: ctx, args: []string{"--version"}})
	if !errors.Is(r.Error(), cause) {
		t.Errorf("Error() = %v, want %v", r.Error(), cause)
	}
	if got := failureDetail(r); got != cause.Error() {
		t.Errorf("failureDetail = %q, want %q", got, cause.Error())
	}
}
