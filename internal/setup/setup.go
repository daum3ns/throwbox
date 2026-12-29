// Package setup prepares a PC for Throwbox: it checks what is installed, builds
// the base image and asks for the login. The page shows the same dialog in a
// terminal.
package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Install has the command that installs everything, by the ID in
// /etc/os-release. The README shows the same commands.
var Install = map[string]string{
	"arch":   "sudo pacman -S --needed go make qemu-base libvirt dnsmasq iptables virtiofsd libisoburn openssh curl libsecret libnotify",
	"debian": "sudo apt install golang-go make qemu-system-x86 qemu-utils libvirt-daemon-system libvirt-clients dnsmasq-base virtiofsd xorriso openssh-client curl libsecret-tools libnotify-bin",
	"fedora": "sudo dnf install golang make qemu-kvm qemu-img libvirt virtiofsd xorriso openssh-clients curl libsecret libnotify",
}

// Problem is something the user has to fix.
type Problem struct{ What, Fix string }

// System is what Run needs to know and do. Tests replace it.
type System struct {
	Problems   func() []Problem
	HasImage   func() bool
	BuildImage func() error
	LoggedIn   func() bool
	SaveToken  func(token string) error
	ReadLine   func(hidden bool) (string, error)
	Firewall   func() bool // whether ufw is active
}

// Ready reports whether there is nothing left to do.
func (s System) Ready() bool { return len(s.Problems()) == 0 && s.HasImage() && s.LoggedIn() }

// Run leads the user through everything that is missing.
func (s System) Run(out io.Writer) error {
	say := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
	say("Welcome to Throwbox. Three things are needed before the first box.\n")

	say("1. Programs on this PC")
	for {
		problems := s.Problems()
		if len(problems) == 0 {
			break
		}
		for _, p := range problems {
			say("   [ ] %s\n\n       %s\n", p.What, strings.ReplaceAll(p.Fix, "\n", "\n       "))
		}
		fmt.Fprint(out, "   Run this in another terminal, then press Enter here to check again. ")
		if _, err := s.ReadLine(false); err != nil {
			return errors.New("the setup is not finished")
		}
		say("")
	}
	say("   [x] Everything is there.\n")

	say("2. Base image")
	if !s.HasImage() {
		say("   Every box is a copy of it. Building it downloads Debian, Claude Code and")
		say("   tools for programming, together about 1 GB, and takes a few minutes.")
		fmt.Fprint(out, "   Build it now? [Y/n] ")
		answer, err := s.ReadLine(false)
		if err != nil || strings.HasPrefix(strings.ToLower(strings.TrimSpace(answer)), "n") {
			return errors.New("the setup is not finished: the base image is missing")
		}
		if err := s.BuildImage(); err != nil {
			return fmt.Errorf("the base image could not be built: %w", err)
		}
	}
	say("   [x] The base image is there.\n")

	say("3. Claude login")
	if !s.LoggedIn() {
		say("   Boxes use your Claude subscription. Run this in another terminal, and log")
		say("   in with the browser:\n\n       claude setup-token\n")
		say("   It needs Claude Code on this PC: https://code.claude.com/docs/en/setup")
		for {
			fmt.Fprint(out, "   Paste the token here (it stays invisible) and press Enter: ")
			token, err := s.ReadLine(true)
			say("")
			if err != nil {
				return errors.New("the setup is not finished: the login is missing")
			}
			if err = s.SaveToken(token); err == nil {
				break
			}
			say("   %v", err)
		}
	}
	say("   [x] You are logged in.\n")
	if s.Firewall() {
		say("The firewall ufw is active. If you did not do it yet, let the boxes through:\n")
		say("       sudo ufw route allow in on throwbox0 comment 'Throwbox boxes'\n")
	}
	say("Throwbox is ready.")
	return nil
}

// Problems checks this PC.
func Problems() []Problem {
	var problems []Problem
	missing := []string{}
	for _, tool := range [][]string{
		{"virsh"}, {"qemu-img"}, {"qemu-system-x86_64"}, {"xorriso"}, {"ssh"}, {"ssh-keygen"}, {"curl"}, {"secret-tool"},
		{"notify-send"}, {"dnsmasq", "/usr/sbin/dnsmasq"}, {"virtiofsd", "/usr/lib/virtiofsd", "/usr/libexec/virtiofsd"},
	} {
		found := false
		for _, path := range tool {
			_, err := exec.LookPath(path)
			found = found || err == nil
		}
		if !found {
			missing = append(missing, tool[0])
		}
	}
	if len(missing) > 0 {
		release, _ := os.ReadFile("/etc/os-release")
		problems = append(problems, Problem{"Missing: " + strings.Join(missing, ", "), installCommand(string(release))})
	}
	if kvm, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err != nil {
		problems = append(problems, Problem{"This PC does not offer virtualization (KVM) to you.",
			"Turn on \"virtualization\", \"SVM\" or \"VT-x\" in the BIOS.\nIf it is on: sudo usermod -aG kvm $USER, then log out and in again."})
	} else {
		kvm.Close()
	}
	if _, err := exec.LookPath("virsh"); err == nil {
		if exec.Command("virsh", "-q", "-c", "qemu:///system", "list").Run() != nil {
			problems = append(problems, Problem{"libvirt is not running, or you may not use it.",
				"sudo systemctl enable --now libvirtd.socket\nsudo usermod -aG libvirt $USER, then log out and in again."})
		}
	}
	return problems
}

// installCommand finds the command for this Linux distribution.
func installCommand(release string) string {
	for _, key := range []string{"ID=", "ID_LIKE="} {
		for _, line := range strings.Split(release, "\n") {
			if value, ok := strings.CutPrefix(line, key); ok {
				for _, id := range strings.Fields(strings.Trim(value, `"'`)) {
					if command := Install[id]; command != "" {
						return command
					}
				}
			}
		}
	}
	return "Install QEMU, libvirt, dnsmasq, virtiofsd, xorriso, OpenSSH, curl, secret-tool\nand notify-send with the package manager of your system."
}

// Firewall reports whether ufw is active. Its rules are only visible to root.
func Firewall() bool {
	data, err := os.ReadFile("/etc/ufw/ufw.conf")
	return err == nil && strings.Contains(string(data), "\nENABLED=yes")
}
