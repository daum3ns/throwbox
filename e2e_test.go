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

// testToken looks like a login, but is not valid.
const testToken = "sk-ant-oat01-this_is-only_a-test-token"

// env is a separate home for boxes, with stand-ins for the keychain and for
// notifications. The tests use only the program itself, like a user would.
// They need the internet, but no login.
type env struct {
	t           *testing.T
	home, notes string
	name, id    string // of the box
	variables   []string
}

func newEnv(t *testing.T, name, id string) *env {
	t.Parallel()
	dir := t.TempDir()
	// The name is unique, because all boxes on a PC share one libvirt.
	e := &env{t: t, home: filepath.Join(dir, "home"), notes: filepath.Join(dir, "notes"),
		name: fmt.Sprintf("%s %d", name, os.Getpid()), id: fmt.Sprintf("%s-%d", id, os.Getpid())}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for program, script := range map[string]string{
		"secret-tool": "echo " + testToken,
		"notify-send": "shift 3; echo \"$1 | $2\" >> " + e.notes,
	} {
		if err := os.WriteFile(filepath.Join(bin, program), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.variables = append(os.Environ(), "THROWBOX_HOME="+e.home, "PATH="+bin+":"+os.Getenv("PATH"))
	t.Cleanup(func() { e.run("delete", e.name, "--yes", "--drop-outbox") })
	return e
}

func (e *env) run(args ...string) (string, error) {
	// A limit for each command, so a hanging test still cleans up.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "./throwbox", args...)
	cmd.Env = e.variables
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (e *env) must(args ...string) string {
	e.t.Helper()
	out, err := e.run(args...)
	if err != nil {
		e.t.Fatalf("throwbox %q: %v\n%s", args, err, out)
	}
	return out
}

func (e *env) inside(command string) string {
	e.t.Helper()
	return e.must("shell", e.name, command)
}

func (e *env) folder(path ...string) string {
	return filepath.Join(append([]string{e.home, e.id}, path...)...)
}

// standIn replaces Claude Code in the box with a script.
func (e *env) standIn(script string) {
	e.t.Helper()
	if err := os.WriteFile(e.folder("inbox", "claude"), []byte("#!/bin/bash\n"+script+"\n"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.inside("sudo install -m 755 inbox/claude /usr/local/bin/claude")
	os.Remove(e.folder("inbox", "claude"))
}

// attach opens Claude in a terminal until this file appears in the outbox, and
// then closes the terminal like a window. It returns what the file says.
func (e *env) attach(file string) string {
	e.t.Helper()
	os.Remove(e.folder("outbox", file))
	terminal := exec.Command("script", "-qec", "./throwbox attach '"+e.name+"'", "/dev/null")
	terminal.Env = e.variables
	if err := terminal.Start(); err != nil {
		e.t.Fatal(err)
	}
	defer func() {
		terminal.Process.Kill()
		terminal.Wait()
	}()
	for range 60 {
		if data, _ := os.ReadFile(e.folder("outbox", file)); len(data) > 0 {
			return strings.TrimSpace(string(data))
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.t.Error("Claude did not start")
	return ""
}

// noted waits for a notification.
func (e *env) noted(want string) {
	e.t.Helper()
	for range 80 {
		if data, _ := os.ReadFile(e.notes); strings.Contains(string(data), want) {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	data, _ := os.ReadFile(e.notes)
	e.t.Errorf("no notification %q, only: %s", want, data)
}

// TestE2ELimit lets a stand-in for Claude use up the daily limit.
func TestE2ELimit(t *testing.T) {
	e := newEnv(t, "limit box", "limit-box")
	e.must("new", e.name, "--ram", "1", "--cpus", "1", "--limit", "1000")
	e.standIn(`log=~/.claude/projects/-home-claude-work/1.jsonl
mkdir -p "$(dirname "$log")"
say() {
    echo "{\"type\":\"assistant\",\"timestamp\":\"$(date -u +%FT%T)\",\"message\":{\"id\":\"$1\",\"stop_reason\":\"$2\",\"usage\":{\"output_tokens\":$3}}}" >> "$log"
}
say m1 tool_use 900
echo "started $*" > ~/outbox/started
while IFS= read -r line; do
    case $line in
    more) say m2 tool_use 200 ;;
    *"Save your work now"*) echo saved > ~/outbox/summary.md; say m3 end_turn 50 ;;
    esac
done`)
	e.attach("started")
	e.noted("80% of the daily limit | 900 of 1k tokens")
	e.inside("tmux send-keys -t claude more Enter")
	e.noted("daily limit reached")
	e.noted("stopped at the daily limit | 1k of 1k tokens")
	if got, _ := os.ReadFile(e.folder("outbox", "summary.md")); string(got) != "saved\n" {
		t.Errorf("Claude could not save its work: %q", got)
	}
	if out := e.must("list"); !strings.Contains(out, "limit reached") {
		t.Errorf("list: %s", out)
	}
	if out := e.must("usage"); !strings.Contains(out, "115% used") {
		t.Errorf("usage: %s", out)
	}
	if out, err := e.run("start", e.name); err == nil || !strings.Contains(out, "raise it") {
		t.Errorf("started at the limit: %v %s", err, out)
	}
	if out := e.must("limit", e.name, "off"); !strings.Contains(out, "no daily limit") {
		t.Errorf("limit: %s", out)
	}
	// Claude was interrupted by the limit, so it goes on by itself.
	os.Remove(e.folder("outbox", "started"))
	if out := e.must("start", e.name); !strings.Contains(out, "Claude is working") {
		t.Errorf("start: %s", out)
	}
	time.Sleep(time.Second)
	if got, _ := os.ReadFile(e.folder("outbox", "started")); !strings.HasSuffix(strings.TrimSpace(string(got)), "--continue -- The box was restarted. Continue where you left off.") {
		t.Errorf("Claude started with %q", got)
	}
}

// TestE2E takes a real box through its whole life.
func TestE2E(t *testing.T) {
	e := newEnv(t, "Übungs box", "uebungs-box")
	home, name, id, folder := e.home, e.name, e.id, e.folder
	tbox, must, inside, noted := e.run, e.must, e.inside, e.noted

	idea := filepath.Join(t.TempDir(), "idea.md")
	if err := os.WriteFile(idea, []byte("a game"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Somebody opens Claude while the box is still starting, like the page does.
	// The start instructions must not get lost.
	go func() {
		for range 300 {
			if out, _ := tbox("list"); strings.Contains(out, "running") {
				early := exec.Command("script", "-qec", "./throwbox attach '"+name+"'", "/dev/null")
				early.Env = e.variables
				if early.Start() == nil {
					time.AfterFunc(20*time.Second, func() { early.Process.Kill() })
					early.Wait()
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	must("new", name, "--put", idea, "--ram", "2", "--cpus", "2", "--start", "Say \"hi\" for $5", "--win", "It's done")
	if out := must("list"); !strings.Contains(out, "running") {
		t.Errorf("list: %s", out)
	}
	for command, want := range map[string]string{
		"id -un":                         "claude",
		"cat inbox/idea.md":              "a game",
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
	noted(name + ": Claude stopped with an error")
	if got := inside(`grep -h '"type":"user"' .claude/projects/-home-claude-work/*.jsonl | head -1 | grep -c 'Say .*hi'`); got != "1" {
		t.Error("Claude did not begin with its instructions")
	}
	if out := must("list"); !strings.Contains(out, "[ ] It's done") {
		t.Errorf("list: %s", out)
	}
	inside(`echo '{"type":"attachment","attachment":{"type":"goal_status","met":true,"condition":"Say \"hi\" for $5\n\nDone when: It'\''s done"}}' >> $(ls .claude/projects/-home-claude-work/*.jsonl)`)
	noted("win condition met | It")
	if out := must("list"); !strings.Contains(out, "[x] It's done") {
		t.Errorf("list: %s", out)
	}
	inside("tmux kill-server; rm -r .claude/projects")

	// A terminal opens at once.
	start := time.Now()
	terminal := exec.Command("script", "-qec", "./throwbox shell '"+name+"'", "/dev/null")
	terminal.Env, terminal.Stdin = e.variables, strings.NewReader("exit\n")
	if err := terminal.Run(); err != nil || time.Since(start) > 3*time.Second {
		t.Errorf("a terminal took %v, %v", time.Since(start), err)
	}

	// Claude gets the token and its instructions, and keeps working after the
	// terminal is closed. A small program plays Claude, and another one the
	// keychain, so this needs no login.
	e.standIn(`echo "$CLAUDE_CODE_OAUTH_TOKEN $PWD $*" > ~/outbox/claude; exec sleep 600`)
	want := testToken + " /home/claude/work --dangerously-skip-permissions --append-system-prompt-file /run/throwbox/prompt.md"
	if got := e.attach("claude"); got != want {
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
	if got := e.attach("claude"); !strings.HasSuffix(got, " --continue") {
		t.Errorf("Claude does not continue its conversation: %q", got)
	}
	shared()
	if got := inside("curl -s -o /dev/null -m 8 -w '%{http_code}' https://example.com || true"); got != "200" {
		t.Errorf("no internet after a restart: %s", got)
	}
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
