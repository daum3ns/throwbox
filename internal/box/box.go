// Package box creates, runs and deletes boxes.
//
// A box is one folder in ~/throwboxes. It holds everything that belongs to
// the box, so deleting the folder deletes the box:
//
//	box.json      name and settings
//	inbox/        files for Claude
//	outbox/       files from Claude
//	disk.qcow2    thin copy of the base image
//	seed.iso      first-start settings: host name and SSH key
//	key, key.pub  SSH key that only opens this box
//
// libvirt runs the virtual machine, see vm.go. While it runs, there are also a
// .sock and a .log file for the inbox and the outbox, see share.go, and a
// background process that writes goal.json, working.json,
// usage.json and watch.log, see watch.go. runtime.json is in runtime.go.
package box

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Box is the content of box.json.
type Box struct {
	Name  string `json:"name"`
	ID    string `json:"id"` // folder and host name
	CPUs  int    `json:"cpus"`
	RAM   int    `json:"ram_gb"`
	UUID  string `json:"uuid"`  // the VM and its filter in libvirt
	CID   uint32 `json:"cid"`   // vsock address of the VM
	Ports []int  `json:"ports"` // open TCP ports to the internet
	// What Claude does first, and when it is done. Both may be empty.
	Instructions string    `json:"instructions,omitempty"`
	Win          string    `json:"win,omitempty"`
	Waiting      bool      `json:"waiting,omitempty"` // Claude has not begun with it yet
	Limit        int       `json:"limit,omitempty"`   // tokens per day, see usage.go
	Created      time.Time `json:"created"`

	dir string
}

// Home is the folder that holds all boxes.
func Home() string {
	if dir := os.Getenv("THROWBOX_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(os.Getenv("HOME"), "throwboxes")
}

// HasBaseImage reports whether boxes can be created.
func HasBaseImage() bool {
	_, err := baseImage()
	return err == nil
}

// baseImage returns the image new boxes are copied from. It resolves the
// link, because a box must keep using the image it was made from.
func baseImage() (string, error) {
	data := os.Getenv("THROWBOX_DATA")
	if data == "" {
		share := os.Getenv("XDG_DATA_HOME")
		if share == "" {
			share = filepath.Join(os.Getenv("HOME"), ".local", "share")
		}
		data = filepath.Join(share, "throwbox")
	}
	path, err := filepath.EvalSymlinks(filepath.Join(data, "base.qcow2"))
	if errors.Is(err, os.ErrNotExist) {
		return "", errors.New(`the base image is missing, please run "throwbox setup" first`)
	}
	return path, err
}

var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

// makeID turns "My fun project!" into "my-fun-project".
func makeID(name string) (string, error) {
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return "", errors.New("the name contains unprintable characters")
		}
	}
	words := strings.FieldsFunc(umlauts.Replace(strings.ToLower(name)), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	id := strings.Join(words, "-")
	if id == "" {
		return "", errors.New("the name needs at least one letter from a to z or a digit")
	}
	if len(id) > 40 {
		return "", errors.New("the name is too long (at most 40 characters)")
	}
	return id, nil
}

// Options are the settings of a new box.
type Options struct {
	CPUs, RAM         int
	Instructions, Win string // see Box
	Limit             int
}

// Create makes a new box but does not start it.
func Create(name string, o Options) (*Box, error) {
	name = strings.TrimSpace(name)
	id, err := makeID(name)
	if err != nil {
		return nil, err
	}
	if o.CPUs < 1 || o.CPUs > runtime.NumCPU() {
		return nil, fmt.Errorf("CPU threads must be between 1 and %d", runtime.NumCPU())
	}
	if o.RAM < 1 {
		return nil, errors.New("a box needs at least 1 GB of RAM")
	}
	base, err := baseImage()
	if err != nil {
		return nil, err
	}

	b := &Box{Name: name, ID: id, CPUs: o.CPUs, RAM: o.RAM, UUID: randomUUID(), CID: randomCID(), Ports: []int{443},
		Created: time.Now().Truncate(time.Second), dir: filepath.Join(Home(), id),
		Instructions: strings.TrimSpace(o.Instructions), Win: strings.TrimSpace(o.Win), Limit: o.Limit}
	if err := b.checkTask(); err != nil {
		return nil, err
	}
	b.Waiting = b.task() != ""
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(b.dir, 0o700); errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("there is already a box called %q", id)
	} else if err != nil {
		return nil, err
	}
	if err := b.fill(base); err != nil {
		os.RemoveAll(b.dir)
		return nil, err
	}
	return b, nil
}

