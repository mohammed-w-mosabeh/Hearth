// Package gittest makes Git repositories for tests. It stands here because
// only internal/safeexec may start programs (SECURITY S7).
package gittest

import (
	"os/exec"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.CommandContext(t.Context(), "/usr/bin/git", args...) // #nosec G204 -- a test's own arguments
	c.Dir = dir
	c.Env = []string{"HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.org", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.org"}
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %q: %v: %s", args, err, out)
	}
}

// Init makes dir a repository. The test is skipped without Git.
func Init(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("/usr/bin/git"); err != nil {
		t.Skip("git is not installed")
	}
	git(t, dir, "init", "-q", "-b", "main")
}

// Commit adds everything and commits it.
func Commit(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "x")
}

// Config sets a setting of the repository.
func Config(t *testing.T, dir, name, value string) {
	t.Helper()
	git(t, dir, "config", name, value)
}
