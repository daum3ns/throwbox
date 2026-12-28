package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	t.Setenv("THROWBOX_HOME", home)
	outbox := filepath.Join(home, "demo", "outbox")
	if err := os.MkdirAll(outbox, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(outbox, "result"):         "x",
		filepath.Join(home, "demo", "box.json"): `{"name":"Demo","id":"demo","cpus":1,"ram_gb":1,"cid":5000}`,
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
		{"stop demo", 1, "not running"},
		{"attach demo", 1, "not running"},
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
	for args, want := range map[string]string{"list": "stopped", "list --json": `"running": false`} {
		var out bytes.Buffer
		if code := run(strings.Fields(args), nil, &out, &out); code != 0 || !strings.Contains(out.String(), want) {
			t.Errorf("%s: code %d, output %q", args, code, out.String())
		}
	}
}
