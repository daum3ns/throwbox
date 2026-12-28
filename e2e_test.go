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

	must("new", name, "--ram", "2", "--cpus", "2")
	if out := must("list"); !strings.Contains(out, "running") {
		t.Errorf("list: %s", out)
	}
	inside := func(command string) string { t.Helper(); return must("attach", name, command) }
	for command, want := range map[string]string{
		"id -un":                         "claude",
		"sudo id -un":                    "root",
		"hostname":                       id,
		"nproc":                          "2",
		"git config user.name":           "claude",
		"systemctl --failed --no-legend": "",
		"claude --version >/dev/null && echo works": "works",
		"ls -A ~/.ssh": "authorized_keys",
		"pgrep -u claude -t tty1 -x bash | wc -l": "1", // the screen in virt-manager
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

	// Port 443 is open, everything else is closed.
	for options, want := range map[string]string{
		"https://example.com":    "200",
		"http://example.com":     "000",
		"-6 https://example.com": "000",
	} {
		if got := inside("curl -s -o /dev/null -m 8 -w '%{http_code}' " + options + " || true"); got != want {
			t.Errorf("curl %s = %s, want %s", options, got, want)
		}
	}
	github := func() string {
		t.Helper()
		return inside("timeout 5 bash -c 'exec 3<>/dev/tcp/github.com/22; head -c 7 <&3' 2>/dev/null || true")
	}
	if got := github(); got != "" {
		t.Errorf("port 22 is open: %q", got)
	}
	must("port", "open", name, "22")
	for try := 1; github() != "SSH-2.0"; try++ {
		if try == 3 { // one try can fail on a bad connection
			t.Error("port 22 is still closed")
			break
		}
	}
	must("port", "close", name, "22")
	if got := github(); got != "" {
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
		inside("sudo curl -s -m 3 http://" + net.JoinHostPort(address, port) + " || true")
	}
	if len(reached) > 0 {
		t.Errorf("the box reached this PC from %s", <-reached)
	}
	for _, address := range addresses { // otherwise the check above proves nothing
		if _, err := http.Get("http://" + net.JoinHostPort(address, port)); err != nil {
			t.Errorf("the test server does not work: %v", err)
		}
	}

	// Files and ports survive a restart.
	inside("echo still here > note && sync")
	must("stop", name)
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
