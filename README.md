# Claudbox

Run Claude Code in disposable virtual machines, so it can work on its own
without touching your computer.

**Status:** early development. Only the basic program exists so far; it cannot
create boxes yet.

## Install

You need a Linux PC with KVM, Go 1.24 or newer, and make.

    git clone <repo>
    cd claudbox
    make
    sudo make install
    claudbox

`sudo make uninstall` removes the program again.

## Development

    make test     run the tests
    make check    check formatting and common mistakes

`docs/mockup.html` shows the planned interface with sample data. Open it in a
browser.

## License

MIT, see `LICENSE`.