// fill puts everything into the new, empty folder. box.json comes last: a
// folder without it is not a box.
func (b *Box) fill(base string) error {
	for _, dir := range []string{"inbox", "outbox"} {
		if err := os.Mkdir(b.path(dir), 0o700); err != nil {
			return err
		}
	}
	if err := command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "throwbox", "-f", b.path("key")); err != nil {
		return err
	}
	if err := b.writeSeed(); err != nil {
		return err
	}
	if err := command("qemu-img", "create", "-q", "-f", "qcow2", "-F", "qcow2", "-b", base, b.path("disk.qcow2")); err != nil {
		return err
	}
	return b.save()
}

// save writes box.json in one step, so nobody reads half a file.
func (b *Box) save() error { return writeJSON(b.path("box.json"), b) }

// writeSeed makes the small disk that cloud-init reads on the first start.
func (b *Box) writeSeed() error {
	key, err := os.ReadFile(b.path("key.pub"))
	if err != nil {
		return err
	}
	// JSON is valid YAML, which avoids all quoting problems.
	user, err := json.Marshal(map[string]any{
		"users": []any{map[string]any{
			"name":                "claude",
			"ssh_authorized_keys": []string{strings.TrimSpace(string(key))},
		}},
		"ssh_genkeytypes": []string{"ed25519"},
	})
	if err != nil {
		return err
	}
	meta, err := json.Marshal(map[string]string{
		"instance-id":    fmt.Sprintf("%s-%d", b.ID, b.CID),
		"local-hostname": b.ID,
	})
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(b.dir, "seed")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	files := map[string][]byte{
		"user-data": append([]byte("#cloud-config\n"), user...),
		"meta-data": meta,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o600); err != nil {
			return err
		}
	}
	return command("xorriso", "-as", "mkisofs", "-quiet", "-V", "cidata", "-J", "-r", "-o", b.path("seed.iso"), tmp)
}

// Find returns the box with this name or ID.
func Find(name string) (*Box, error) {
	id, err := makeID(name)
	if err != nil {
		return nil, err
	}
	b, err := load(id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("there is no box called %q", name)
	}
	return b, err
}

func load(id string) (*Box, error) {
	dir := filepath.Join(Home(), id)
	data, err := os.ReadFile(filepath.Join(dir, "box.json"))
	if err != nil {
		return nil, err
	}
	b := &Box{}
	if err := json.Unmarshal(data, b); err != nil {
		return nil, fmt.Errorf("%s/box.json: %w", dir, err)
	}
	if b.ID != id {
		return nil, fmt.Errorf("%s/box.json belongs to another box (%q)", dir, b.ID)
	}
	b.dir = dir
	return b, nil
}

// List returns all boxes, oldest first.
func List() ([]*Box, error) {
	files, err := filepath.Glob(filepath.Join(Home(), "*", "box.json"))
	if err != nil {
		return nil, err
	}
	boxes := []*Box{}
	for _, file := range files {
		b, err := load(filepath.Base(filepath.Dir(file)))
		if err != nil {
			return nil, err
		}
		boxes = append(boxes, b)
	}
	sort.SliceStable(boxes, func(i, j int) bool { return boxes[i].Created.Before(boxes[j].Created) })
	return boxes, nil
}

