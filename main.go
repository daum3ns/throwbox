// Throwbox runs Claude Code in disposable virtual machines.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/daum3ns/throwbox/image"
	"github.com/daum3ns/throwbox/internal/box"
	"github.com/daum3ns/throwbox/internal/gui"
	"github.com/daum3ns/throwbox/internal/setup"
)

// version is set by the Makefile.
var version = "dev"

const usage = `Throwbox runs Claude Code in disposable virtual machines.

Usage:
  throwbox                                 open Throwbox in the browser
  throwbox setup                           prepare this PC, once
  throwbox image                           build the base image again
  throwbox login                           store your Claude login, once
  throwbox logout                          remove it again
  throwbox new NAME [--cpus 4] [--ram 4]   create and start a box
      --start TEXT                         Claude begins with this at once
      --win TEXT                           Claude works until this is met
      --limit 500k                         tokens per day, see below
      --put FILE                           copy this into the inbox first; can be
                                           used several times
      --later                              only create it, "start" begins
  throwbox list [--json]                   show all boxes
  throwbox show NAME                       its start instructions and win condition
  throwbox start NAME                      switch a box on; Claude goes on if it was
                                           interrupted
  throwbox stop NAME                       shut a box down, its disk stays
  throwbox stop --all                      shut all boxes down
  throwbox attach NAME                     open Claude in a box
  throwbox shell NAME [COMMAND]            open a shell in a box
  throwbox put NAME FILE                   copy a file into the inbox
  throwbox open NAME                       show the outbox in the file manager
  throwbox stats [--json]                  CPU and RAM of running boxes
  throwbox usage [--json]                  tokens per box
  throwbox limit NAME 500k                 stop the box at this many tokens a day
  throwbox limit --all 2M                  the same for all boxes together
      off instead of a number              no limit
  throwbox delete NAME                     delete a box forever
      --keep-outbox or --drop-outbox       do not ask about the outbox
      --yes                                do not ask for confirmation
  throwbox port list NAME [--json]         show the ports a box may use
  throwbox port open NAME PORT             allow one more, for example 22
  throwbox port close NAME PORT
  throwbox --version
  throwbox --help

A box reaches the internet only on its open ports, at first 443 for websites.
Your own PC and home network are always blocked.

Put names with spaces in quotes: throwbox new "my fun project"
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// usageError is a mistake in how a command was typed.
type usageError struct{ message string }

func (e usageError) Error() string { return e.message }

// run executes one command and returns the exit code.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			fmt.Fprint(stdout, usage)
			return 0
		}
		args = []string{"gui"}
	}
	var err error
	switch name, args := args[0], args[1:]; name {
	case "new":
		err = cmdNew(args, stdout)
	case "list":
		err = cmdList(args, stdout)
	case "start", "stop":
		err = cmdPower(name, args, stdout)
	case "show":
		err = cmdShow(args, stdout)
	case "attach":
		err = cmdAttach(args)
	case "shell":
		err = cmdShell(args)
	case "put":
		err = cmdPut(args, stdin, stdout)
	case "open":
		err = cmdOpen(args)
	case "login":
		err = cmdLogin(args, stdin, stdout)
	case "logout":
		err = cmdLogout(args, stdout)
	case "delete":
		err = cmdDelete(args, stdin, stdout)
	case "setup":
		err = cmdSetup(args, stdin, stdout)
	case "image":
		if _, err = parse(newFlags(), args, 0); err == nil {
			err = image.Build()
		}
	case "gui":
		err = cmdGUI(args, stdout)
	case "stats":
		err = cmdStats(args, stdout)
	case "usage":
		err = cmdUsage(args, stdout)
	case "limit":
		err = cmdLimit(args, stdout)
	case "port":
		err = cmdPort(args, stdout)
	case "watch": // the background process of a running box
		err = cmdWatch(args)
	case "vsock": // used by SSH, see internal/box/ssh.go
		err = cmdVsock(args, stdin, stdout)
	case "--version", "version":
		fmt.Fprintln(stdout, "throwbox", version)
	case "--help", "-h", "help":
		fmt.Fprint(stdout, usage)
	default:
		err = usageError{fmt.Sprintf("unknown command %q", name)}
	}

	var exit *exec.ExitError
	var typo usageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit) && (args[0] == "shell" || args[0] == "attach"):
		return exit.ExitCode() // the command in the box failed, not throwbox
	case errors.As(err, &typo):
		fmt.Fprintf(stderr, "throwbox: %v\nSee \"throwbox --help\".\n", err)
		return 2
	}
	fmt.Fprintln(stderr, "throwbox:", err)
	return 1
}

// parse reads flags before and after the arguments and wants exactly n
// arguments.
func parse(flags *flag.FlagSet, args []string, n int) ([]string, error) {
	flags.SetOutput(io.Discard)
	var plain []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, usageError{err.Error()}
		}
		if args = flags.Args(); len(args) == 0 {
			break
		}
		plain, args = append(plain, args[0]), args[1:]
	}
	switch {
	case len(plain) == 0 && n > 0:
		return nil, usageError{"the name of the box is missing"}
	case len(plain) < n:
		return nil, usageError{"something is missing after the name of the box"}
	case len(plain) > n:
		return nil, usageError{fmt.Sprintf("unexpected %q (names with spaces need quotes)", plain[n])}
	}
	return plain, nil
}

func newFlags() *flag.FlagSet { return flag.NewFlagSet("", flag.ContinueOnError) }

func cmdNew(args []string, stdout io.Writer) error {
	flags := newFlags()
	cpus := flags.Int("cpus", 4, "")
	ram := flags.Int("ram", 4, "")
	start := flags.String("start", "", "")
	win := flags.String("win", "", "")
	limitText := flags.String("limit", "off", "")
	later := flags.Bool("later", false, "")
	var files []string
	flags.Func("put", "", func(file string) error {
		files = append(files, file)
		return nil
	})
	names, err := parse(flags, args, 1)
	if err != nil {
		return err
	}
	limit, err := box.ParseTokens(*limitText)
	if err != nil {
		return usageError{err.Error()}
	}
	if strings.TrimSpace(*start+*win) != "" {
		if err := box.LoggedIn(); err != nil {
			return err
		}
	}
	for _, file := range files { // before there is a box
		if err := checkFile(file); err != nil {
			return err
		}
	}
	b, err := box.Create(names[0], box.Options{CPUs: *cpus, RAM: *ram, Instructions: *start, Win: *win, Limit: limit})
	if err != nil {
		return err
	}
	for _, file := range files {
		if err := putFile(b, file, "", stdout); err != nil {
			return err
		}
	}
	if *later {
		fmt.Fprintf(stdout, "Created. Start it with: throwbox start %s\n", b.ID)
		return nil
	}
	fmt.Fprintf(stdout, "Created %q, starting it ...\n", b.Name)
	return begin(b, stdout)
}

// begin starts a box and says how to go on.
func begin(b *box.Box, stdout io.Writer) error {
	working, err := b.Start()
	if err != nil {
		return err
	}
	if working {
		fmt.Fprintf(stdout, "Claude is working. You get a notification when it is done.\nWatch it:     throwbox attach %s\n", b.ID)
	} else {
		fmt.Fprintf(stdout, "Ready.\nOpen Claude:  throwbox attach %s\n", b.ID)
	}
	fmt.Fprintf(stdout, "Results:      %s (throwbox open %s)\n", b.Outbox(), b.ID)
	return nil
}

func cmdList(args []string, stdout io.Writer) error {
	flags := newFlags()
	asJSON := flags.Bool("json", false, "")
	if _, err := parse(flags, args, 0); err != nil {
		return err
	}
	boxes, err := box.List()
	if err != nil {
		return err
	}
	type item struct {
		*box.Box
		Running bool      `json:"running"`
		State   string    `json:"state"` // running, stopped or limit reached
		Inbox   []string  `json:"inbox"`
		Outbox  []string  `json:"outbox"`
		Goal    *box.Goal `json:"goal"`
		Since   time.Time `json:"since"`       // the last start
		Seconds int       `json:"run_seconds"` // all runs together
	}
	items := []item{}
	for _, b := range boxes {
		on, err := b.Running()
		if err != nil {
			return err
		}
		state := "stopped"
		if on {
			state = "running"
		} else if budget, err := b.Budget(time.Now()); err != nil {
			return err
		} else if budget.Reached() {
			state = "limit reached"
		}
		since, total := b.Runtime(on, time.Now())
		items = append(items, item{b, on, state, b.Files("inbox"), b.Files("outbox"), b.Goal(), since, int(total.Seconds())})
	}
	if *asJSON {
		return printJSON(stdout, items)
	}
	if len(boxes) == 0 {
		fmt.Fprintln(stdout, `No boxes yet. Create one with: throwbox new "my fun project"`)
		return nil
	}
	table := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "NAME\tSTATE\tCPU\tRAM\tCREATED\tWIN CONDITION")
	for _, b := range items {
		goal := ""
		if b.Goal != nil {
			goal = "[ ] " + b.Goal.Text
			if b.Goal.Met {
				goal = "[x] " + b.Goal.Text
			}
		}
		fmt.Fprintf(table, "%s\t%s\t%d\t%d GB\t%s\t%s\n", b.Name, b.State, b.CPUs, b.RAM, b.Created.Format("2006-01-02 15:04"), goal)
	}
	return table.Flush()
}

func cmdPower(action string, args []string, stdout io.Writer) error {
	if action == "stop" && len(args) == 1 && args[0] == "--all" {
		names, err := box.StopAll()
		if err == nil && len(names) == 0 {
			fmt.Fprintln(stdout, "No box is running.")
		} else if err == nil {
			fmt.Fprintf(stdout, "Stopped: %s\n", strings.Join(names, ", "))
		}
		return err
	}
	names, err := parse(newFlags(), args, 1)
	if err != nil {
		return err
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	if action == "start" {
		return begin(b, stdout)
	}
	if err := b.Stop(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%q is stopped.\n", b.Name)
	return nil
}

func cmdShow(args []string, stdout io.Writer) error {
	names, err := parse(newFlags(), args, 1)
	if err != nil {
		return err
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	for _, part := range [][2]string{{"Start instructions", b.Instructions}, {"Win condition", b.Win}} {
		if part[1] == "" {
			part[1] = "none"
		}
		fmt.Fprintf(stdout, "%s:\n%s\n\n", part[0], part[1])
	}
	return nil
}

func cmdAttach(args []string) error {
	names, err := parse(newFlags(), args, 1)
	if err != nil {
		return err
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	return b.Claude()
}

func cmdShell(args []string) error {
	if len(args) == 0 {
		return usageError{"the name of the box is missing"}
	}
	b, err := box.Find(args[0])
	if err != nil {
		return err
	}
	return b.Shell(args[1:])
}

func cmdPut(args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags()
	as := flags.String("as", "", "") // needed if the file is "-", the standard input
	names, err := parse(flags, args, 2)
	if err != nil {
		return err
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	if names[1] != "-" {
		if err := checkFile(names[1]); err != nil {
			return err
		}
		return putFile(b, names[1], *as, stdout)
	}
	name, err := b.Put(*as, stdin)
	if err == nil {
		fmt.Fprintf(stdout, "In the inbox: %s\n", name)
	}
	return err
}

func checkFile(path string) error {
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a file", path)
	}
	return err
}

// putFile copies a file into the inbox, under another name if there is one.
func putFile(b *box.Box, path, as string, stdout io.Writer) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if as == "" {
		as = path
	}
	name, err := b.Put(as, file)
	if err == nil {
		fmt.Fprintf(stdout, "In the inbox: %s\n", name)
	}
	return err
}

func cmdOpen(args []string) error {
	names, err := parse(newFlags(), args, 1)
	if err != nil {
		return err
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	return b.OpenOutbox()
}

func cmdLogin(args []string, stdin io.Reader, stdout io.Writer) error {
	if _, err := parse(newFlags(), args, 0); err != nil {
		return err
	}
	fmt.Fprint(stdout, `Run "claude setup-token" in another terminal and log in there.
