// Package image holds the scripts that build the base image.
// These tests run build.sh with fake tools: no download, no VM.
package image

import (
	"crypto/sha512"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const debian = "debian-13-genericcloud-amd64.qcow2"

// The fakes note in $CALLS that they ran.
var fakes = map[string]string{
	"curl": `while [ $# -gt 1 ]; do [ "$1" = -o ] && out=$2; shift; done
case $1 in
*/SHA512SUMS) echo "$FAKE_SUM  ` + debian + `" > "$out" ;;
*) echo download >> "$CALLS"; printf image > "$out" ;;
esac`,
	"qemu-img":           `[ "$1" = convert ] && cp "$4" "$5"; exit 0`,
	"xorriso":            `exit 0`,
	"qemu-system-x86_64": `echo vm >> "$CALLS"; echo "$FAKE_SERIAL"`,
}

type result struct {
	data, calls, output string
	err                 error
}

func build(t *testing.T, data, sum, serial string) result {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("build.sh refuses to run as root")
	}
	bin := t.TempDir()
	for name, body := range fakes {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	calls := filepath.Join(bin, "calls")
	cmd := exec.Command("./build.sh")
	cmd.Env = append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"),
		"THROWBOX_DATA="+data, "THROWBOX_KVM=/dev/null",
		"CALLS="+calls, "FAKE_SUM="+sum, "FAKE_SERIAL="+serial)
	out, err := cmd.CombinedOutput()
	called, _ := os.ReadFile(calls)
	return result{data, strings.Join(strings.Fields(string(called)), " "), string(out), err}
}

func goodSum() string { return fmt.Sprintf("%x", sha512.Sum512([]byte("image"))) }

func wantNoImage(t *testing.T, r result, message string) {
	t.Helper()
	if r.err == nil || !strings.Contains(r.output, message) {
		t.Errorf("err = %v, want failure with %q, output:\n%s", r.err, message, r.output)
	}
	if found, _ := filepath.Glob(filepath.Join(r.data, "base*")); len(found) > 0 {
		t.Errorf("image left behind: %v", found)
	}
	wantCleanedUp(t, r)
}

func wantCleanedUp(t *testing.T, r result) {
	t.Helper()
	if found, _ := filepath.Glob(filepath.Join(r.data, "build.??????")); len(found) > 0 {
		t.Errorf("work folder left behind: %v", found)
	}
}

func TestBuild(t *testing.T) {
	data := t.TempDir()
	r := build(t, data, goodSum(), "THROWBOX_BUILD_OK")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.output)
	}
	if r.calls != "download vm" {
		t.Errorf("calls = %q", r.calls)
	}
	if got, err := os.ReadFile(filepath.Join(data, "base.qcow2")); string(got) != "image" {
		t.Errorf("base.qcow2 = %q, %v", got, err)
	}
	wantCleanedUp(t, r)

	// A second build must not download Debian again.
	if r := build(t, data, goodSum(), "THROWBOX_BUILD_OK"); r.err != nil || r.calls != "vm" {
		t.Errorf("second build: err = %v, calls = %q", r.err, r.calls)
	}
}

func TestWrongChecksumNeverStartsVM(t *testing.T) {
	r := build(t, t.TempDir(), strings.Repeat("0", 128), "THROWBOX_BUILD_OK")
	wantNoImage(t, r, "checksum of the Debian image is wrong")
	if r.calls != "download" {
		t.Errorf("calls = %q, want only the download", r.calls)
	}
}

func TestFailedInstallKeepsNoImage(t *testing.T) {
	r := build(t, t.TempDir(), goodSum(), "E: Unable to locate package")
	wantNoImage(t, r, "installing the tools failed")
}
