package box

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeVirsh keeps its state in $FAKE: log, networks, vms, on and filters.
const fakeVirsh = `#!/bin/sh
cd "$FAKE" && shift 3 && echo "$*" >> log && touch networks vms on filters
uuid() { sed -n 's/.*<uuid>\(.*\)<.uuid>.*/\1/p' "$1"; }
drop() { (flock 9; grep -v "$2" "$1" > tmp; mv tmp "$1") 9> lock; }
[ "$1" = "$FAIL" ] && echo "error: broken" >&2 && exit 1
case "$*" in
"list --uuid") cat on ;;
"list --all --uuid") cat vms ;;
"net-list --name" | "net-list --all --name") cat networks ;;
nwfilter-list) cat filters ;;
net-define*) echo throwbox >> networks ;;
nwfilter-define*) cp "$2" filter.xml; id=$(uuid "$2"); drop filters "$id"; echo "$id" >> filters ;;
define*) cp "$2" vm.xml; id=$(uuid "$2"); drop vms "$id"; echo "$id" >> vms ;;
start*) echo "$2" >> on ;;
shutdown* | destroy*) drop on "$2" ;;
undefine*) drop vms "$2" ;;
nwfilter-undefine*) drop filters "$2" ;;
esac
exit 0
`

// fakeSSH notes its arguments, and its input if there is any.
const fakeSSH = `#!/bin/sh
echo "$*" >> "$FAKE/ssh-args"
case "$*" in
*"bash -s"*) cat >> "$FAKE/ssh-input" ;;
*has-session*) [ -e "$FAKE/session" ] ;;
*new-session*) [ -e "$FAKE/session" ] || { sleep 0.1; echo "$*" >> "$FAKE/session"; } ;;
esac
`

const fakeSecretTool = `#!/bin/sh
echo "$*" >> "$FAKE/secret-args"
[ "$FAIL" = keychain ] && echo "locked" >&2 && exit 1
case $1 in
store) cat > "$FAKE/secret" ;;
lookup) cat "$FAKE/secret" 2> /dev/null ;;
clear) rm -f "$FAKE/secret" ;;
esac
`

// fakeVirtiofsd notes its process ID and runs until somebody stops it.
const fakeVirtiofsd = `#!/bin/sh
[ "$FAIL" = virtiofsd ] && echo "no luck" && exit 1
echo "$*" >> "$FAKE/shares"
echo $$ >> "$FAKE/pids"
touch "${1#--socket-path=}"
exec sleep 5
`

// fake reads one of the files that fakeVirsh keeps.
func fake(name string) string {
	data, _ := os.ReadFile(filepath.Join(os.Getenv("FAKE"), name))
	return string(data)
}

func isOn(t *testing.T, b *Box) bool {
	t.Helper()
	on, err := b.Running()
	if err != nil {
		t.Fatal(err)
	}
	return on
}

// notesFolder is where the stand-ins write what they were told. Some of them run
// in the background and may still write when the test ends, which is why
// t.TempDir can fail to delete it.
func notesFolder(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "throwbox-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 200 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Error(err)
	})
	return dir
}

