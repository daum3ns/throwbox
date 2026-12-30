package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain makes sure that no test opens the user's browser or another window.
func TestMain(m *testing.M) {
	bin, err := os.MkdirTemp("", "throwbox-test")
	if err != nil {
		panic(err)
	}
	for _, program := range []string{"xdg-open", "notify-send"} {
		if err := os.WriteFile(filepath.Join(bin, program), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			panic(err)
		}
	}
	os.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	os.Unsetenv("DISPLAY")
	os.Unsetenv("WAYLAND_DISPLAY")
	code := m.Run()
	os.RemoveAll(bin)
	os.Exit(code)
}

func TestNoBrowserInTests(t *testing.T) {
	t.Setenv("DISPLAY", ":0")
	var out bytes.Buffer
	if code := run(nil, strings.NewReader(""), &out, &out); code != 1 || !strings.Contains(out.String(), "test program") {
		t.Errorf("code %d: %s", code, out.String())
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"no arguments", nil, 0, "Usage:", ""},
		{"version", []string{"--version"}, 0, "throwbox dev", ""},
		{"help", []string{"--help"}, 0, "Usage:", ""},
		{"unknown command", []string{"nope"}, 2, "", `unknown command "nope"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, strings.NewReader(""), &stdout, &stderr); code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
			check(t, "stdout", stdout.String(), tt.stdout)
			check(t, "stderr", stderr.String(), tt.stderr)
		})
	}
}

// check wants got to contain want, or to be empty if want is empty.
func check(t *testing.T, name, got, want string) {
	t.Helper()
	if want == "" && got != "" || !strings.Contains(got, want) {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

// makeBox writes a stopped box with one file in its outbox.
func makeBox(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	bin := t.TempDir() // a libvirt without any VMs
	if err := os.WriteFile(filepath.Join(bin, "virsh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "secret-tool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("THROWBOX_HOME", home)
	outbox := filepath.Join(home, "demo", "outbox")
	if err := os.MkdirAll(outbox, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(outbox, "result"):         "x",
		filepath.Join(home, "demo", "box.json"): `{"name":"Demo","id":"demo","cpus":1,"ram_gb":1,"cid":5000,"instructions":"Read it\nBuild it","win":"All pass","uuid":"u","ports":[443]}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestDelete(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		answers    string
		code       int
		gone, kept bool
	}{
		{"yes to both", nil, "y\ny\n", 0, true, true},
		{"enter keeps the outbox", nil, "\ny\n", 0, true, true},
		{"do not keep", nil, "n\nyes\n", 0, true, false},
		{"enter does not delete", nil, "n\n\n", 0, false, false},
		{"no answer at all", nil, "", 0, false, false},
		{"flags keep", []string{"--yes", "--keep-outbox"}, "", 0, true, true},
		{"flags drop", []string{"--yes", "--drop-outbox"}, "", 0, true, false},
		{"yes alone is not enough", []string{"--yes"}, "", 2, false, false},
		{"both flags", []string{"--keep-outbox", "--drop-outbox"}, "y\n", 2, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := makeBox(t)
			var out bytes.Buffer
			code := run(append([]string{"delete", "demo"}, tt.args...), strings.NewReader(tt.answers), &out, &out)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d: %s", code, tt.code, out.String())
			}
			_, err := os.Stat(filepath.Join(home, "demo"))
			if gone := os.IsNotExist(err); gone != tt.gone {
				t.Errorf("gone = %v, want %v: %s", gone, tt.gone, out.String())
			}
			found, _ := filepath.Glob(filepath.Join(home, "_kept", "demo-*", "result"))
			if kept := len(found) == 1; kept != tt.kept {
				t.Errorf("kept = %v, want %v: %s", kept, tt.kept, out.String())
			}
		})
	}
}

func TestCommandMistakes(t *testing.T) {
	makeBox(t)
	for _, tt := range []struct {
		args string
		code int
		want string
	}{
		{"new", 2, "name of the box is missing"},
		{"new my fun", 2, "need quotes"},
		{"new x --cpu 3", 2, "not defined"},
		{"new x --win done", 1, "throwbox login"},
		{"new x --put /nowhere", 1, "no such file"},
		{"new x --put /tmp", 1, "not a file"},
		{"limit demo", 2, "use: limit"},
		{"limit --all", 2, "use: limit"},
		{"limit demo lots", 2, "looks like 500k"},
		{"limit nobody 5k", 1, "no box called"},
		{"new x --limit lots", 2, "looks like 500k"},
		{"port", 2, "say what to do"},
		{"port shut demo", 2, "unknown command"},
		{"port open demo", 2, "something is missing"},
		{"port open demo ssh", 2, "not a port"},
		{"port open demo 99999", 1, "from 1 to 65535"},
		{"port open demo 443", 1, "already open"},
		{"port close demo 22", 1, "not open"},
		{"stop demo", 1, "not running"},
		{"stop demo --all", 2, "not defined"},
		{"attach demo", 1, "not running"},
		{"attach demo ls", 2, "unexpected"},
		{"shell demo", 1, "not running"},
		{"login", 1, "no token was entered"},
		{"start nobody", 1, "no box called"},
	} {
		var out bytes.Buffer
		code := run(strings.Fields(tt.args), strings.NewReader(""), &out, &out)
		if code != tt.code || !strings.Contains(out.String(), tt.want) {
			t.Errorf("%s: code %d, output %q, want %d and %q", tt.args, code, out.String(), tt.code, tt.want)
		}
	}
}

func TestList(t *testing.T) {
	makeBox(t)
	for args, want := range map[string]string{"list": "stopped", "list --json": `"running": false`, "usage": "all boxes", "stop --all": "No box is running", "limit demo 500k": "at most 500k", "limit --all 2M": "at most 2M", "show demo": "Start instructions:\nRead it\nBuild it\n\nWin condition:\nAll pass\n", "port list demo": "443", "port open demo 22": "Port 22 is open", "port list demo --json": "443"} {
		var out bytes.Buffer
		if code := run(strings.Fields(args), nil, &out, &out); code != 0 || !strings.Contains(out.String(), want) {
			t.Errorf("%s: code %d, output %q", args, code, out.String())
		}
	}
}
