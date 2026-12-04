//	Copyright (c) 2026 Bubbles
//	Licensed under The MIT License (MIT). Full text at:
//		https://mit-license.org/
//	SPDX-License-Identifier: MIT

// Package gittest runs git in tests away from the machine's own git setup, so
// a test passes the same on a laptop with commit signing on as on a bare CI
// runner with no identity. It keeps out the global and system config, the
// global ignore and attributes files, the system attributes file, a
// GIT_TEMPLATE_DIR's hooks, and the env vars that send git to another repo or
// config file. HOME and XDG_CONFIG_HOME stay as they are, for the code under
// test.
package gittest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// These point git at another repo, other config, or hooks for git init to copy,
// when a test runs under a hook, another git command, or someone's shell.
var cleared = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_TEMPLATE_DIR", "GIT_SSH_COMMAND",
}

// Isolate makes every git the test runs, its own and the code's under test,
// read no config, ignore, or attributes file but the repo's, and commit as Ada. It skips the test when
// there's no git, since nothing after it could run. The environment comes back
// when the test ends. Like t.Setenv, it can't be used in a parallel test.
// Call it once per test, not in a loop, since its Setenv cleanups pile up
// until the test ends.
func Isolate(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, name := range cleared {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, kv := range [...][2]string{
		{"GIT_CONFIG_GLOBAL", os.DevNull},
		{"GIT_CONFIG_SYSTEM", os.DevNull},
		{"GIT_CONFIG_NOSYSTEM", "1"},
		{"GIT_ATTR_NOSYSTEM", "1"},
		// The global ignore and attributes files are found through HOME or
		// XDG_CONFIG_HOME, which the code under test may need, so git is told
		// to read none instead. The code under test can still add its own
		// entries after these.
		{"GIT_CONFIG_COUNT", "2"},
		{"GIT_CONFIG_KEY_0", "core.excludesFile"},
		{"GIT_CONFIG_VALUE_0", os.DevNull},
		{"GIT_CONFIG_KEY_1", "core.attributesFile"},
		{"GIT_CONFIG_VALUE_1", os.DevNull},
		{"GIT_AUTHOR_NAME", "Ada"},
		{"GIT_AUTHOR_EMAIL", "ada@example.test"},
		{"GIT_COMMITTER_NAME", "Ada"},
		{"GIT_COMMITTER_EMAIL", "ada@example.test"},
	} {
		t.Setenv(kv[0], kv[1])
	}
}

// Git runs git in dir, or in the working folder when dir is "", and returns
// what it printed. A failure ends the test and shows both outputs.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...) // #nosec G204 -- git, with the test's own arguments
	cmd.Dir = dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		where := "" // the working folder, which the test already knows
		if dir != "" {
			where = " in " + dir
		}
		t.Fatalf("git %q%s: %v\n%s%s", args, where, err, out.Bytes(), errOut.Bytes())
	}
	return out.String()
}

// Repo isolates the test, then makes a bare origin with one empty commit on
// main and a clone of it, both in a temp folder. It returns both paths.
func Repo(t testing.TB) (origin, clone string) {
	t.Helper()
	Isolate(t)
	root := t.TempDir()
	origin, clone = filepath.Join(root, "origin.git"), filepath.Join(root, "clone")
	Git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	Git(t, root, "clone", "-q", origin, clone)
	Git(t, clone, "commit", "-q", "--allow-empty", "-m", "first")
	Git(t, clone, "push", "-q", "-u", "origin", "main")
	return origin, clone
}
