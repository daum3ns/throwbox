package box

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// The inbox and outbox are normal folders on this PC. For each of them, a
// program called virtiofsd passes the files on to the VM. It runs as the user,
// so root in the box has no more rights here than the user, and it ends by
// itself when the VM is switched off.

// Shares are the folders a box can see. The VM description uses them too.
func (b *Box) Shares() []string { return []string{"inbox", "outbox"} }

// setupScript runs as root in the box at every start. The entries in fstab
// bring the folders back if the box restarts itself.
const setupScript = `set -e
# Do not ask neighbours for names. The filter blocks that, so every unknown name
# would take 4 seconds, among them "UNKNOWN", which SSH looks up for terminals.
conf=/etc/systemd/resolved.conf.d/throwbox.conf
if [ ! -e "$conf" ]; then
    mkdir -p "${conf%/*}"
    printf '[Resolve]\nLLMNR=no\nMulticastDNS=no\n' > "$conf"
    systemctl restart systemd-resolved
fi
# cloud-init ties the network to the hardware address of the first start, but
# libvirt picks a new one each time. So use the network card, whatever its
# address is.
conf=/etc/systemd/network/05-throwbox.network
if [ ! -e "$conf" ]; then
    printf '[Match]\nType=ether\nName=en*\n\n[Network]\nDHCP=ipv4\nIPv6AcceptRA=no\n' > "$conf"
    networkctl reload
fi
add() {
    mkdir -p "/home/claude/$1"
    grep -q "^$1 " /etc/fstab || echo "$1 /home/claude/$1 virtiofs $2,nosuid,nodev,nofail 0 0" >> /etc/fstab
    mountpoint -q "/home/claude/$1" || mount "/home/claude/$1"
}
add inbox ro
add outbox rw
# Claude needs the internet from the first moment. If this PC is offline, the
# box starts anyway.
for _ in $(seq 50); do
    if getent ahostsv4 api.anthropic.com > /dev/null; then break; fi
    sleep 0.2
done
`

// startShares starts virtiofsd for all folders. If the VM does not start
// after all, call stop, because nobody else would end them.
func (b *Box) startShares() (stop func(), err error) {
	var running []*os.Process
	stop = func() {
		for _, p := range running {
			p.Kill()
		}
	}
	for _, name := range b.Shares() {
		process, err := b.startShare(name)
		if err != nil {
			stop()
			return nil, fmt.Errorf("sharing the %s: %w", name, err)
		}
		running = append(running, process)
	}
	return stop, nil
}

func (b *Box) startShare(name string) (*os.Process, error) {
	program, err := findVirtiofsd()
	if err != nil {
		return nil, err
	}
	socket := b.path(name + ".sock")
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	log, err := os.Create(b.path(name + ".log"))
	if err != nil {
		return nil, err
	}
	defer log.Close()
	args := []string{"--socket-path=" + socket, "--shared-dir=" + b.path(name)}
	if name == "inbox" {
		args = append(args, "--readonly")
	}
	cmd := exec.Command(program, args...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // closing the terminal does not stop it
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(socket); err == nil {
			return cmd.Process, nil
		}
		select {
		case <-exited:
			message, _ := os.ReadFile(log.Name())
			return nil, fmt.Errorf("virtiofsd stopped: %s", strings.TrimSpace(string(message)))
		default:
		}
	}
	cmd.Process.Kill()
	return nil, errors.New("virtiofsd does not start")
}

// findVirtiofsd looks where the Linux distributions put it, which is usually
// not in PATH.
func findVirtiofsd() (string, error) {
	for _, name := range []string{"virtiofsd", "/usr/lib/virtiofsd", "/usr/libexec/virtiofsd"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("virtiofsd is missing, please install it")
}

// setup prepares the box after its start and makes the folders visible.
func (b *Box) setup() error {
	cmd := b.ssh("sudo", "bash", "-s")
	cmd.Stdin = strings.NewReader(setupScript)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("the box runs, but could not be set up: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
