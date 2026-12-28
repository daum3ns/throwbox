# Throwbox

Run Claude Code in disposable virtual machines, so it can work on its own
without touching your computer.

**Status:** early development. Boxes can be created and used, and they reach
the internet. Claude is not logged in yet.

## Requirements

A Linux PC with virtualization (KVM) enabled, and these packages:

| System | Command |
|---|---|
| Arch | `sudo pacman -S --needed go make qemu-base libvirt dnsmasq iptables virtiofsd libisoburn openssh` |
| Debian, Ubuntu | `sudo apt install golang-go make qemu-system-x86 qemu-utils libvirt-daemon-system libvirt-clients dnsmasq-base virtiofsd xorriso openssh-client` |
| Fedora | `sudo dnf install golang make qemu-kvm qemu-img libvirt virtiofsd xorriso openssh-clients` |

Go must be version 1.24 or newer. Then start libvirt, and allow your user to
use it:

    sudo systemctl enable --now libvirtd.socket
    sudo usermod -aG libvirt $USER

Log out and in again afterwards. Members of the `libvirt` group can control all
virtual machines, which is almost as powerful as being root.

`virt-manager` is optional. It lists your boxes as `throwbox-NAME`, and a double
click opens the screen of a box, already logged in.

If you use the `ufw` firewall, let the boxes through once. Throwbox still
decides what each box may reach:

    sudo ufw route allow in on throwbox0 comment 'Throwbox boxes'

So far Throwbox is only tested on Arch Linux.

## Install

    git clone <repo>
    cd throwbox
    make
    sudo make install
    throwbox

`tbox` is a short name for `throwbox`. `sudo make uninstall` removes the program
again.

## Boxes

    throwbox new "my fun project"
    throwbox list
    throwbox attach "my fun project"
    throwbox stop "my fun project"
    throwbox delete "my fun project"

Each box is a folder in `~/throwboxes`. Use two of its subfolders to exchange
files. They are shared live, so changes show up on the other side at once:

- `inbox`: files for Claude. The box can only read them.
- `outbox`: files from Claude. Look at them before you run anything from there.

Deleting a box asks whether to keep the outbox. Build the base image first, see
below.

## Internet access

A box may only use the ports you open for it. At first that is 443, which is
enough for websites, `apt`, `pip`, `npm` and `git` over HTTPS.

    throwbox port list "my fun project"
    throwbox port open "my fun project" 22
    throwbox port close "my fun project" 22

Changes work at once, also while the box is running. If Claude needs another
port, it tells you which one and why.

```mermaid
flowchart LR
    subgraph pc["Your computer"]
        you["You"]
        subgraph box["Box (virtual machine)"]
            claude["Claude, git, apt, pip ..."]
        end
        filter{"Filter for<br>this box"}
        network["libvirt network<br>throwbox0"]
        home["Your computer, home<br>network, other boxes"]
    end
    internet(["Internet"])
    you -- "throwbox attach<br>(SSH over vsock)" --> claude
    claude -- "all traffic" --> filter
    filter -- "open ports" --> network --> internet
    filter -. "always blocked" .-> home
```

- **The filter** belongs to libvirt and runs on your computer. Not even root in
  the box can change it.
- **Always blocked:** your computer, your home network, other boxes, and IPv6.
  Opening a port does not change that.
- **`throwbox attach`** does not use the network. It runs over vsock, a direct
  line between a virtual machine and its host, so it works without any open port.

The filter knows ports, not websites. **A box can send everything inside it to
any server on the internet**, so do not give it files that must stay secret.

## Base image

    make image

This downloads Debian 13, installs the tools from `image/packages.txt` and
Claude Code in a temporary VM, and saves the result in
`~/.local/share/throwbox/`.

Add your own Debian packages to `image/packages.txt`.

## Development

    make test      run the tests
    make test-e2e  test with a real box, needs the base image
    make check     check formatting and common mistakes

`docs/mockup.html` shows the planned interface with sample data. Open it in a
browser.

## License

MIT, see `LICENSE`.
