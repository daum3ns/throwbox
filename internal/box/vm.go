package box

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"text/template"
	"time"
)

// libvirt runs the virtual machines and their network. Throwbox describes
// them in XML and uses libvirt's own command, virsh.

var templates = template.Must(template.New("").Funcs(template.FuncMap{"xml": escape}).Parse(`
{{define "network"}}
<network>
  <name>throwbox</name>
  <forward mode='nat'/>
  <bridge name='throwbox0'/>
  <ip address='10.77.0.1' netmask='255.255.255.0'>
    <dhcp><range start='10.77.0.10' end='10.77.0.254'/></dhcp>
  </ip>
</network>
{{end}}

{{define "filter"}}
<filter name='{{.VMName}}' chain='root'>
  <uuid>{{.UUID}}</uuid>
  <!-- An address of its own, and name lookups. -->
  <rule action='accept' direction='inout' priority='100'><arp/></rule>
  <rule action='accept' direction='out' priority='110'><ip protocol='udp' dstportstart='67'/></rule>
  <rule action='accept' direction='out' priority='120'><ip dstipaddr='10.77.0.1' protocol='udp' dstportstart='53'/></rule>
  <rule action='accept' direction='out' priority='120'><ip dstipaddr='10.77.0.1' protocol='tcp' dstportstart='53'/></rule>
  <!-- Never this PC, the home network or other boxes. -->
{{- range .Blocked}}
  <rule action='drop' direction='out' priority='200'><ip dstipaddr='{{.Address}}' dstipmask='{{.Bits}}'/></rule>
{{- end}}
  <!-- The open ports. -->
{{- range .Ports}}
  <rule action='accept' direction='out' priority='300'><ip protocol='tcp' dstportstart='{{.}}'/></rule>
{{- end}}
  <rule action='accept' direction='in' priority='400'><ip/></rule>
  <!-- Nothing else, and no IPv6. -->
  <rule action='drop' direction='inout' priority='900'><mac/></rule>
</filter>
{{end}}

{{define "vm"}}
<domain type='kvm'>
  <name>{{.VMName}}</name>
  <uuid>{{.UUID}}</uuid>
  <title>Throwbox: {{xml .Name}}</title>
  <memory unit='GiB'>{{.RAM}}</memory>
  <vcpu>{{.CPUs}}</vcpu>
  <!-- Shared folders need shared memory. -->
  <memoryBacking><source type='memfd'/><access mode='shared'/></memoryBacking>
  <os><type machine='q35'>hvm</type></os>
  <features><acpi/></features>
  <cpu mode='host-passthrough'/>
  <on_reboot>restart</on_reboot>
  <on_crash>destroy</on_crash>
  <devices>
    <disk type='file' device='disk'>
      <driver name='qemu' type='qcow2' discard='unmap'/>
      <source file='{{xml (.Path "disk.qcow2")}}'/>
      <target dev='vda' bus='virtio'/>
    </disk>
    <disk type='file' device='disk'>
      <driver name='qemu' type='raw'/>
      <source file='{{xml (.Path "seed.iso")}}'/>
      <target dev='vdb' bus='virtio'/>
      <readonly/>
    </disk>
{{- range .Shares}}
    <filesystem type='mount'>
      <driver type='virtiofs'/>
      <source socket='{{xml ($.Path (print . ".sock"))}}'/>
      <target dir='{{.}}'/>
    </filesystem>
{{- end}}
    <interface type='network'>
      <source network='throwbox'/>
      <model type='virtio'/>
      <port isolated='yes'/>
      <filterref filter='{{.VMName}}'/>
    </interface>
    <vsock model='virtio'><cid auto='no' address='{{.CID}}'/></vsock>
    <rng model='virtio'><backend model='random'>/dev/urandom</backend></rng>
    <!-- The screen in virt-manager. Debian's boot loader needs it as well. -->
    <graphics type='vnc'><listen type='none'/></graphics>
    <video><model type='vga'/></video>
    <input type='keyboard' bus='virtio'/>
    <!-- Reports how much RAM is used. -->
    <memballoon model='virtio'><stats period='3'/></memballoon>
  </devices>
  <!-- Run as the user, who owns the files, instead of a system account. -->
  <seclabel type='static' model='dac' relabel='no'><label>+{{.UID}}:+{{.GID}}</label></seclabel>
</domain>
{{end}}
`))

