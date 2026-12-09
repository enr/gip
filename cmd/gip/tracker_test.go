package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

// newTestTracker is a tracker writing its output to a buffer, without TTY
// features, and with the package globals reset for the test.
func newTestTracker(t *testing.T, total int) (*tracker, *bytes.Buffer) {
	t.Helper()
	withTestGlobals(t)
	var out bytes.Buffer
	tr := newTracker(total)
	tr.out, tr.tty, tr.colorTTY = &out, false, false
	return tr, &out
}

func TestTracker_Counts_ByStatus(t *testing.T) {
	tr, _ := newTestTracker(t, 4)
	tr.record(opResult{project: "a", status: opOK})
	tr.record(opResult{project: "b", status: opOK})
	tr.record(opResult{project: "c", status: opError, err: errors.New("boom")})
	tr.record(opResult{project: "d", status: opSkipped, reason: reasonPullNever})

	n := tr.counts()
	if n.ok != 2 || n.errors != 1 || n.skipped != 1 || n.skippedBy[skipProtected] != 1 {
		t.Errorf("counts = %+v, want ok 2, errors 1, skipped 1 (protected 1)", n)
	}
}

func TestTracker_Errors_OnlyFailedProjects(t *testing.T) {
	tr, _ := newTestTracker(t, 2)
	e1 := errors.New("timeout")
	tr.record(opResult{project: "x", status: opError, err: e1})
	tr.record(opResult{project: "y", status: opOK})

	m := tr.errors()
	if len(m) != 1 || m["x"] != e1 {
		t.Errorf("errors() = %v, want only x: %v", m, e1)
	}
}

func TestTracker_Record_ConcurrentCallsKeepEveryResult(t *testing.T) {
	const n = 200
	tr, _ := newTestTracker(t, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			status := opOK
			if i%4 == 0 {
				status = opError
			}
			tr.record(opResult{project: fmt.Sprintf("p%03d", i), status: status, err: errors.New("e")})
		}(i)
	}
	wg.Wait()
	if c := tr.counts(); len(tr.results) != n || c.ok != n*3/4 || c.errors != n/4 {
		t.Errorf("after %d concurrent records: %d results, counts %+v", n, len(tr.results), c)
	}
}

func TestProgressLine(t *testing.T) {
	cases := []struct {
		done, total int
		wantFilled  int
		wantCount   string
	}{
		{0, 10, 0, "0/10 (0%)"},
		{5, 10, 10, "5/10 (50%)"},
		{10, 10, 20, "10/10 (100%)"},
		{1, 4, 5, "1/4 (25%)"},
		{0, 0, 0, "0/0 (0%)"},    // nothing to do: no division by zero
		{3, 2, 20, "3/3 (100%)"}, // extra results (per-branch) never overflow the bar
	}
	for _, tc := range cases {
		line := progressLine(tc.done, tc.total, "proj")
		bar := line[strings.Index(line, "[")+1 : strings.Index(line, "]")]
		if n := len([]rune(bar)); n != progressBarWidth {
			t.Errorf("progressLine(%d, %d): bar has %d cells, want %d", tc.done, tc.total, n, progressBarWidth)
		}
		if got := strings.Count(bar, "█"); got != tc.wantFilled {
			t.Errorf("progressLine(%d, %d): %d filled cells, want %d (%q)", tc.done, tc.total, got, tc.wantFilled, line)
		}
		if !strings.HasSuffix(line, "] "+tc.wantCount+" — proj") {
			t.Errorf("progressLine(%d, %d) = %q, want it to end with %q", tc.done, tc.total, line, tc.wantCount+" — proj")
		}
	}
}

