package box

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// qemuArgs describes the virtual machine. It has no network card: the only
// connection to the outside is vsock.
func (b *Box) qemuArgs() []string {
	return []string{
		"-name", b.ID,
		"-machine", "q35,accel=kvm", "-cpu", "host",
		"-smp", strconv.Itoa(b.CPUs), "-m", strconv.Itoa(b.RAM) + "G",
		// Debian's boot loader needs a graphics card, even an unseen one.
		"-nodefaults", "-vga", "std", "-display", "none",
		"-nic", "none",
		"-drive", "file=" + b.path("disk.qcow2") + ",if=virtio,format=qcow2,discard=unmap",
		"-drive", "file=" + b.path("seed.iso") + ",if=virtio,format=raw,readonly=on",
		"-device", "virtio-rng-pci",
		"-device", fmt.Sprintf("vhost-vsock-pci,guest-cid=%d", b.CID),
		"-serial", "file:" + b.path("console.log"),
		"-qmp", "unix:" + b.path("qmp.sock") + ",server=on,wait=off",
		// If a VM ever breaks out into QEMU, it cannot start programs there.
		"-sandbox", "on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny",
	}
}

// Running reports whether the VM is on. QEMU holds a lock on its log file, see
// launch. Linux releases it when the process has really ended, even after a
// crash, so there is no state that can get outdated.
func (b *Box) Running() bool {
	log, err := os.Open(b.path("qemu.log"))
	if err != nil {
		return false // never started
	}
	defer log.Close()
	return syscall.Flock(int(log.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

// Start switches the box on and waits until it can be used.
func (b *Box) Start() error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if b.Running() {
		return fmt.Errorf("%q is already running", b.Name)
	}
	exited, err := b.launch()
	if err != nil {
		return err
	}
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		select {
		case <-exited:
			message, _ := os.ReadFile(b.path("qemu.log"))
			return fmt.Errorf("the VM stopped while starting: %s", strings.TrimSpace(string(message)))
		default:
		}
		if b.ssh("true").Run() == nil {
			return nil
		}
	}
	return fmt.Errorf("the VM is on but does not answer, see %s", b.path("console.log"))
}

// launch runs QEMU in the background, where it outlives this program. QEMU's
// own option for that, -daemonize, does not work together with -sandbox.
func (b *Box) launch() (exited <-chan struct{}, err error) {
	log, err := os.Create(b.path("qemu.log"))
	if err != nil {
		return nil, err
	}
	defer log.Close()
	// QEMU inherits the lock together with the file.
	if err := syscall.Flock(int(log.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	cmd := exec.Command("qemu-system-x86_64", b.qemuArgs()...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // closing the terminal does not stop it
	if err := cmd.Start(); errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("qemu-system-x86_64 is missing, please install QEMU")
	} else if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()
	return done, nil
}

// Stop shuts the box down cleanly, or switches it off if that takes too long.
func (b *Box) Stop() error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if !b.Running() {
		return fmt.Errorf("%q is not running", b.Name)
	}
	// Repeat the request, because a VM that is still booting ignores it.
	for range 6 {
		b.qmp("system_powerdown") // if this fails, powerOff reports why
		if b.waitUntilOff(5 * time.Second) {
			return nil
		}
	}
	return b.powerOff()
}

// powerOff is like pulling the plug. It does nothing if the box is off.
func (b *Box) powerOff() error {
	if !b.Running() {
		return nil
	}
	err := b.qmp("quit")
	if b.waitUntilOff(10 * time.Second) {
		return nil
	}
	return errors.Join(errors.New("the VM does not switch off"), err)
}

func (b *Box) waitUntilOff(limit time.Duration) bool {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if !b.Running() {
			return true
		}
	}
	return false
}

// qmp sends one command to QEMU's control socket.
func (b *Box) qmp(command string) error {
	conn, err := net.Dial("unix", b.path("qmp.sock"))
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	in, out := json.NewDecoder(conn), json.NewEncoder(conn)

	var greeting any
	if err := in.Decode(&greeting); err != nil {
		return fmt.Errorf("QEMU does not answer: %w", err)
	}
	for _, name := range []string{"qmp_capabilities", command} {
		if err := out.Encode(map[string]string{"execute": name}); err != nil {
			return err
		}
		for {
			var answer struct {
				Return *json.RawMessage `json:"return"`
				Error  *struct {
					Desc string `json:"desc"`
				} `json:"error"`
			}
			if err := in.Decode(&answer); err != nil {
				return fmt.Errorf("QEMU does not answer: %w", err)
			}
			if answer.Error != nil {
				return fmt.Errorf("QEMU: %s", answer.Error.Desc)
			}
			if answer.Return != nil {
				break
			}
			// Anything else is an event, not the answer.
		}
	}
	return nil
}