func escape(s string) (string, error) {
	var out bytes.Buffer
	err := xml.EscapeText(&out, []byte(s))
	return out.String(), err
}

type addressRange struct {
	Address string
	Bits    int
}

// Blocked lists the address ranges that do not belong to the internet.
func (b *Box) Blocked() []addressRange {
	return []addressRange{
		{"0.0.0.0", 8}, {"10.0.0.0", 8}, {"100.64.0.0", 10}, {"127.0.0.0", 8}, {"169.254.0.0", 16},
		{"172.16.0.0", 12}, {"192.168.0.0", 16}, {"224.0.0.0", 3},
	}
}

// VMName is the name in libvirt, where other VMs may exist too.
func (b *Box) VMName() string          { return "throwbox-" + b.ID }
func (b *Box) Path(name string) string { return b.path(name) }
func (b *Box) UID() int                { return os.Getuid() }
func (b *Box) GID() int                { return os.Getgid() }

// virsh runs one libvirt command and returns its output.
func virsh(args ...string) (string, error) {
	cmd := exec.Command("virsh", append([]string{"-q", "-c", "qemu:///system"}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("virsh is missing, please install libvirt")
	}
	if strings.Contains(problem.String(), "failed to connect to the hypervisor") {
		return "", errors.New("libvirt is not running or you may not use it; try: sudo systemctl enable --now libvirtd.socket")
	}
	if err != nil {
		return "", fmt.Errorf("libvirt: %s", strings.TrimPrefix(strings.TrimSpace(problem.String()), "error: "))
	}
	return strings.TrimSpace(out.String()), nil
}

// define hands a description to libvirt, for example with "nwfilter-define".
func (b *Box) define(command, template string) error {
	file, err := os.CreateTemp("", "throwbox-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(templates.ExecuteTemplate(file, template, b), file.Close()); err != nil {
		return err
	}
	_, err = virsh(command, file.Name())
	return err
}

// lists reports whether a libvirt list contains this entry.
func lists(entry string, args ...string) (bool, error) {
	out, err := virsh(args...)
	return slices.Contains(strings.Fields(out), entry), err
}

// Running reports whether the VM is on.
func (b *Box) Running() (bool, error) { return lists(b.UUID, "list", "--uuid") }

// ensureNetwork makes sure the network of all boxes exists and is on.
func (b *Box) ensureNetwork() error {
	active := func() bool {
		on, err := lists("throwbox", "net-list", "--name")
		return on && err == nil
	}
	if active() {
		return nil
	}
	exists, err := lists("throwbox", "net-list", "--all", "--name")
	if err != nil {
		return err
	}
	if !exists {
		err = b.define("net-define", "network")
	}
	if err == nil {
		_, err = virsh("net-start", "throwbox")
	}
	// Another box may have done the same at this moment.
	for range 20 {
		if err == nil || active() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// start switches the box on and waits until it can be used. The caller holds
// the lock.
func (b *Box) start() error {
	if on, err := b.Running(); err != nil {
		return err
	} else if on {
		return fmt.Errorf("%q is already running", b.Name)
	}
	if budget, err := b.Budget(time.Now()); err != nil {
		return err
	} else if budget.Reached() {
		return fmt.Errorf("the daily limit is reached (%s); raise it with: throwbox limit", budget)
	}
	if err := b.ensureNetwork(); err != nil {
		return err
	}
	// The filter comes first: libvirt refuses to start a VM without it.
	if err := b.define("nwfilter-define", "filter"); err != nil {
		return err
	}
	if err := b.define("define", "vm"); err != nil {
		return err
	}
	stopShares, err := b.startShares()
	if err != nil {
		return err
	}
	if _, err := virsh("start", b.UUID); err != nil {
		stopShares()
		return err
	}
	noted := b.beginRun(time.Now())
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if b.ssh("true").Run() == nil {
			return errors.Join(noted, b.setup(), b.startWatch())
		}
		if on, err := b.Running(); err != nil {
			return err
		} else if !on {
			return errors.New("the VM stopped while starting")
		}
	}
	return fmt.Errorf("the VM is on but does not answer, look at the screen of %s in virt-manager", b.VMName())
}

// Stop shuts the box down. If Claude is in the middle of something, it goes on
// after the next start.
func (b *Box) Stop() error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return b.shutDown(b.working())
}

// stopAtLimit is for the daily limit. By then, Claude has saved its work and
// stopped, but goOn says whether it was in the middle of something before.
func (b *Box) stopAtLimit(goOn bool) error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return b.shutDown(goOn)
}

