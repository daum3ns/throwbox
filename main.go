// Claudbox runs Claude Code in disposable virtual machines.
package main

import (
	"fmt"
	"io"
	"os"
)

// version is set by the Makefile.
var version = "dev"

const usage = `Claudbox runs Claude Code in disposable virtual machines.

Usage:
  claudbox --version    show the version
  claudbox --help       show this help
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one command and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return 0
	}
	switch args[0] {
	case "--version", "version":
		fmt.Fprintln(stdout, "claudbox", version)
		return 0
	case "--help", "-h", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "claudbox: unknown command %q\n\n%s", args[0], usage)
	return 2
}
