//go:build e2e

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestE2E takes a real box through its whole life, using only the program
// itself, like a user would. It needs the internet.
func TestE2E(t *testing.T) {
	home := t.TempDir()
	t.Setenv("THROWBOX_HOME", home)
	tbox := func(args ...string) (string, error) {
		// A limit for each command, so a hanging test still cleans up.
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "./throwbox", args...)
		cmd.WaitDelay = time.Second
		out, err := cmd.CombinedOutput()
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
	// The name is unique, because all boxes on a PC share one libvirt.
	name := fmt.Sprintf("Übungs box %d", os.Getpid())
	id := fmt.Sprintf("uebungs-box-%d", os.Getpid())
	t.Cleanup(func() { tbox("delete", name, "--yes", "--drop-outbox") })

	// Stand-ins for the keychain and for notifications.
	const token = "sk-ant-oat01-this_is-only_a-test-token"
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "secret-tool"), []byte("#!/bin/sh\necho "+token+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(t.TempDir(), "notes")
	if err := os.WriteFile(filepath.Join(bin, "notify-send"), []byte("#!/bin/sh\nshift 3; echo \"$1 | $2\" >> "+notes+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	must("new", name, "--ram", "2", "--cpus", "2", "--start", "Say \"hi\" for $5", "--win", "It's done")
	if out := must("list"); !strings.Contains(out, "running") {
		t.Errorf("list: %s", out)
	}
	inside := func(command string) string { t.Helper(); return must("shell", name, command) }
	for command, want := range map[string]string{
		"id -un":                         "claude",
		"sudo id -un":                    "root",
		"hostname":                       id,
		"nproc":                          "2",
		"git config user.name":           "claude",
		"systemctl --failed --no-legend": "",
		"claude --version >/dev/null && echo works": "works",
		"ls":           "inbox\noutbox\nwork",
		"ls -A ~/.ssh": "authorized_keys",
		"pgrep -u claude -t tty1 -x bash | wc -l": "1", // the screen in virt-manager
	} {
		if got := inside(command); got != want {
			t.Errorf("%s = %q, want %q", command, got, want)
		}
	}
	if out, err := tbox("shell", name, "exit 7"); err == nil || err.(*exec.ExitError).ExitCode() != 7 {
		t.Errorf("exit code of a command is lost: %v %s", err, out)
	}
	if _, err := tbox("start", name); err == nil {
		t.Error("started a running box again")
	}

	// Port 443 is open, everything else is closed.
	for options, want := range map[string]string{
		"-m 8 https://example.com":    "200",
		"-m 2 http://example.com":     "000",
		"-m 2 -6 https://example.com": "000",
	} {
		if got := inside("curl -s -o /dev/null -w '%{http_code}' " + options + " || true"); got != want {
			t.Errorf("curl %s = %s, want %s", options, got, want)
		}
	}
	github := func(seconds int) string {
		t.Helper()
		return inside(fmt.Sprintf("timeout %d", seconds) + " bash -c 'exec 3<>/dev/tcp/github.com/22; head -c 7 <&3' 2>/dev/null || true")
	}
	if got := github(2); got != "" {
		t.Errorf("port 22 is open: %q", got)
	}
	must("port", "open", name, "22")
	for try := 1; github(5) != "SSH-2.0"; try++ {
		if try == 3 { // one try can fail on a bad connection
			t.Error("port 22 is still closed")
			break
		}
	}
	must("port", "close", name, "22")
	if got := github(2); got != "" {
		t.Errorf("port 22 is still open: %q", got)
	}

	// This PC stays out of reach, even for root and with the port open.
	listener, err := net.Listen("tcp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	reached := make(chan string, 10)
	server := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { reached <- r.RemoteAddr })}
	go server.Serve(listener)
	defer server.Close()
	port := fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
	must("port", "open", name, port)
	addresses := []string{lanAddress(t), "10.77.0.1"}
	for _, address := range addresses {
		inside("sudo curl -s -m 2 http://" + net.JoinHostPort(address, port) + " || true")
	}
	if len(reached) > 0 {
		t.Errorf("the box reached this PC from %s", <-reached)
	}
	for _, address := range addresses { // otherwise the check above proves nothing
		if _, err := http.Get("http://" + net.JoinHostPort(address, port)); err != nil {
			t.Errorf("the test server does not work: %v", err)
		}
	}

	// The inbox and outbox are shared live. The inbox is read-only, even for root
	// who tries to change that.
	folder := func(path ...string) string { return filepath.Join(append([]string{home, id}, path...)...) }
	shared := func() {
		t.Helper()
		if err := os.WriteFile(folder("inbox", "question"), []byte("ping"), 0o600); err != nil {
			t.Fatal(err)
		}
		inside("cat inbox/question > outbox/answer && sudo touch outbox/from-root")
		if got, err := os.ReadFile(folder("outbox", "answer")); string(got) != "ping" {
			t.Errorf("outbox: %q, %v", got, err)
		}
		if err := os.Remove(folder("outbox", "from-root")); err != nil {
			t.Errorf("a file from root in the box must belong to the user: %v", err)
		}
	}
	shared()
	inside("sudo mount -o remount,rw inbox; sudo sh -c 'echo changed > inbox/question; touch inbox/new; rm inbox/question' || true")
	if got, _ := os.ReadFile(folder("inbox", "question")); string(got) != "ping" {
		t.Errorf("the box changed the inbox: %q", got)
	}

	// The real Claude Code started by itself. The token is not valid, so it
	// reports an error, and the goal stays open. This costs nothing.
	noted := func(want string) {
		t.Helper()
		for range 80 {
			if data, _ := os.ReadFile(notes); strings.Contains(string(data), want) {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		data, _ := os.ReadFile(notes)
		t.Errorf("no notification %q, only: %s", want, data)
	}
	noted(name + ": Claude stopped with an error")
	if out := must("list"); !strings.Contains(out, "[ ] It's done") {
		t.Errorf("list: %s", out)
	}
	inside(`echo '{"type":"attachment","attachment":{"type":"goal_status","met":true,"condition":"Say \"hi\" for $5\n\nDone when: It'\''s done"}}' >> $(ls .claude/projects/-home-claude-work/*.jsonl)`)
	noted("win condition met | It")
	if out := must("list"); !strings.Contains(out, "[x] It's done") {
		t.Errorf("list: %s", out)
	}
	inside("tmux kill-server; rm -r .claude/projects")

	// Claude gets the token and its instructions, and keeps working after the
	// terminal is closed. A small program plays Claude, and another one the
	// keychain, so this needs no login.
	inside(`printf '%s\n' '#!/bin/bash' 'echo "$CLAUDE_CODE_OAUTH_TOKEN $PWD $*" > ~/outbox/claude; exec sleep 600' |
		sudo tee /usr/local/bin/claude > /dev/null; sudo chmod 755 /usr/local/bin/claude`)
	attach := func() string {
		t.Helper()
		os.Remove(folder("outbox", "claude"))
		terminal := exec.Command("script", "-qec", "./throwbox attach '"+name+"'", "/dev/null")
		if err := terminal.Start(); err != nil {
			t.Fatal(err)
		}
		for range 60 {
			if data, _ := os.ReadFile(folder("outbox", "claude")); len(data) > 0 {
				terminal.Process.Kill() // like closing the window
				terminal.Wait()
				return strings.TrimSpace(string(data))
			}
			time.Sleep(100 * time.Millisecond)
		}
		terminal.Process.Kill()
		terminal.Wait()
		t.Error("Claude did not start")
		return ""
	}
	want := token + " /home/claude/work --dangerously-skip-permissions --append-system-prompt-file /run/throwbox/prompt.md"
	if got := attach(); got != want {
		t.Errorf("Claude started with %q, want %q", got, want)
	}
	for command, want := range map[string]string{
		"tmux list-panes -t claude -F '#{pane_current_command}'": "sleep",
		"ps -eo args | grep -c '[o]at01' || true":                "0",
		"findmnt -no FSTYPE -T /run/throwbox/token":              "tmpfs",
		"stat -c '%a %U' /run/throwbox/token":                    "600 claude",
		"grep -c 'You are working in' /run/throwbox/prompt.md":   "1",
		// Only where the stand-in for Claude wrote it on purpose.
		"sync; sudo grep -rlFf /run/throwbox/token /home /etc /var /tmp 2>/dev/null": "/home/claude/outbox/claude",
	} {
		if got := inside(command); got != want {
			t.Errorf("%s = %q, want %q", command, got, want)
		}
	}

	// Files and ports survive a restart.
	inside("echo still here > note && sync")
	must("stop", name)
	if out := must("list"); !strings.Contains(out, "stopped") {
		t.Errorf("list: %s", out)
	}
	if out, err := tbox("shell", name, "true"); err == nil {
		t.Errorf("attached to a stopped box: %s", out)
	}
	must("start", name)
	if got := inside("ls /run/throwbox 2>&1 || true"); !strings.Contains(got, "No such file") {
		t.Errorf("the token survived a restart: %s", got)
	}
	inside("mkdir -p .claude/projects/-home-claude-work && touch .claude/projects/-home-claude-work/1.jsonl")
	if got := attach(); !strings.HasSuffix(got, " --continue") {
		t.Errorf("Claude does not continue its conversation: %q", got)
	}
	shared()
	if got := inside("cat note"); got != "still here" {
		t.Errorf("note = %q", got)
	}
	if got := must("port", "list", name); got != "443\n"+port {
		t.Errorf("ports = %q", got)
	}

	// Deleting a running box leaves only the kept outbox.
	if err := os.WriteFile(filepath.Join(home, id, "outbox", "result"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	must("delete", name, "--yes", "--keep-outbox")
	if left, _ := filepath.Glob(filepath.Join(home, "*")); len(left) != 1 || filepath.Base(left[0]) != "_kept" {
		t.Errorf("left behind: %v", left)
	}
	if kept, _ := filepath.Glob(filepath.Join(home, "_kept", id+"-*", "result")); len(kept) != 1 {
		t.Errorf("the outbox is lost: %v", kept)
	}
	time.Sleep(time.Second) // for the connections to the box to end
	if out, err := exec.Command("pgrep", "-af", home+"|throwbox watch "+name).Output(); err == nil {
		t.Errorf("still running: %s", out)
	}
	for _, list := range [][]string{{"list", "--all", "--name"}, {"nwfilter-list"}} {
		out, err := exec.Command("virsh", append([]string{"-q", "-c", "qemu:///system"}, list...)...).CombinedOutput()
		if err != nil || strings.Contains(string(out), id) {
			t.Errorf("left in libvirt: %v %s", err, out)
		}
	}
}

// lanAddress is this PC's address in the home network.
func lanAddress(t *testing.T) string {
	conn, err := net.Dial("udp4", "192.0.2.1:9") // sends nothing
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}
