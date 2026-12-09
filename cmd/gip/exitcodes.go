package main

import (
	"fmt"
	"os"
	"strings"
)

// Exit statuses. Scripts and CI can tell "the repositories need attention"
// (1) from "gip was called or configured wrongly" (2).
const (
	exitOK      = 0
	exitFailure = 1 // at least one project failed (or is missing, with --strict)
	exitUsage   = 2 // configuration not found or invalid, bad flags or arguments
)

// usageErrorf is the error of a command that cannot start because of how it
// was called or configured: it exits with exitUsage.
func usageErrorf(template string, args ...interface{}) error {
	return exitError(exitUsage, fmt.Sprintf(template, args...))
}

// Skip reasons that classify a skipped project (see skipKindOf). The other
// reasons come from filters and mean "nothing to do".
const (
	reasonNotProjectDir = "not a git repository"
	reasonDirMissing    = "directory does not exist"
	reasonBranchMissing = "branch not found locally"
	reasonPullNever     = "pull_policy: never"
	reasonUncommitted   = "uncommitted changes, use --force"
	// reasonBaseMissing starts the reason of a project unmerged cannot
	// compare: its default branch (or the --into one) does not exist.
	reasonBaseMissing = "base branch not found"
)

// missingReason tells a local_path that does not exist (pull --all can clone
// it) from one that exists without being a git repository.
func missingReason(dir string) string {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return reasonDirMissing
	}
	return reasonNotProjectDir
}

// skipKind groups the reasons a project was skipped for.
type skipKind string

const (
	// skipMissing: the configured directory or branch does not exist. It
	// usually means a wrong configuration; --strict turns it into an error.
	skipMissing skipKind = "missing"
	// skipProtected: gip refused to touch the repository on purpose
	// (pull_policy: never, uncommitted changes without --force).
	skipProtected skipKind = "protected"
	// skipFiltered: nothing to do (clean, in sync, excluded by a filter).
	skipFiltered skipKind = "filtered"
)

var skipKinds = []skipKind{skipMissing, skipProtected, skipFiltered}

func skipKindOf(reason string) skipKind {
	switch {
	case reason == reasonNotProjectDir, reason == reasonDirMissing, reason == reasonBranchMissing,
		strings.HasPrefix(reason, reasonBaseMissing):
		return skipMissing
	case reason == reasonPullNever, reason == reasonUncommitted:
		return skipProtected
	default:
		return skipFiltered
	}
}

// strictResult turns a missing project into an error when --strict is set:
// in CI a wrong path must fail the run instead of passing as "skipped".
func strictResult(r opResult) opResult {
	if strictMode && r.status == opSkipped && skipKindOf(r.reason) == skipMissing {
		r.status = opError
		r.err = fmt.Errorf("%s (--strict)", r.reason)
	}
	return r
}