Paste the token here (it stays invisible) and press Enter: `)
	token, err := readHidden(stdin, bufio.NewReader(stdin))
	fmt.Fprintln(stdout)
	if err != nil {
		return err
	}
	if err := box.SaveToken(token); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Saved in your keychain. All boxes use this login.")
	return nil
}

func cmdLogout(args []string, stdout io.Writer) error {
	if _, err := parse(newFlags(), args, 0); err != nil {
		return err
	}
	if err := box.DeleteToken(); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Removed from your keychain. The token itself stays valid until you revoke it\nin your Claude account, and running boxes keep it until they stop.")
	return nil
}

func cmdSetup(args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags()
	check := flags.Bool("check", false, "") // only say whether it is needed
	if _, err := parse(flags, args, 0); err != nil {
		return err
	}
	lines := bufio.NewReader(stdin)
	s := setup.System{
		Problems: setup.Problems, HasImage: box.HasBaseImage, BuildImage: image.Build,
		LoggedIn: func() bool { return box.LoggedIn() == nil }, SaveToken: box.SaveToken, Firewall: setup.Firewall,
		ReadLine: func(hidden bool) (string, error) {
			if hidden {
				return readHidden(stdin, lines)
			}
			return lines.ReadString('\n')
		},
	}
	if !*check {
		return s.Run(stdout)
	}
	if !s.Ready() {
		return errors.New("please run: throwbox setup")
	}
	return nil
}

// readHidden reads one line. In a terminal, it hides what is typed.
func readHidden(stdin io.Reader, lines *bufio.Reader) (string, error) {
	stty := func(option string) error {
		cmd := exec.Command("stty", option)
		cmd.Stdin = stdin
		return cmd.Run()
	}
	if _, ok := stdin.(*os.File); ok && stty("-echo") == nil {
		defer stty("echo")
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(stop)
		go func() {
			if _, ok := <-stop; ok {
				stty("echo") // Ctrl-C must not leave the terminal silent
				os.Exit(130)
			}
		}()
	}
	line, err := lines.ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("no token was entered")
	}
	return line, nil
}

func cmdDelete(args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags()
	keep := flags.Bool("keep-outbox", false, "")
	drop := flags.Bool("drop-outbox", false, "")
	yes := flags.Bool("yes", false, "")
	names, err := parse(flags, args, 1)
	if err != nil {
		return err
	}
	if *keep && *drop {
		return usageError{"choose either --keep-outbox or --drop-outbox"}
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	files, err := b.OutboxFiles()
	if err != nil {
		return err
	}
	answers := bufio.NewScanner(stdin)
	ask := func(question string) string {
		fmt.Fprint(stdout, question)
		if !answers.Scan() {
			fmt.Fprintln(stdout)
			return ""
		}
		return strings.ToLower(strings.TrimSpace(answers.Text()))
	}

	if files > 0 && !*keep && !*drop {
		if *yes {
			return usageError{"the outbox is not empty: add --keep-outbox or --drop-outbox"}
		}
		// Only a clear no throws the files away.
		answer := ask(fmt.Sprintf("Keep the outbox (%d entries)? [Y/n] ", files))
		*keep = answer != "n" && answer != "no"
	}
	if !*yes {
		answer := ask(fmt.Sprintf("Delete %q forever? [y/N] ", b.Name))
		if answer != "y" && answer != "yes" {
			fmt.Fprintln(stdout, "Nothing was deleted.")
			return nil
		}
	}
	kept, err := b.Delete(*keep && files > 0)
	if kept != "" {
		fmt.Fprintf(stdout, "Kept the outbox in %s\n", kept)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%q is gone.\n", b.Name)
	return nil
}

func cmdVsock(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) != 1 {
		return usageError{"vsock needs an address"}
	}
	cid, err := strconv.ParseUint(args[0], 10, 32)
	if err != nil {
		return usageError{"vsock needs a number"}
	}
	return box.Connect(uint32(cid), stdin, stdout)
}

func cmdPort(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return usageError{"say what to do: port list, port open or port close"}
	}
	action, args := args[0], args[1:]
	flags, wanted, asJSON := newFlags(), 2, false
	switch action {
	case "list":
		wanted = 1
		flags.BoolVar(&asJSON, "json", false, "")
	case "open", "close":
	default:
		return usageError{fmt.Sprintf("unknown command \"port %s\"", action)}
	}
	names, err := parse(flags, args, wanted)
	if err != nil {
		return err
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	if action == "list" {
		if asJSON {
			return printJSON(stdout, b.Ports)
		}
		for _, port := range b.Ports {
			fmt.Fprintln(stdout, port)
		}
		return nil
	}
	port, err := strconv.Atoi(names[1])
	if err != nil {
		return usageError{fmt.Sprintf("%q is not a port", names[1])}
	}
	if action == "open" {
		err = b.OpenPort(port)
	} else {
		err = b.ClosePort(port)
	}
	if err == nil {
		fmt.Fprintf(stdout, "Port %d is %s for %q.\n", port, map[string]string{"open": "open", "close": "closed"}[action], b.Name)
	}
	return err
}

func printJSON(stdout io.Writer, value any) error {
	out := json.NewEncoder(stdout)
	out.SetIndent("", "  ")
	return out.Encode(value)
}

func cmdStats(args []string, stdout io.Writer) error {
	flags := newFlags()
	asJSON := flags.Bool("json", false, "")
	if _, err := parse(flags, args, 0); err != nil {
		return err
	}
	stats, err := box.AllStats()
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(stdout, stats)
	}
	table := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "NAME\tCPU\tRAM")
	for _, s := range stats {
		fmt.Fprintf(table, "%s\t%d%%\t%.1f / %d GB\n", s.Name, s.CPU, s.UsedGB, s.RAM)
	}
	return table.Flush()
}

func cmdGUI(args []string, stdout io.Writer) error {
	if _, err := parse(newFlags(), args, 0); err != nil {
		return err
	}
	self, err := box.Executable() // before the browser is opened
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return gui.Serve(ctx, self, func(url string) {
		fmt.Fprintf(stdout, "Throwbox is open in your browser. If not, open this address once:\n%s\nIt ends when you close the page, or with Ctrl-C. Your boxes keep running.\n", url)
		exec.Command("xdg-open", url).Start()
	})
}

func cmdUsage(args []string, stdout io.Writer) error {
	flags := newFlags()
	asJSON := flags.Bool("json", false, "")
	if _, err := parse(flags, args, 0); err != nil {
		return err
	}
	boxes, err := box.List()
	if err != nil {
		return err
	}
	type item struct {
		Name  string `json:"name"`
		Today int    `json:"today"`
		Week  int    `json:"week"`
		Total int    `json:"total"`
		Limit int    `json:"limit"`
	}
	now := time.Now()
	all := item{Name: "all boxes", Limit: box.LimitForAll()}
	items := []item{}
	for _, b := range boxes {
		used := b.Usage()
		i := item{b.Name, used.Since(box.Midnight(now, 0)), used.Since(box.Midnight(now, 6)), used.Total(), b.Limit}
		items = append(items, i)
		all.Today, all.Week, all.Total = all.Today+i.Today, all.Week+i.Week, all.Total+i.Total
	}
	if *asJSON {
		return printJSON(stdout, map[string]any{"boxes": items, "all": all})
	}
	table := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "NAME\tTODAY\t7 DAYS\tTOTAL\tSHARE\tDAILY LIMIT")
	for _, i := range append(items, all) {
		share, limit := 0, "off"
		if all.Week > 0 {
			share = (100*i.Week + all.Week/2) / all.Week
		}
		if i.Limit > 0 {
			limit = fmt.Sprintf("%s (%d%% used)", box.FormatTokens(i.Limit), 100*i.Today/i.Limit)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%d%%\t%s\n", i.Name, box.FormatTokens(i.Today),
			box.FormatTokens(i.Week), box.FormatTokens(i.Total), share, limit)
	}
	return table.Flush()
}

func cmdLimit(args []string, stdout io.Writer) error {
	all := len(args) > 0 && args[0] == "--all"
	if all {
		args = args[1:]
	}
	if len(args) != 1 && all || len(args) != 2 && !all {
		return usageError{"use: limit NAME 500k, or: limit --all 2M"}
	}
	tokens, err := box.ParseTokens(args[len(args)-1])
	if err != nil {
		return usageError{err.Error()}
	}
	who := "All boxes together"
	if all {
		err = box.SetLimitForAll(tokens)
	} else {
		var b *box.Box
		if b, err = box.Find(args[0]); err != nil {
			return err
		}
		who, err = b.Name, b.SetLimit(tokens)
	}
	if err != nil {
		return err
	}
	if tokens == 0 {
		fmt.Fprintf(stdout, "%s: no daily limit.\n", who)
	} else {
		fmt.Fprintf(stdout, "%s: at most %s tokens per day.\n", who, box.FormatTokens(tokens))
	}
	return nil
}

func cmdWatch(args []string) error {
	names, err := parse(newFlags(), args, 1)
	if err != nil {
		return err
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	return b.Watch()
}
