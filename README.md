# Throwbox

Run Claude Code in disposable virtual machines, so it can work on its own
without touching your computer.

**Status:** early development. It works, but networks between boxes are still
missing.

## Requirements

A Linux PC with virtualization (KVM) enabled, and these packages:

| System | Command |
|---|---|
| Arch | `sudo pacman -S --needed go make qemu-base libvirt dnsmasq iptables virtiofsd libisoburn openssh libsecret libnotify` |
| Debian, Ubuntu | `sudo apt install golang-go make qemu-system-x86 qemu-utils libvirt-daemon-system libvirt-clients dnsmasq-base virtiofsd xorriso openssh-client libsecret-tools libnotify-bin` |
| Fedora | `sudo dnf install golang make qemu-kvm qemu-img libvirt virtiofsd xorriso openssh-clients libsecret libnotify` |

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

    git clone https://github.com/daum3ns/throwbox.git
    cd throwbox
    make
    sudo make install
    throwbox

The first start leads you through the setup: it checks the requirements above,
builds the base image and asks for your Claude login. Throwbox is also in the
start menu now.

`tbox` is a short name for `throwbox`. `sudo make uninstall` removes the program
again.

## Login

Throwbox uses your Claude subscription. Create a token for it, and store it in
the keychain of your desktop:

    claude setup-token
    throwbox login

The setup already asks for it, so you need this only to change the login.

A box gets the token when you open Claude in it, and keeps it only in memory.
Claude can read it there, though. If you ever suspect that it leaked, revoke it
in your Claude account; deleting the box is not enough. `throwbox logout`
removes it from the keychain.

## In the browser

    throwbox

This opens Throwbox in your browser, with Claude's terminal on the page of each
box. Drop files on the inbox to copy them there. Only your computer can reach
the page, and only the browser window that was opened with it. The page runs the
same commands as described below and shows them at the bottom. When you close the
page, its server ends after half a minute. Your boxes keep running.

## Boxes

    throwbox new "my fun project"
    throwbox list
    throwbox attach "my fun project"    # Claude
    throwbox shell "my fun project"     # a normal shell
    throwbox put "my fun project" a.md  # copy a file into the inbox
    throwbox open "my fun project"      # the results, in your file manager
    throwbox stop "my fun project"      # or: throwbox stop --all
    throwbox delete "my fun project"

Claude can also start by itself and work until a condition is met:

    throwbox new snake --start "Build a snake game as one HTML file" \
        --win "All tests pass, and the game is in ~/outbox"

Add `--put idea.md` to copy a file into the inbox before Claude begins.

A second model checks the win condition after every turn, using Claude Code's
`/goal`. It only sees what Claude shows and tests nothing itself, so name
something that Claude can demonstrate. You get a desktop notification when the
condition is met, or when Claude stops for another reason. `throwbox list` shows
the condition too. A goal can use a lot of your Claude limit.

Claude works without permission prompts, because the box is its fence. Leave it
with Ctrl-b and then d, or just close the terminal: it keeps working, and
`attach` shows it again. If you
stop a box while Claude is working, it goes on by itself after `throwbox start`.

Each box is a folder in `~/throwboxes`. Use two of its subfolders to exchange
files. They are shared live, so changes show up on the other side at once:

- `inbox`: files for Claude. The box can only read them.
- `outbox`: files from Claude. Look at them before you run anything from there.

Deleting a box asks whether to keep the outbox. Build the base image first, see
below.

## Usage and daily limit

    throwbox usage                            # tokens per box
    throwbox limit "my fun project" 500k      # per day, for this box
    throwbox limit --all 2M                   # for all boxes together
    throwbox limit "my fun project" off

`throwbox new` takes `--limit 500k` as well. You get a notification at 80
percent. At the limit, Claude is asked to commit its work and to write a summary,
for at most 5 minutes. Then the box shuts down. Nothing is lost, and it can start
again the next day, or when you raise the limit.

This is a brake, not an exact limit. The numbers come from Claude Code's logs
inside the box, cached tokens count as a tenth, and saving the work needs some
tokens too. They cannot tell how much of your Claude plan is left.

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
- **`throwbox attach`** and `shell` do not use the network. They run over vsock,
  a direct line between a virtual machine and its host, so they work without any
  open port.

The filter knows ports, not websites. **A box can send everything inside it to
any server on the internet**, so do not give it files that must stay secret.

## Base image

    throwbox image

This builds a new base image, for example to update Claude Code. Boxes that exist
keep the one they were made from. It downloads Debian 13, installs Claude Code
and the tools from `image/packages.txt` in a temporary VM, and saves the result
in `~/.local/share/throwbox/`.

To add your own Debian packages, edit `image/packages.txt` and run `make image`.

## Development

    make test      run the tests
    make test-e2e  test with a real box, needs the base image
    make check     check formatting and common mistakes

`docs/mockup.html` shows the planned interface with sample data. The real one is
in `internal/gui/web`: plain HTML, CSS and JavaScript, without a build step.

## License

MIT, see `LICENSE`. It includes xterm.js, which is MIT as well, see
`internal/gui/web/xterm`.