// setup gives the test its own home and replaces all outside programs.
func setup(t *testing.T) {
	t.Helper()
	home, data, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("THROWBOX_HOME", home)
	t.Setenv("THROWBOX_DATA", data)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	write(t, filepath.Join(data, "base.qcow2"), "base", 0o600)
	write(t, filepath.Join(bin, "ssh"), "#!/bin/sh\nexit 255\n", 0o755)
	write(t, filepath.Join(bin, "ssh"), fakeSSH, 0o755)
	write(t, filepath.Join(bin, "secret-tool"), fakeSecretTool, 0o755)
	write(t, filepath.Join(bin, "virsh"), fakeVirsh, 0o755)
	write(t, filepath.Join(bin, "virtiofsd"), fakeVirtiofsd, 0o755)
	t.Setenv("FAKE", notesFolder(t))
	write(t, filepath.Join(bin, "throwbox"), "#!/bin/sh\necho \"$*\" >> \"$FAKE/self\"\n", 0o755)
	executable = func() (string, error) { return filepath.Join(bin, "throwbox"), nil }
	t.Cleanup(func() { executable = Executable })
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
	b, err := Create(name, Options{CPUs: 1, RAM: 1})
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
	if isOn(t, b) {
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
	if _, err := Create("ONE", Options{CPUs: 1, RAM: 1}); err == nil {
		t.Error("created the same box twice")
	}
	if !exists(b.path("box.json")) {
		t.Error("the second attempt damaged the first box")
	}
	if _, err := Create("cpus", Options{CPUs: 100000, RAM: 1}); err == nil {
		t.Error("accepted too many CPUs")
	}
	if _, err := Create("ram", Options{CPUs: 1, RAM: 0}); err == nil {
		t.Error("accepted no RAM")
	}
	t.Setenv("THROWBOX_DATA", t.TempDir())
	if _, err := Create("no image", Options{CPUs: 1, RAM: 1}); err == nil || !strings.Contains(err.Error(), "throwbox setup") {
		t.Errorf("err = %v, want a hint to build the image", err)
	}
}

func TestFailedCreateLeavesNothing(t *testing.T) {
	setup(t)
	bin, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	write(t, filepath.Join(bin, "qemu-img"), "#!/bin/sh\necho disk full; exit 1\n", 0o755)
	if _, err := Create("broken", Options{CPUs: 1, RAM: 1}); err == nil || !strings.Contains(err.Error(), "disk full") {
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
	b, same := create(t, "busy"), create(t, "other")
	same, _ = Find("busy") // another command looks at the same box
	unlock, err := b.lock()
	if err != nil {
		t.Fatal(err)
	}
	lockPatience = 100 * time.Millisecond
	t.Cleanup(func() { lockPatience = 2 * time.Minute })
	if _, err := same.Delete(false); err == nil || !exists(b.dir) {
		t.Errorf("deleted a busy box, err = %v", err)
	}
	// It waits, and then knows what has changed.
	lockPatience = 5 * time.Second
	b.Limit = 7
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, unlock)
	if err := same.OpenPort(22); err != nil || same.Limit != 7 {
		t.Errorf("after waiting: %v, limit %d", err, same.Limit)
	}
	if _, err := same.Delete(false); err != nil {
		t.Error(err)
	}
	if err := b.OpenPort(25); err == nil {
		t.Error("changed a deleted box")
	}
}

func TestStartStopDelete(t *testing.T) {
	setup(t)
	b := create(t, "life")
	for range 2 { // a stopped box starts again
		if _, err := b.Start(); err != nil || !isOn(t, b) {
			t.Fatalf("Start: %v", err)
		}
		if _, err := b.Start(); err == nil {
			t.Error("started twice")
		}
		if err := b.Stop(); err != nil || isOn(t, b) {
			t.Fatalf("Stop: %v", err)
		}
	}
	if err := b.Stop(); err == nil {
		t.Error("stopped twice")
	}
	if got := strings.Count(fake("log"), "net-define"); got != 1 {
		t.Errorf("the network was defined %d times", got)
	}
	if _, err := b.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Delete(false); err != nil {
		t.Fatal(err)
	}
	if left := fake("on") + fake("vms") + fake("filters"); left != "" {
		t.Errorf("left in libvirt: %s", left)
	}
}

// If libvirt has a problem, the box must stay complete.
func TestLibvirtFails(t *testing.T) {
	setup(t)
	b := create(t, "safe")
	if _, err := b.Start(); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"list", "destroy", "undefine", "nwfilter-undefine"} {
		t.Setenv("FAIL", command)
		if _, err := b.Delete(true); err == nil || !exists(b.path("box.json")) || !exists(b.path("outbox")) {
			t.Errorf("%s fails: err = %v, or files are gone", command, err)
		}
	}
	t.Setenv("FAIL", "nwfilter-define")
	if err := b.Stop(); err == nil {
		b.Start()
	}
	if isOn(t, b) {
		t.Error("started without its filter")
	}
}

func TestPorts(t *testing.T) {
	setup(t)
	b := create(t, "ports")
	open := func(port string) bool {
		return strings.Contains(fake("filter.xml"), "protocol='tcp' dstportstart='"+port+"'/></rule>\n")
	}
	if _, err := b.Start(); err != nil || !open("443") || open("22") {
		t.Fatalf("a new box has only port 443: %v\n%s", err, fake("filter.xml"))
	}
	if err := b.OpenPort(22); err != nil || !open("22") || !open("443") {
		t.Errorf("OpenPort must work at once: %v", err)
	}
	if again, _ := Find("ports"); !slices.Equal(again.Ports, []int{22, 443}) {
		t.Errorf("saved ports = %v", again.Ports)
	}
	if err := b.ClosePort(22); err != nil || open("22") {
		t.Errorf("ClosePort must work at once: %v", err)
	}
	for _, port := range []int{0, 65536, -1, 443} {
		if b.OpenPort(port) == nil {
			t.Errorf("opened port %d", port)
		}
	}
	if b.ClosePort(22) == nil {
		t.Error("closed a closed port")
	}
	t.Setenv("FAIL", "nwfilter-define")
	if b.OpenPort(25) == nil || slices.Contains(b.Ports, 25) {
		t.Error("claims an open port that libvirt refused")
	}
}