func TestIsTTY_NonTerminals_ReturnFalse(t *testing.T) {
	if isTTY(nil) {
		t.Error("isTTY(nil) = true, want false")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if isTTY(w) {
		t.Error("isTTY(pipe) = true, want false")
	}
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTTY(f) {
		t.Error("isTTY(regular file) = true, want false")
	}
}

// summaryTracker has one result of each kind: ok, failed, missing, filtered.
func summaryTracker(t *testing.T) (*tracker, *bytes.Buffer) {
	t.Helper()
	tr, out := newTestTracker(t, 4)
	tr.record(opResult{project: "ok", status: opOK})
	tr.record(opResult{project: "bad", status: opError, err: errors.New("exit status 1")})
	tr.record(opResult{project: "gone", status: opSkipped, reason: reasonDirMissing})
	tr.record(opResult{project: "clean", status: opSkipped, reason: "not dirty"})
	return tr, out
}

func TestPrintSummary_CountsAndSkipNotes(t *testing.T) {
	tr, out := summaryTracker(t)
	tr.printSummary(false, false)

	s := out.String()
	if !strings.Contains(s, "OK: 1   Errors: 1   Skipped: 2 (missing 1, filtered 1)   Duration:") {
		t.Errorf("want the summary line with the split skipped count:\n%s", s)
	}
	if !strings.Contains(s, "  missing: gone ("+reasonDirMissing+")") {
		t.Errorf("want a note for the missing project:\n%s", s)
	}
	for _, unwanted := range []string{"── Errors", "── Skipped", "DRY-RUN", "\x1b["} {
		if strings.Contains(s, unwanted) {
			t.Errorf("unexpected %q in the summary:\n%s", unwanted, s)
		}
	}
}

func TestPrintSummary_ErrorsLast_ListsOnlyFailedProjects(t *testing.T) {
	tr, out := summaryTracker(t)
	tr.printSummary(true, false)

	s := out.String()
	section := strings.Index(s, "── Errors")
	if section < 0 || !strings.Contains(s[section:], "[ERR] bad — exit status 1") {
		t.Fatalf("want an Errors section with bad:\n%s", s)
	}
	if strings.Contains(s[section:], "ok") || strings.Contains(s[section:], "gone") {
		t.Errorf("the Errors section must list only failed projects:\n%s", s)
	}
}

func TestPrintSummary_ShowSkipped_ReplacesNotesWithFullList(t *testing.T) {
	tr, out := summaryTracker(t)
	tr.printSummary(false, true)

	s := out.String()
	for _, want := range []string{"[SKIP] gone — " + reasonDirMissing, "[SKIP] clean — not dirty"} {
		if !strings.Contains(s, want) {
			t.Errorf("want %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "  missing:") {
		t.Errorf("skip notes printed with --show-skipped:\n%s", s)
	}
}

func TestPrintSummary_NoopAddsDryRunNote(t *testing.T) {
	tr, out := newTestTracker(t, 0)
	noopMode = true
	tr.printSummary(false, false)
	if !strings.Contains(out.String(), "DRY-RUN — no operations performed") {
		t.Errorf("want the dry-run note:\n%s", out)
	}
}

// checkEnvelopeSummary checks the counts of summaryTracker's projects.
func checkEnvelopeSummary(t *testing.T, s summaryJSON) {
	t.Helper()
	got := [6]int{s.Total, s.OK, s.Errors, s.Skipped, s.SkippedBy[skipMissing], s.SkippedBy[skipFiltered]}
	if got != [6]int{4, 1, 1, 2, 1, 1} {
		t.Errorf("summary = %+v", s)
	}
}

func TestPrintJSON_Envelope(t *testing.T) {
	tr, out := summaryTracker(t)
	tr.printJSON("status", nil)

	var env commandOutputJSON
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if env.SchemaVersion != jsonSchemaVersion || env.Command != "status" || env.Timestamp == "" {
		t.Errorf("envelope metadata = %d %q %q", env.SchemaVersion, env.Command, env.Timestamp)
	}
	var names []string
	for _, p := range env.Projects {
		names = append(names, p.Name)
	}
	if got := strings.Join(names, ","); got != "bad,clean,gone,ok" {
		t.Errorf("projects = %s, want sorted by name: bad,clean,gone,ok", got)
	}
	checkEnvelopeSummary(t, env.Summary)
	if env.Warnings == nil || len(env.Warnings) != 0 {
		t.Errorf(`warnings = %#v, want [] (never null)`, env.Warnings)
	}
	if !strings.Contains(out.String(), `"warnings": []`) {
		t.Errorf(`want "warnings": [] in the output:\n%s`, out)
	}
}
