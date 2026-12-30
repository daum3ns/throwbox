package box

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unicode"
)

//go:embed watch.py
var watchScript string

// patience is how long Claude must be quiet before it counts as stopped.
const patience = 20 * time.Second

// Goal is what Claude works towards. It is stored in goal.json.
type Goal struct {
	Text string `json:"text"` // short, to show it
	Full string `json:"full"` // as Claude knows it
	Met  bool   `json:"met"`
}

// Goal returns the last goal, or nil if there never was one.
func (b *Box) Goal() *Goal {
	data, err := os.ReadFile(b.path("goal.json"))
	goal := &Goal{}
	if err != nil || json.Unmarshal(data, goal) != nil {
		if b.Win == "" {
			return nil
		}
		return &Goal{Text: clean(b.Win, 200)}
	}
	return goal
}

// event is one line from watch.py.
type event struct {
	Event   string `json:"event"`
	Old     bool   `json:"old"` // happened before the box was started
	Goal    string `json:"goal"`
	Text    string `json:"text"`
	Failed  bool   `json:"failed"`
	Watched bool   `json:"watched"` // Claude is open in a terminal
	Usage   Usage  `json:"usage"`
}

// Watch is the background process of a running box. It notices what Claude
// does and tells the user. It ends when the box is off.
func (b *Box) Watch() error {
	w := &watcher{id: b.ID, now: time.Now, notify: notify, save: (*Box).saveWork, stop: (*Box).stopAtLimit}
	for {
		cmd := b.ssh("python3", "-u", "-", "/home/claude/.claude/projects/-home-claude-work",
			fmt.Sprint(patience.Seconds()))
		cmd.Stdin, cmd.Stderr = strings.NewReader(watchScript), os.Stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		w.follow(out)
		cmd.Wait()
		if on, err := b.Running(); err != nil || !on {
			return err
		}
		time.Sleep(time.Second) // then connect again
	}
}

// watcher remembers what Watch needs between two events. Tests replace the
// functions.
type watcher struct {
	id     string
	warned string    // the day of the last warning about the limit
	saving time.Time // since when Claude saves its work before the box stops
	now    func() time.Time
	notify func(title, body string) error
	save   func(*Box) error
	stop   func(b *Box, goOn bool) error
	goOn   bool // Claude was working when the limit was reached
}

// saveTime is how long Claude may take to save its work at the limit.
const saveTime = 5 * time.Minute

// follow handles events until the connection ends.
func (w *watcher) follow(events io.Reader) {
	lines := bufio.NewScanner(events)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var e event
		if json.Unmarshal(lines.Bytes(), &e) != nil {
			continue
		}
		if err := w.on(e); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}

func (w *watcher) on(e event) error {
	b, err := load(w.id) // again each time, because the limit may have changed
	if err != nil {
		return err
	}
	if err := b.stillRuns(w.now()); err != nil {
		return err
	}
	if e.Usage != nil {
		if err := b.addUsage(e.Usage); err != nil {
			return err
		}
	}
	title, body, err := b.handle(e)
	if !w.saving.IsZero() && e.Event == "stopped" {
		title = "" // this is about the limit now, see below
	}
	if title != "" {
		err = errors.Join(err, w.notify(title, body))
	}
	return errors.Join(err, w.checkLimit(b, e))
}

// checkLimit warns at 80 percent. At the limit, it lets Claude save its work
// and then stops the box.
func (w *watcher) checkLimit(b *Box, e event) error {
	budget, err := b.Budget(w.now())
	if err != nil {
		return err
	}
	switch {
	case !w.saving.IsZero():
		if e.Event != "stopped" && w.now().Sub(w.saving) < saveTime {
			return nil
		}
		return errors.Join(w.stop(b, w.goOn), w.notify(b.Name+": stopped at the daily limit",
			budget.String()+"\nIt can start again tomorrow, or when you raise the limit."))
	case budget.Reached():
		w.saving, w.goOn = w.now(), b.working()
		err := w.notify(b.Name+": daily limit reached", "Claude saves its work, then the box shuts down.")
		if saveErr := w.save(b); saveErr != nil { // nothing to wait for
			w.saving = w.now().Add(-saveTime)
		}
		return err
	case budget.Near() && w.warned != w.now().Format(time.DateOnly):
		w.warned = w.now().Format(time.DateOnly)
		return w.notify(b.Name+": 80% of the daily limit", budget.String())
	}
	return nil
}