// shutDown stops the box cleanly, or switches it off if that takes too long.
// The caller holds the lock.
func (b *Box) shutDown(goOn bool) error {
	if on, err := b.Running(); err != nil {
		return err
	} else if !on {
		return fmt.Errorf("%q is not running", b.Name)
	}
	// Repeat the request, because a VM that is still booting ignores it.
	for range 6 {
		virsh("shutdown", b.UUID) // if this fails, powerOff reports why
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if on, err := b.Running(); err != nil {
				return err
			} else if !on {
				// Being switched off looks like an interruption in the log.
				return errors.Join(b.stillRuns(time.Now()), b.setWorking(goOn))
			}
		}
	}
	return errors.Join(b.powerOff(), b.stillRuns(time.Now()), b.setWorking(goOn))
}

// StopAll shuts down all running boxes at the same time and returns their
// names.
func StopAll() ([]string, error) {
	boxes, err := List()
	if err != nil {
		return nil, err
	}
	names := []string{}
	results := make(chan error)
	for _, b := range boxes {
		on, runErr := b.Running()
		if runErr != nil {
			err = errors.Join(err, runErr)
		}
		if on {
			names = append(names, b.Name)
			go func() {
				stopErr := b.Stop()
				if stopErr != nil {
					stopErr = fmt.Errorf("%s: %w", b.Name, stopErr)
				}
				results <- stopErr
			}()
		}
	}
	for range names {
		err = errors.Join(err, <-results)
	}
	return names, err
}

// powerOff is like pulling the plug. It does nothing if the box is off.
func (b *Box) powerOff() error {
	on, err := b.Running()
	if err != nil || !on {
		return err
	}
	_, err = virsh("destroy", b.UUID) // only switches the VM off, despite its name
	return err
}

// forget removes the VM and its filter from libvirt.
func (b *Box) forget() error {
	if known, err := lists(b.UUID, "list", "--all", "--uuid"); err != nil {
		return err
	} else if known {
		if _, err := virsh("undefine", b.UUID); err != nil {
			return err
		}
	}
	known, err := lists(b.UUID, "nwfilter-list")
	if err != nil || !known {
		return err
	}
	_, err = virsh("nwfilter-undefine", b.UUID)
	return err
}

// OpenPort lets the box reach this TCP port on the internet, at once if it is
// running.
func (b *Box) OpenPort(port int) error {
	if port < 1 || port > 65535 {
		return errors.New("a port is a number from 1 to 65535")
	}
	return b.changePorts(func(ports []int) ([]int, error) {
		if slices.Contains(ports, port) {
			return nil, fmt.Errorf("port %d is already open", port)
		}
		ports = append(ports, port)
		slices.Sort(ports)
		return ports, nil
	})
}

// ClosePort takes that back.
func (b *Box) ClosePort(port int) error {
	return b.changePorts(func(ports []int) ([]int, error) {
		i := slices.Index(ports, port)
		if i < 0 {
			return nil, fmt.Errorf("port %d is not open", port)
		}
		return slices.Delete(ports, i, i+1), nil
	})
}

func (b *Box) changePorts(change func([]int) ([]int, error)) error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	ports, err := change(slices.Clone(b.Ports))
	if err != nil {
		return err
	}
	on, err := b.Running()
	if err != nil {
		return err
	}
	before := b.Ports
	b.Ports = ports
	if on { // otherwise Start does it
		if err := b.define("nwfilter-define", "filter"); err != nil {
			b.Ports = before
			return err
		}
	}
	return b.save()
}
