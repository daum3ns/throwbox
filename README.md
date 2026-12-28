# Throwbox

Run Claude Code in disposable virtual machines, so it can work on its own
without touching your computer.

**Status:** early development. Only the basic program exists so far; it cannot
create boxes yet.

## Install

You need a Linux PC with KVM, Go 1.24 or newer, and make.

    git clone <repo>
    cd throwbox
    make
    sudo make install
    throwbox

`tbox` is a short name for `throwbox`. `sudo make uninstall` removes the program again.

## Base image

    make image

This downloads Debian 13, installs the tools from `image/packages.txt` and
Claude Code in a temporary VM, and saves the result in
`~/.local/share/throwbox/`. It needs QEMU and xorriso. On Arch:

    sudo pacman -S qemu-base libisoburn

Add your own Debian packages to `image/packages.txt`.

## Development

    make test     run the tests
    make check    check formatting and common mistakes

`docs/mockup.html` shows the planned interface with sample data. Open it in a
browser.

## License

MIT, see `LICENSE`.
