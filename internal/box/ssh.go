package box

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// ssh prepares a command inside the box, or a shell if there is none.
//
// The box is not trusted, so your own SSH settings, keys and agent stay out
// of it. The connection runs through "throwbox vsock", see Connect.
func (b *Box) ssh(args ...string) *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = "throwbox"
	}
	options := []string{"-q", "-F", "none",
		"-i", b.path("key"),
		"-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
		"-o", "ForwardAgent=no", "-o", "ForwardX11=no", "-o", "ClearAllForwardings=yes",
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile=" + quote(b.path("known_hosts")),
		"-o", "ProxyCommand=" + shellQuote(self) + " vsock " + strconv.FormatUint(uint64(b.CID), 10),
		"claude@" + b.ID}
	return exec.Command("ssh", append(options, args...)...)
}

// quote protects spaces in an SSH setting, and % which SSH would replace.
func quote(s string) string { return `"` + strings.ReplaceAll(s, "%", "%%") + `"` }

// shellQuote does the same for a command that SSH runs in a shell.
func shellQuote(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	return bashQuote(s)
}

// Shell opens a normal shell in the box, or runs a command there.
func (b *Box) Shell(args []string) error {
	if err := b.mustRun(); err != nil {
		return err
	}
	return b.terminal(args...)
}

func (b *Box) mustRun() error {
	on, err := b.Running()
	if err == nil && !on {
		err = fmt.Errorf("%q is not running, start it first", b.Name)
	}
	return err
}

// terminal connects the user's terminal with a command in the box.
func (b *Box) terminal(args ...string) error {
	cmd := b.ssh(args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// The box does not know the names of newer terminals, but all of them
	// understand this one.
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	return cmd.Run()
}

// Connect links in and out to the SSH server of the VM with this address.
// Go's standard library has no vsock support, so it asks the kernel directly.
func Connect(cid uint32, in io.Reader, out io.Writer) error {
	const (
		afVsock = 40
		sshPort = 22
	)
	fd, err := syscall.Socket(afVsock, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("vsock: %w", err)
	}
	conn := os.NewFile(uintptr(fd), "vsock")
	defer conn.Close()
	addr := struct { // struct sockaddr_vm
		family   uint16
		reserved uint16
		port     uint32
		cid      uint32
		zero     [4]byte
	}{family: afVsock, port: sshPort, cid: cid}
	if _, _, errno := syscall.Syscall(syscall.SYS_CONNECT, uintptr(fd),
		uintptr(unsafe.Pointer(&addr)), unsafe.Sizeof(addr)); errno != 0 {
		return fmt.Errorf("vsock: %w", errno)
	}
	go func() {
		io.Copy(conn, in)
		syscall.Shutdown(fd, syscall.SHUT_WR)
	}()
	_, err = io.Copy(out, conn)
	return err
}
