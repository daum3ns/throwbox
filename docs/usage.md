# How to use Throwbox

Everything works in the browser and on the command line. The page only runs these
commands, and shows them at the bottom.

## Boxes

    throwbox new "my game"              # create and start a box
    throwbox list
    throwbox attach "my game"           # Claude
    throwbox shell "my game"            # a normal shell
    throwbox stop "my game"             # or: throwbox stop --all
    throwbox start "my game"
    throwbox delete "my game"           # asks whether to keep the outbox

Claude works without permission prompts. Leave it with Ctrl-b and then d, or
close the terminal: it keeps working, and `attach` shows it again. If you stop a
box while Claude is working, it goes on by itself after `start`.

When you close the page, its server ends after half a minute. Boxes keep running.

With `virt-manager`, a double click on `throwbox-NAME` opens the screen of a box.

## Files

Each box is a folder in `~/throwboxes`, with two subfolders that are shared live:

- `inbox`: files for Claude. The box can only read them.
- `outbox`: files from Claude.

Drop files on the page, use the folders directly, or:

    throwbox put "my game" idea.md
    throwbox open "my game"             # the outbox, in your file manager

## Start instructions and win condition

    throwbox new "my game" --put idea.md --start "Read idea.md and build it" \
        --win "All tests pass, and the game is in ~/outbox"

Claude begins with the start instructions at once, and works until the win
condition is met. A second model checks it after every turn, using Claude Code's
`/goal`. It only sees what Claude shows and tests nothing itself, so name
something that Claude can demonstrate.

You get a notification when the condition is met, or when Claude stops for
another reason. The list shows `[ ]` or `[x]`.

To read both texts again, click "Instructions" on the page of the box, or run
`throwbox show "my game"`.

## Usage and daily limit

    throwbox usage
    throwbox limit "my game" 500k       # per day; also: new --limit 500k
    throwbox limit --all 2M             # for all boxes together
    throwbox limit "my game" off

You get a notification at 80 percent. At the limit, Claude has up to 5 minutes to
commit its work and write a summary, then the box shuts down. It can start again
the next day, or when you raise the limit.

The numbers are an estimate from Claude Code's logs, where cached tokens count as
a tenth. They cannot tell how much of your Claude plan is left.

## Ports

At first, a box can only use port 443. That is enough for websites, `apt`, `pip`,
`npm` and `git` over HTTPS. If Claude needs another port, it tells you.

    throwbox port list "my game"
    throwbox port open "my game" 22
    throwbox port close "my game" 22

Changes work at once.

## Login

    claude setup-token
    throwbox login
    throwbox logout

The setup already asks for the login. `throwbox setup` runs it again.

## Base image

Every box is a thin copy of the base image. Build a new one to update Claude Code
and Debian:

    throwbox image

Boxes that exist keep their old image. To add your own Debian packages, edit
`image/packages.txt` and run `make image`.