// The home network must be blocked before any port is opened, and everything
// else must be dropped at the end. libvirt sorts rules by priority.
func TestFilterOrder(t *testing.T) {
	setup(t)
	b := create(t, "filter")
	if err := b.OpenPort(22); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Start(); err != nil {
		t.Fatal(err)
	}
	filter := fake("filter.xml")
	last := -1
	for _, rule := range []string{
		"dstipaddr='10.0.0.0' dstipmask='8'", "dstipaddr='192.168.0.0' dstipmask='16'",
		"dstportstart='22'", "dstportstart='443'", "<rule action='drop' direction='inout' priority='900'><mac/>",
	} {
		at := strings.Index(filter, rule)
		if at <= last {
			t.Errorf("%s is missing or in the wrong place:\n%s", rule, filter)
		}
		last = at
	}
	if vm := fake("vm.xml"); !strings.Contains(vm, "<filterref filter='throwbox-filter'/>") || strings.Count(vm, "<interface") != 1 {
		t.Errorf("the VM needs exactly one network card with a filter:\n%s", vm)
	}
}

// Names and paths may contain characters that are special in XML.
func TestXMLIsSafe(t *testing.T) {
	setup(t)
	home := filepath.Join(t.TempDir(), "a'b<c>&d")
	t.Setenv("THROWBOX_HOME", home)
	b := create(t, "</title><evil/>")
	if _, err := b.Start(); err != nil {
		t.Fatal(err)
	}
	var vm struct {
		Title string `xml:"title"`
		Disks []struct {
			Source struct {
				File string `xml:"file,attr"`
			} `xml:"source"`
		} `xml:"devices>disk"`
	}
	if err := xml.Unmarshal([]byte(fake("vm.xml")), &vm); err != nil {
		t.Fatal(err)
	}
	if vm.Title != "Throwbox: </title><evil/>" || vm.Disks[0].Source.File != b.path("disk.qcow2") {
		t.Errorf("got %+v", vm)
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

func TestShares(t *testing.T) {
	setup(t)
	b := create(t, "shares")
	if _, err := b.Start(); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(fake("shares")), "\n") {
		inbox := strings.Contains(line, "--shared-dir="+b.path("inbox"))
		if readonly := strings.Contains(line, "--readonly"); readonly != inbox {
			t.Errorf("only the inbox is read-only: %s", line)
		}
	}
	for _, name := range []string{"inbox", "outbox"} {
		if !strings.Contains(fake("vm.xml"), "<source socket='"+b.path(name+".sock")+"'/>") {
			t.Errorf("the VM does not know the %s", name)
		}
	}
}

func TestSharesEndIfTheVMDoesNotStart(t *testing.T) {
	setup(t)
	b := create(t, "broken")
	t.Setenv("FAIL", "virtiofsd")
	if _, err := b.Start(); err == nil || !strings.Contains(err.Error(), "no luck") || isOn(t, b) {
		t.Errorf("err = %v, want the message of virtiofsd and no VM", err)
	}
	t.Setenv("FAIL", "start")
	if _, err := b.Start(); err == nil {
		t.Error("libvirt failed, but Start did not")
	}
	pids := strings.Fields(fake("pids"))
	if len(pids) != 2 {
		t.Fatalf("pids = %v", pids)
	}
	for _, pid := range pids {
		n, _ := strconv.Atoi(pid)
		gone := false
		for range 100 {
			if gone = syscall.Kill(n, 0) != nil; gone {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !gone {
			t.Errorf("virtiofsd %s still runs", pid)
		}
	}
}

const testToken = "sk-ant-oat01-this_is-only_a-test-token"

func TestToken(t *testing.T) {
	setup(t)
	for _, bad := range []string{"", "hello", "sk-ant-api03-this_is_another_kind_of_key", "sk-ant-oat01-short", testToken + "'; rm -rf /"} {
		if SaveToken(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := loadToken(); err == nil || !strings.Contains(err.Error(), "throwbox login") {
		t.Errorf("err = %v, want a hint to log in", err)
	}
	if err := SaveToken(" " + testToken + "\n"); err != nil {
		t.Fatal(err)
	}
	if token, err := loadToken(); token != testToken || err != nil {
		t.Errorf("loadToken = %q, %v", token, err)
	}
	if strings.Contains(fake("secret-args"), testToken) {
		t.Error("the token is visible as an argument")
	}
	if err := DeleteToken(); err != nil {
		t.Fatal(err)
	}
	if _, err := loadToken(); err == nil {
		t.Error("the token is still there")
	}
	t.Setenv("FAIL", "keychain")
	if err := SaveToken(testToken); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Errorf("err = %v, want the message of the keychain", err)
	}
}

func TestClaude(t *testing.T) {
	setup(t)
	b := create(t, "claude")
	if err := b.Claude(); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("err = %v", err)
	}
	if _, err := b.Start(); err != nil {
		t.Fatal(err)
	}
	if err := b.Claude(); err == nil || !strings.Contains(err.Error(), "throwbox login") {
		t.Errorf("err = %v", err)
	}
	if err := SaveToken(testToken); err != nil {
		t.Fatal(err)
	}
	if err := b.Claude(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fake("ssh-input"), testToken) || !strings.Contains(fake("ssh-input"), "You are working in a throwbox") {
		t.Error("the box did not get the token and the instructions")
	}
	if strings.Contains(fake("ssh-args"), testToken) {
		t.Error("the token is visible as an argument")
	}
	files, _ := filepath.Glob(b.path("*"))
	for _, file := range files {
		if data, _ := os.ReadFile(file); strings.Contains(string(data), testToken) {
			t.Errorf("the token is stored in %s", file)
		}
	}
}

func TestOutboxPath(t *testing.T) {
	setup(t)
	b := create(t, "out")
	if b.Outbox() != b.path("outbox") {
		t.Errorf("outside the home folder: %s", b.Outbox())
	}
	t.Setenv("HOME", Home())
	if b.Outbox() != "~/out/outbox" {
		t.Errorf("in the home folder: %s", b.Outbox())
	}
	bin, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	write(t, filepath.Join(bin, "xdg-open"), "#!/bin/sh\necho \"$1\" > \"$FAKE/opened\"\n", 0o755)
	if err := b.OpenOutbox(); err != nil || strings.TrimSpace(fake("opened")) != b.path("outbox") {
		t.Errorf("opened %q, %v", fake("opened"), err)
	}
}

func TestStopAll(t *testing.T) {
	setup(t)
	a, b, off := create(t, "a"), create(t, "b"), create(t, "off")
	for _, x := range []*Box{a, b} {
		if _, err := x.Start(); err != nil {
			t.Fatal(err)
		}
	}
	names, err := StopAll()
	if err != nil || !slices.Equal(names, []string{"a", "b"}) || isOn(t, a) || isOn(t, b) || isOn(t, off) {
		t.Errorf("StopAll = %v, %v", names, err)
	}
	if names, err := StopAll(); err != nil || len(names) != 0 {
		t.Errorf("again: %v, %v", names, err)
	}
}

func TestPut(t *testing.T) {
	setup(t)
	b := create(t, "put")
	for _, tt := range []struct{ name, want string }{
		{"idea.md", "idea.md"}, {"idea.md", "idea (2).md"}, {"/tmp/idea.md", "idea (3).md"},
		{"../../escape", "escape"}, {".bashrc", ".bashrc"}, {".bashrc", ".bashrc (2)"}, {"", ""}, {"..", ""}, {"/", ""},
	} {
		got, err := b.Put(tt.name, strings.NewReader("new"))
		if got != tt.want || (err != nil) != (tt.want == "") {
			t.Errorf("Put(%q) = %q, %v, want %q", tt.name, got, err, tt.want)
		}
		if data, _ := os.ReadFile(b.path("inbox/" + got)); tt.want != "" && string(data) != "new" {
			t.Errorf("%s = %q", got, data)
		}
	}
	if exists(filepath.Join(Home(), "escape")) {
		t.Error("the file left the inbox")
	}
}

// Two boxes start at once: the other one was faster to switch the network on,
// so libvirt refuses to do it again.
func TestNetworkIsAlreadyOn(t *testing.T) {
	setup(t)
	t.Setenv("FAIL", "net-start")
	if _, err := create(t, "second").Start(); err != nil {
		t.Error(err)
	}
}
