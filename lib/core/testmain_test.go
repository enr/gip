package core

import (
	"fmt"
	"os"
	"testing"
)

// TestMain keeps the developer's git configuration (signing, hooks,
// insteadOf, core.sshCommand) out of the tests that run the real git.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "gip-core-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"HOME":                home,
		"USERPROFILE":         home,
		"GIT_AUTHOR_NAME":     "gip test",
		"GIT_AUTHOR_EMAIL":    "gip@example.com",
		"GIT_COMMITTER_NAME":  "gip test",
		"GIT_COMMITTER_EMAIL": "gip@example.com",
	} {
		_ = os.Setenv(k, v)
	}
	for _, k := range []string{"GIT_SSH", "GIT_SSH_COMMAND", "GIT_DIR", "GIT_WORK_TREE"} {
		_ = os.Unsetenv(k)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