// saveScript types into Claude's terminal: it interrupts Claude, clears the
// goal, which would keep it working, and asks it to save.
const saveScript = `set -e
send() { tmux send-keys -t claude "$@"; sleep 1; }
tmux has-session -t claude
send Escape
send C-u
send -l "/goal clear"
send Enter
send -l "The daily token limit is reached and this box shuts down in a few minutes. Save your work now: commit all changes, and write into ~/outbox/summary.md what is done and what is still open. Then stop."
send Enter
`

func (b *Box) saveWork() error {
	cmd := b.ssh("bash", "-s")
	cmd.Stdin = strings.NewReader(saveScript)
	return cmd.Run()
}

// handle stores what is worth keeping, and returns a message for the user if
// there is one.
func (b *Box) handle(e event) (title, body string, err error) {
	switch e.Event {
	case "working":
		return "", "", b.setWorking(true)
	case "idle":
		return "", "", b.setWorking(false)
	case "goal":
		return "", "", b.saveGoal(e.Goal, false)
	case "met":
		err := errors.Join(b.saveGoal(e.Goal, true), b.setWorking(false))
		if e.Old {
			return "", "", err
		}
		return b.Name + ": win condition met", b.goalText(e.Goal) + "\n" + b.Outbox(), err
	case "stopped":
		if err := b.setWorking(false); err != nil {
			return "", "", err
		}
		goal := b.Goal()
		switch {
		case e.Watched:
			return "", "", nil
		case e.Failed:
			return b.Name + ": Claude stopped with an error", clean(e.Text, 200), nil
		case goal != nil && !goal.Met:
			return b.Name + ": Claude stopped, the win condition is not met", clean(e.Text, 200), nil
		}
		return b.Name + ": Claude is finished", clean(e.Text, 200) + "\n" + b.Outbox(), nil
	}
	return "", "", nil
}

// goalText shows the win condition as the user wrote it, without the start
// instructions.
func (b *Box) goalText(goal string) string {
	if b.Win != "" && "/goal "+goal == b.task() {
		goal = b.Win
	}
	return clean(goal, 200)
}

func (b *Box) saveGoal(goal string, met bool) error {
	return writeJSON(b.path("goal.json"), Goal{b.goalText(goal), goal, met})
}

// clean makes text from the box safe to show: one line, without control
// characters, and not too long.
func clean(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	if runes := []rune(s); len(runes) > limit {
		s = string(runes[:limit-1]) + "…"
	}
	return s
}

// notify shows a message on the desktop. Desktops understand some HTML in the
// text, so it is escaped.
func notify(title, body string) error {
	out, err := exec.Command("notify-send", "--app-name=Throwbox", "--icon=throwbox",
		"--", title, html.EscapeString(body)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("notify-send: %w: %s", err, out)
	}
	return nil
}

// Executable finds this program, to start it again. It refuses test programs:
// they would run their tests over and over.
func Executable() (string, error) {
	path, err := os.Executable()
	if err == nil && strings.HasSuffix(path, ".test") {
		err = errors.New("a test program must not start itself")
	}
	return path, err
}

var executable = Executable // tests use a stand-in

// startWatch starts Watch in the background.
func (b *Box) startWatch() error {
	self, err := executable()
	if err != nil {
		return err
	}
	log, err := os.Create(b.path("watch.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(self, "watch", b.Name)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // closing the terminal does not stop it
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Whether Claude is in the middle of something is kept in working.json. It
// stays there when the box stops, so that Claude can go on afterwards.
func (b *Box) working() bool {
	working := false
	if data, err := os.ReadFile(b.path("working.json")); err == nil {
		json.Unmarshal(data, &working)
	}
	return working
}

func (b *Box) setWorking(working bool) error { return writeJSON(b.path("working.json"), working) }

// nextMessage is what Claude gets when the box starts: its start instructions,
// or a request to go on if it was interrupted. If it was finished, or waited
// for the user, there is no message.
func (b *Box) nextMessage() string {
	if b.Waiting {
		return b.task()
	}
	if !b.working() {
		return ""
	}
	if goal := b.Goal(); goal != nil && !goal.Met && goal.Full != "" {
		return "/goal " + goal.Full
	}
	return "The box was restarted. Continue where you left off."
}

// maxGoal is a limit of Claude Code.
const maxGoal = 4000

// task is the first message for Claude, or "" if the user wants to start.
func (b *Box) task() string {
	switch {
	case b.Win == "":
		return b.Instructions
	case b.Instructions == "":
		return "/goal " + b.Win
	}
	return "/goal " + b.Instructions + "\n\nDone when: " + b.Win
}

func (b *Box) checkTask() error {
	if b.Win != "" && len([]rune(strings.TrimPrefix(b.task(), "/goal "))) > maxGoal {
		return errors.New("start instructions and win condition are too long, together at most 4000 characters; put details into a file in the inbox")
	}
	return nil
}
