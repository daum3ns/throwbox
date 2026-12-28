// Throwbox runs Claude Code in disposable virtual machines.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"text/tabwriter"

	"throwbox/internal/box"
)

// version is set by the Makefile.
var version = "dev"

const usage = `Throwbox runs Claude Code in disposable virtual machines.

Usage:
  throwbox new NAME [--cpus 4] [--ram 4]   create and start a box
  throwbox list [--json]                   show all boxes
  throwbox start NAME                      switch a box on
  throwbox stop NAME                       shut a box down, its disk stays
  throwbox attach NAME [COMMAND]           open a terminal in a box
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
		fmt.Fprint(stdout, usage)
		return 0
	}
	var err error
	switch name, args := args[0], args[1:]; name {
	case "new":
		err = cmdNew(args, stdout)
	case "list":
		err = cmdList(args, stdout)
	case "start", "stop":
		err = cmdPower(name, args, stdout)
	case "attach":
		err = cmdAttach(args)
	case "delete":
		err = cmdDelete(args, stdin, stdout)
	case "port":
		err = cmdPort(args, stdout)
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
	case errors.As(err, &exit) && args[0] == "attach":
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
		return nil, usageError{"the port is missing, for example 22"}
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
	names, err := parse(flags, args, 1)
	if err != nil {
		return err
	}
	b, err := box.Create(names[0], *cpus, *ram)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Created %q, starting it ...\n", b.Name)
	if err := b.Start(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Ready. Open it with: throwbox attach %s\n", b.ID)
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
		Running bool `json:"running"`
	}
	items := []item{}
	for _, b := range boxes {
		on, err := b.Running()
		if err != nil {
			return err
		}
		items = append(items, item{b, on})
	}
	if *asJSON {
		return printJSON(stdout, items)
	}
	if len(boxes) == 0 {
		fmt.Fprintln(stdout, `No boxes yet. Create one with: throwbox new "my fun project"`)
		return nil
	}
	table := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "NAME\tSTATE\tCPU\tRAM\tCREATED")
	for _, b := range items {
		state := "stopped"
		if b.Running {
			state = "running"
		}
		fmt.Fprintf(table, "%s\t%s\t%d\t%d GB\t%s\n", b.Name, state, b.CPUs, b.RAM, b.Created.Format("2006-01-02 15:04"))
	}
	return table.Flush()
}

func cmdPower(action string, args []string, stdout io.Writer) error {
	names, err := parse(newFlags(), args, 1)
	if err != nil {
		return err
	}
	b, err := box.Find(names[0])
	if err != nil {
		return err
	}
	if action == "start" {
		err = b.Start()
	} else {
		err = b.Stop()
	}
	if err == nil {
		fmt.Fprintf(stdout, "%q is %s.\n", b.Name, map[string]string{"start": "running", "stop": "stopped"}[action])
	}
	return err
}

func cmdAttach(args []string) error {
	if len(args) == 0 {
		return usageError{"the name of the box is missing"}
	}
	b, err := box.Find(args[0])
	if err != nil {
		return err
	}
	return b.Attach(args[1:])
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
