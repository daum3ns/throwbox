# Throwbox

Run Claude Code in disposable virtual machines, so it can work on its own
without touching your computer.

**Status:** early development. Boxes can be created and used, but they have no
internet access and no Claude login yet.

## Install

You need a Linux PC with KVM, Go 1.24 or newer, and make.

    git clone <repo>
    cd throwbox
    make
    sudo make install
    throwbox

`tbox` is a short name for `throwbox`. `sudo make uninstall` removes the program again.

## Boxes

    throwbox new "my fun project"
    throwbox list
    throwbox attach "my fun project"
    throwbox stop "my fun project"
    throwbox delete "my fun project"

Each box is a folder in `~/throwboxes` with an `inbox`, an `outbox` and the disk
of its virtual machine. Deleting a box asks whether to keep the outbox. Build the
base image first, see below.

## Base image

    make image

This downloads Debian 13, installs the tools from `image/packages.txt` and
Claude Code in a temporary VM, and saves the result in
`~/.local/share/throwbox/`. It needs QEMU and xorriso. On Arch:

    sudo pacman -S qemu-base libisoburn openssh

Add your own Debian packages to `image/packages.txt`.

## Development

    make test      run the tests
    make test-e2e  test with a real box, needs the base image
    make check     check formatting and common mistakes

`docs/mockup.html` shows the planned interface with sample data. Open it in a
browser.

## License

MIT, see `LICENSE`.
