// Package scripts tests the maintenance scripts.
package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func script(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("release.sh")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// repo returns a clone of a bare origin, on main, with one pushed commit, and an
// environment whose check tools do nothing.
func repo(t *testing.T) (dir string, run func(args ...string) (string, error)) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, "work")
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"make", "govulncheck", "gitleaks", "trufflehog"} {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\nexit ${FAIL_"+tool+":-0}\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	releaseSh := script(t)
	env := append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@invalid")
	run = func(args ...string) (string, error) {
		name := args[0]
		if name == "release" {
			name, args = "bash", append([]string{"", releaseSh}, args[1:]...)
		}
		cmd := exec.Command(name, args[1:]...)
		cmd.Env, cmd.Dir = env, dir
		if _, err := os.Stat(dir); err != nil {
			cmd.Dir = root
		}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(args ...string) {
		if out, err := run(args...); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	must("git", "init", "-q", "--bare", "-b", "main", "origin.git")
	must("git", "clone", "-q", "origin.git", "work")
	must("git", "commit", "-q", "--allow-empty", "-m", "one")
	must("git", "push", "-q", "origin", "main")
	return dir, run
}

// SPEC-002 AC5
func TestReleaseVersions(t *testing.T) {
	_, run := repo(t)
	for _, step := range []struct{ kind, rc, want string }{
		{"minor", "1", "v0.1.0-rc.1"},
		{"minor", "2", "v0.1.0-rc.2"},
		{"minor", "", "v0.1.0"},
		{"patch", "", "v0.1.1"},
		{"minor", "", "v0.2.0"},
		{"major", "", "v1.0.0"},
	} {
		out, err := run("env", "RC="+step.rc, "bash", script(t), step.kind)
		if err != nil {
			t.Fatalf("%v: %v: %s", step, err, out)
		}
		// the annotated tag reached origin
		out, err = run("git", "ls-remote", "origin", "refs/tags/"+step.want+"^{}")
		if err != nil || !strings.Contains(out, step.want) {
			t.Fatalf("%v: tag missing: %v %q", step, err, out)
		}
	}
}

// SPEC-002 AC5
func TestReleaseRefuses(t *testing.T) {
	dir, run := repo(t)
	refused := func(why string, args ...string) {
		t.Helper()
		if out, err := run(append([]string{"release"}, args...)...); err == nil {
			t.Errorf("%s accepted: %s", why, out)
		}
		if out, _ := run("git", "ls-remote", "--tags", "origin"); out != "" {
			t.Fatalf("%s: tag pushed: %s", why, out)
		}
	}
	refused("unknown kind", "huge")
	if err := os.WriteFile(filepath.Join(dir, "x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	refused("dirty tree", "patch")
	_, _ = run("git", "add", "x")
	_, _ = run("git", "commit", "-q", "-m", "two")
	refused("unpushed commit", "patch")
	_, _ = run("git", "checkout", "-q", "-b", "other")
	refused("other branch", "patch")
	_, _ = run("git", "checkout", "-q", "main")
	_, _ = run("git", "push", "-q", "origin", "main")
	if out, err := run("env", "RC=x", "bash", script(t), "patch"); err == nil {
		t.Errorf("bad candidate number accepted: %s", out)
	}
}

func TestReleaseStopsOnFailedCheck(t *testing.T) {
	for _, tool := range []string{"make", "govulncheck", "gitleaks", "trufflehog"} {
		t.Setenv("FAIL_"+tool, "1")
		_, run := repo(t)
		if out, err := run("release", "patch"); err == nil {
			t.Errorf("failing %s ignored: %s", tool, out)
		}
		if out, _ := run("git", "ls-remote", "--tags", "origin"); out != "" {
			t.Errorf("%s: tag pushed: %s", tool, out)
		}
		t.Setenv("FAIL_"+tool, "0")
	}
}
