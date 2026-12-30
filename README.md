# Throwbox

Run Claude Code in disposable virtual machines, so it can work on its own
without touching your computer.

![The dashboard of Throwbox: two running boxes with CPU, RAM, tokens and their
win conditions, and two stopped ones](docs/screenshot.png)

- **Every box is a virtual machine** that you can throw away.
- **Claude works without asking**, until your win condition is met.
- **An inbox and an outbox** exchange files with your computer.
- **Your computer and home network** stay out of reach.
- **A daily token limit** stops a box in time, and a notification tells you when
  Claude is done.

Use it in the browser or on the command line. It is at an early stage and only
tested on Arch Linux so far.

## Requirements

A Linux PC with virtualization (KVM), a Claude subscription, and these packages:

| System | Command |
|---|---|
| Arch | `sudo pacman -S --needed go make qemu-base libvirt dnsmasq iptables virtiofsd libisoburn openssh curl libsecret libnotify` |
| Debian, Ubuntu | `sudo apt install golang-go make qemu-system-x86 qemu-utils libvirt-daemon-system libvirt-clients dnsmasq-base virtiofsd xorriso openssh-client curl libsecret-tools libnotify-bin` |
| Fedora | `sudo dnf install golang make qemu-kvm qemu-img libvirt virtiofsd xorriso openssh-clients curl libsecret libnotify` |

Start libvirt and allow your user to use it, then log out and in again:

    sudo systemctl enable --now libvirtd.socket
    sudo usermod -aG libvirt $USER

With the `ufw` firewall, also let the boxes through:

    sudo ufw route allow in on throwbox0 comment 'Throwbox boxes'

## Install

    git clone https://github.com/daum3ns/throwbox.git
    cd throwbox
    make
    sudo make install
    make image        # downloads about 1 GB, takes a few minutes
    throwbox

Without Go, download the `.tar.gz` file of a
[release](https://github.com/daum3ns/throwbox/releases) instead, unpack it, and
run `sudo make install` and `throwbox` in its folder.

The first start checks everything and asks for your Claude login. It also builds
the image if you left out `make image`. `sudo make uninstall` removes the program
again, but not your boxes.

## First steps

Open Throwbox from the start menu and click "New box", or:

    throwbox new snake --start "Build a snake game as one HTML file" \
        --win "All tests pass, and the game is in ~/outbox"
    throwbox attach snake    # watch Claude, leave with Ctrl-b d
    throwbox open snake      # the results
    throwbox delete snake

`tbox` is a short name for `throwbox`, and `throwbox --help` lists all commands.

## Good to know

- A box can send everything inside it to any server on the internet. Do not give
  it files that must stay secret.
- Look at files from the outbox before you run them.
- Claude can use up a lot of your plan without you watching. Set a daily limit.

More: [how to use it](docs/usage.md) and [how it protects you](docs/security.md).

## Development

`make test` runs the tests, `make test-e2e` tests with real boxes, and
`make check` looks for common mistakes. Throwbox is written in Go without
dependencies; the page in `internal/gui/web` needs no build step.

MIT license. Throwbox includes xterm.js and the letters of its logo from the
font Saira Stencil One, see `docs/licenses`.
