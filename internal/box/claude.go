package box

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/daum3ns/throwbox/prompts"
)

// The login token is stored in the keychain of the desktop, such as KWallet
// or GNOME Keyring, through the command secret-tool.

var tokenPattern = regexp.MustCompile(`^sk-ant-oat01-[A-Za-z0-9_-]{20,}$`)

// SaveToken stores the token that "claude setup-token" printed.
func SaveToken(token string) error {
	token = strings.TrimSpace(token)
	if !tokenPattern.MatchString(token) {
		return errors.New(`this is not a complete token from "claude setup-token" (it starts with sk-ant-oat01-)`)
	}
	_, err := secretTool(token, "store", "--label=Throwbox: Claude login")
	return err
}

// DeleteToken removes the token from the keychain. It stays valid, though.
func DeleteToken() error {
	_, err := secretTool("", "clear")
	return err
}

func loadToken() (string, error) {
	token, err := secretTool("", "lookup")
	if err != nil {
		return "", err
	}
	if !tokenPattern.MatchString(token) {
		return "", errors.New("you are not logged in yet, please run: throwbox login")
	}
	return token, nil
}

// secretTool passes the token as input, because arguments are visible to
// other programs.
func secretTool(input string, args ...string) (string, error) {
	cmd := exec.Command("secret-tool", append(args, "application", "throwbox")...)
	cmd.Stdin = strings.NewReader(input)
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("secret-tool is missing, please install libsecret")
	}
	// Without a message, it only did not find anything.
	if err != nil && problem.Len() > 0 {
		return "", fmt.Errorf("keychain: %s", strings.TrimSpace(problem.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// claudeSetup prepares the box for Claude. /run is kept in memory only, so the
// token never reaches the disk of the box.
const claudeSetup = `set -e
umask 077
sudo install -d -o claude -g claude -m 700 /run/throwbox
# Claude may be starting right now, so no file is ever empty or half written.
save() { cat > "/run/throwbox/$1.new" && mv "/run/throwbox/$1.new" "/run/throwbox/$1"; }
printf %%s %s | save token
printf %%s %s | save prompt.md
task=%s
[ -z "$task" ] || printf %%s "$task" | save task
save start.sh <<'END'
cd ~/work
export CLAUDE_CODE_OAUTH_TOKEN=$(cat /run/throwbox/token)
options=(--dangerously-skip-permissions --append-system-prompt-file /run/throwbox/prompt.md)
if ls ~/.claude/projects/-home-claude-work/*.jsonl > /dev/null 2>&1; then
    options+=(--continue)
fi
if mv /run/throwbox/task /run/throwbox/task.given 2> /dev/null; then # only once
    options+=(-- "$(cat /run/throwbox/task.given)")
fi
exec claude "${options[@]}"
END

# Skip the questions of the first start.
mkdir -p ~/work ~/.claude
[ -e ~/.claude/settings.json ] || echo '{"skipDangerousModePermissionPrompt": true}' > ~/.claude/settings.json
[ -e ~/.claude.json ] || echo '{"hasCompletedOnboarding": true, "projects": {"/home/claude/work": {"hasTrustDialogAccepted": true}}}' > ~/.claude.json
[ -e ~/.tmux.conf ] || cat > ~/.tmux.conf <<'END'
set -g default-terminal tmux-256color
set -as terminal-features ',*:RGB'
set -g escape-time 10
set -g history-limit 50000
set -g mouse on
set -g focus-events on
set -g status-left ' #H '
set -g status-left-length 45
set -g status-right ' Ctrl-b d: leave, Claude keeps working '
set -g status-right-length 45
set -g window-status-current-format ''
set -g status-style 'bg=default,fg=colour245'
END
`

// session opens or joins the terminal session that Claude runs in. tmux keeps
// it going when nobody is connected.
const session = "LANG=C.UTF-8 tmux new-session -A -s claude"

// LoggedIn returns an error if there is no token yet.
func LoggedIn() error {
	_, err := loadToken()
	return err
}

// Claude opens Claude Code in the terminal. It keeps working when the terminal
// is closed, and the next call shows it again.
func (b *Box) Claude() error {
	unlock, err := b.lock() // waits until a start is finished
	if err != nil {
		return err
	}
	if b.Waiting {
		_, err = b.begin()
	}
	if err == nil {
		err = b.prepareClaude("")
	}
	unlock()
	if err != nil {
		return err
	}
	return b.terminal("-t", session+" bash /run/throwbox/start.sh")
}

// Start switches the box on. Claude begins with its start instructions, or goes
// on with its work if the last stop interrupted it. It reports whether it works.
func (b *Box) Start() (working bool, err error) {
	unlock, err := b.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	if b.nextMessage() != "" {
		if err := LoggedIn(); err != nil {
			return false, err
		}
	}
	if err := b.start(); err != nil {
		return false, err
	}
	return b.begin()
}

// begin gives Claude its next message. The caller holds the lock, so the start
// instructions are never lost or given twice, no matter who comes first:
// "start", or "attach" from a page that is already open.
func (b *Box) begin() (working bool, err error) {
	message := b.nextMessage()
	if message == "" || b.ssh("tmux has-session -t claude").Run() == nil {
		message = "" // nothing to say, or Claude is already at it
	} else {
		if err := b.prepareClaude(message); err != nil {
			return false, err
		}
		if out, err := b.ssh(session + " -d -x 120 -y 40 bash /run/throwbox/start.sh").CombinedOutput(); err != nil {
			return false, fmt.Errorf("could not start Claude: %w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	if b.Waiting {
		b.Waiting = false
		err = b.save()
	}
	return message != "", err
}

func (b *Box) prepareClaude(task string) error {
	if err := b.mustRun(); err != nil {
		return err
	}
	token, err := loadToken()
	if err != nil {
		return err
	}
	setup := b.ssh("bash", "-s")
	setup.Stdin = strings.NewReader(fmt.Sprintf(claudeSetup, bashQuote(token), bashQuote(prompts.Base), bashQuote(task)))
	if out, err := setup.CombinedOutput(); err != nil {
		return fmt.Errorf("could not prepare the box: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func bashQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
