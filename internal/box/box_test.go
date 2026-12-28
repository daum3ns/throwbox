package box

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// setup gives the test its own home and replaces all outside programs.
func setup(t *testing.T) {
	t.Helper()
	home, data, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("THROWBOX_HOME", home)
	t.Setenv("THROWBOX_DATA", data)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	write(t, filepath.Join(data, "base.qcow2"), "base", 0o600)
	write(t, filepath.Join(bin, "ssh"), "#!/bin/sh\nexit 255\n", 0o755)
	write(t, filepath.Join(bin, "ssh-keygen"), "#!/bin/sh\nfor f; do :; done; echo secret > \"$f\"; echo public > \"$f.pub\"\n", 0o755)
	write(t, filepath.Join(bin, "xorriso"), "#!/bin/sh\nfor d; do :; done; cat \"$d/user-data\" \"$d/meta-data\" > \"${d%/*}/seed.iso\"\n", 0o755)
	write(t, filepath.Join(bin, "qemu-img"), "#!/bin/sh\nfor f; do :; done; echo \"$@\" > \"$f\"\n", 0o755)
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func create(t *testing.T, name string) *Box {
	t.Helper()
	b, err := Create(name, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestMakeID(t *testing.T) {
	for name, want := range map[string]string{
		"my fun project":        "my-fun-project",
		"  API  Server! ":       "api-server",
		"Übung für Größe 2":     "uebung-fuer-groesse-2",
		"../../etc/passwd":      "etc-passwd",
		"_kept":                 "kept",
		"..":                    "",
		"":                      "",
		"bad\x1b[2Jname":        "",
		strings.Repeat("a", 41): "",
	} {
		got, err := makeID(name)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("makeID(%q) = %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestCreateFindList(t *testing.T) {
	setup(t)
	b := create(t, "my fun project")
	for _, name := range []string{"inbox", "outbox", "disk.qcow2", "seed.iso", "key", "box.json"} {
		if !exists(b.path(name)) {
			t.Errorf("%s is missing", name)
		}
	}
	if seed, _ := os.ReadFile(b.path("seed.iso")); !strings.Contains(string(seed), "public") || strings.Contains(string(seed), "secret") {
		t.Errorf("the seed must hold the public key and not the private one: %s", seed)
	}
	if b.Running() {
		t.Error("a new box is not running")
	}
	for _, name := range []string{"my fun project", "my-fun-project", "My Fun Project"} {
		if found, err := Find(name); err != nil || found.CID != b.CID {
			t.Errorf("Find(%q) = %v, %v", name, found, err)
		}
	}
	if _, err := Find("other"); err == nil {
		t.Error("found a box that does not exist")
	}
	if boxes, err := List(); err != nil || len(boxes) != 1 {
		t.Errorf("List() = %v, %v", boxes, err)
	}
}

func TestCreateRefuses(t *testing.T) {
	setup(t)
	b := create(t, "one")
	if _, err := Create("ONE", 1, 1); err == nil {
		t.Error("created the same box twice")
	}
	if !exists(b.path("box.json")) {
		t.Error("the second attempt damaged the first box")
	}
	if _, err := Create("cpus", 100000, 1); err == nil {
		t.Error("accepted too many CPUs")
	}
	if _, err := Create("ram", 1, 0); err == nil {
		t.Error("accepted no RAM")
	}
	t.Setenv("THROWBOX_DATA", t.TempDir())
	if _, err := Create("no image", 1, 1); err == nil || !strings.Contains(err.Error(), "make image") {
		t.Errorf("err = %v, want a hint to build the image", err)
	}
}

func TestFailedCreateLeavesNothing(t *testing.T) {
	setup(t)
	bin, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	write(t, filepath.Join(bin, "qemu-img"), "#!/bin/sh\necho disk full; exit 1\n", 0o755)
	if _, err := Create("broken", 1, 1); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("err = %v", err)
	}
	if exists(filepath.Join(Home(), "broken")) {
		t.Error("the broken box was left behind")
	}
}

func TestDelete(t *testing.T) {
	setup(t)
	other := create(t, "other")

	gone := create(t, "gone")
	write(t, gone.path("outbox/result"), "x", 0o600)
	if kept, err := gone.Delete(false); err != nil || kept != "" {
		t.Errorf("Delete = %q, %v", kept, err)
	}
	if exists(gone.dir) || exists(filepath.Join(Home(), "_kept")) {
		t.Error("something was left behind")
	}

	saved := create(t, "saved")
	write(t, saved.path("outbox/result"), "x", 0o600)
	kept, err := saved.Delete(true)
	if err != nil || !exists(filepath.Join(kept, "result")) {
		t.Errorf("Delete = %q, %v, the outbox is lost", kept, err)
	}
	if exists(saved.dir) {
		t.Error("the box is still there")
	}
	// _kept is not a box, and other boxes are untouched.
	if boxes, err := List(); err != nil || len(boxes) != 1 || boxes[0].ID != other.ID {
		t.Errorf("List() = %v, %v", boxes, err)
	}
}

func TestLock(t *testing.T) {
	setup(t)
	b := create(t, "busy")
	unlock, err := b.lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Delete(false); err == nil || !exists(b.dir) {
		t.Errorf("deleted a busy box, err = %v", err)
	}
	unlock()
	if _, err := b.Delete(false); err != nil {
		t.Error(err)
	}
}

func TestVMIsIsolated(t *testing.T) {
	setup(t)
	args := create(t, "vm").qemuArgs()
	nic := slices.Index(args, "-nic")
	if nic < 0 || args[nic+1] != "none" || slices.Contains(args, "-netdev") {
		t.Errorf("the VM must not have a network card: %v", args)
	}
	if !slices.Contains(args, "-sandbox") {
		t.Error("QEMU must run in its sandbox")
	}
}

func TestSSHKeepsYourKeysOut(t *testing.T) {
	setup(t)
	args := strings.Join(create(t, "ssh").ssh().Args, " ")
	for _, want := range []string{"-F none", "IdentityAgent=none", "ForwardAgent=no", "ForwardX11=no", "IdentitiesOnly=yes"} {
		if !strings.Contains(args, want) {
			t.Errorf("%q is missing in %s", want, args)
		}
	}
}

func TestRunning(t *testing.T) {
	setup(t)
	bin, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	write(t, filepath.Join(bin, "qemu-system-x86_64"), "#!/bin/sh\necho no luck; exec sleep 0.3\n", 0o755)
	b := create(t, "short")
	exited, err := b.launch()
	if err != nil {
		t.Fatal(err)
	}
	if !b.Running() || !b.Running() {
		t.Error("the VM should be running")
	}
	<-exited
	if b.Running() {
		t.Error("the VM should be off")
	}
	if err := b.Start(); err == nil || !strings.Contains(err.Error(), "no luck") {
		t.Errorf("err = %v, want QEMU's own message", err)
	}
}
