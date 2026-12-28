//go:build e2e

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestE2E takes a real box through its whole life, using only the program
// itself, like a user would.
func TestE2E(t *testing.T) {
	home, err := os.MkdirTemp("", "tbox-e2e") // short, because socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("THROWBOX_HOME", home)
	tbox := func(args ...string) (string, error) {
		out, err := exec.Command("./throwbox", args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := tbox(args...)
		if err != nil {
			t.Fatalf("throwbox %q: %v\n%s", args, err, out)
		}
		return out
	}
	const name = "Übungs box"
	t.Cleanup(func() {
		tbox("delete", name, "--yes", "--drop-outbox")
		os.RemoveAll(home)
	})

	must("new", name, "--ram", "2", "--cpus", "2")
	if out := must("list"); !strings.Contains(out, "running") {
		t.Errorf("list: %s", out)
	}
	inside := func(command string) string { t.Helper(); return must("attach", name, command) }
	for command, want := range map[string]string{
		"id -un":                         "claude",
		"sudo id -un":                    "root",
		"hostname":                       "uebungs-box",
		"ls /sys/class/net":              "lo",
		"nproc":                          "2",
		"git config user.name":           "claude",
		"systemctl --failed --no-legend": "",
		"claude --version >/dev/null && echo works": "works",
		"ls -A ~/.ssh": "authorized_keys",
	} {
		if got := inside(command); got != want {
			t.Errorf("%s = %q, want %q", command, got, want)
		}
	}
	if out, err := tbox("attach", name, "exit 7"); err == nil || err.(*exec.ExitError).ExitCode() != 7 {
		t.Errorf("exit code of a command is lost: %v %s", err, out)
	}
	if _, err := tbox("start", name); err == nil {
		t.Error("started a running box again")
	}

	// Files survive a restart.
	inside("echo still here > note && sync")
	noProcess := func() {
		t.Helper()
		if exec.Command("pgrep", "-f", home).Run() == nil {
			t.Error("a process is still running")
		}
	}
	must("stop", name)
	noProcess()
	if out := must("list"); !strings.Contains(out, "stopped") {
		t.Errorf("list: %s", out)
	}
	if out, err := tbox("attach", name, "true"); err == nil {
		t.Errorf("attached to a stopped box: %s", out)
	}
	must("start", name)
	if got := inside("cat note"); got != "still here" {
		t.Errorf("note = %q", got)
	}

	// Deleting a running box leaves only the kept outbox.
	if err := os.WriteFile(filepath.Join(home, "uebungs-box/outbox/result"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	must("delete", name, "--yes", "--keep-outbox")
	if left, _ := filepath.Glob(filepath.Join(home, "*")); len(left) != 1 || filepath.Base(left[0]) != "_kept" {
		t.Errorf("left behind: %v", left)
	}
	if kept, _ := filepath.Glob(filepath.Join(home, "_kept/uebungs-box-*/result")); len(kept) != 1 {
		t.Errorf("the outbox is lost: %v", kept)
	}
	noProcess()
}