// Put copies a file into the inbox. It never replaces another file, but picks
// a new name like "idea (2).md". It returns the name.
func (b *Box) Put(name string, content io.Reader) (string, error) {
	name = filepath.Base(name)
	if name == "." || name == ".." || name == "/" {
		return "", errors.New("this file needs a name")
	}
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" { // like .bashrc
		stem, extension = name, ""
	}
	for i := 2; ; i++ {
		path := b.path(filepath.Join("inbox", name))
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			name = fmt.Sprintf("%s (%d)%s", stem, i, extension)
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = io.Copy(file, content)
		if err := errors.Join(err, file.Close()); err != nil {
			os.Remove(path)
			return "", err
		}
		return name, nil
	}
}

// Outbox is the folder with Claude's results, written short like ~/throwboxes.
func (b *Box) Outbox() string {
	if rest, ok := strings.CutPrefix(b.path("outbox"), os.Getenv("HOME")+"/"); ok {
		return "~/" + rest
	}
	return b.path("outbox")
}

// OpenOutbox shows the outbox in the file manager.
func (b *Box) OpenOutbox() error { return command("xdg-open", b.path("outbox")) }

// Files returns the names in the inbox or outbox.
func (b *Box) Files(folder string) []string {
	names := []string{}
	entries, _ := os.ReadDir(b.path(folder))
	for _, entry := range entries {
		names = append(names, clean(entry.Name(), 100))
	}
	return names
}

// OutboxFiles returns how many entries the outbox has.
func (b *Box) OutboxFiles() (int, error) {
	entries, err := os.ReadDir(b.path("outbox"))
	return len(entries), err
}

// Delete switches the box off and removes it forever. With keepOutbox, it
// first moves the outbox to _kept and returns the new place.
func (b *Box) Delete(keepOutbox bool) (kept string, err error) {
	unlock, err := b.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := b.powerOff(); err != nil {
		return "", err
	}
	if err := b.forget(); err != nil {
		return "", err
	}
	if keepOutbox {
		dir := filepath.Join(Home(), "_kept")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		kept = filepath.Join(dir, b.ID+"-"+time.Now().Format("20060102-150405"))
		if err := os.Rename(b.path("outbox"), kept); err != nil {
			return "", fmt.Errorf("could not keep the outbox, nothing was deleted: %w", err)
		}
	}
	return kept, os.RemoveAll(b.dir)
}

func (b *Box) path(name string) string { return filepath.Join(b.dir, name) }

// lockPatience is longer than any start or stop takes.
var lockPatience = 2 * time.Minute

// lock makes sure only one command at a time changes a box. If another one is
// at it, lock waits, and then b is up to date again.
func (b *Box) lock() (unlock func(), err error) {
	dir, err := os.Open(b.dir)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(lockPatience); ; time.Sleep(50 * time.Millisecond) {
		if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		}
		if time.Now().After(end) {
			dir.Close()
			return nil, fmt.Errorf("%q is busy with another command", b.Name)
		}
	}
	fresh, err := load(b.ID)
	if err != nil { // deleted in the meantime
		dir.Close()
		return nil, err
	}
	*b = *fresh
	return func() { dir.Close() }, nil
}

// randomCID picks a vsock address. All VMs on the PC share these numbers, so
// a random one out of two billion avoids collisions. 0 to 2 are reserved.
func randomCID() uint32 {
	var n [4]byte
	rand.Read(n[:])
	return 1000 + binary.NativeEndian.Uint32(n[:])%(1<<31-1000)
}

func randomUUID() string {
	var n [16]byte
	rand.Read(n[:])
	n[6], n[8] = n[6]&0x0f|0x40, n[8]&0x3f|0x80 // marks it as random
	return fmt.Sprintf("%x-%x-%x-%x-%x", n[:4], n[4:6], n[6:8], n[8:10], n[10:])
}

// command runs a program and includes its output in the error.
func command(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s is missing, please install it", name)
	}
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}
