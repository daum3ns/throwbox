// Package image builds the base image. The scripts are part of the program, so
// it also works without the source code.
package image

import (
	"embed"
	"os"
	"os/exec"
	"path/filepath"
)

//go:embed build.sh provision.sh packages.txt
var files embed.FS

// Build runs build.sh in the current terminal.
func Build() error {
	dir, err := os.MkdirTemp("", "throwbox-image")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.CopyFS(dir, files); err != nil {
		return err
	}
	cmd := exec.Command("bash", filepath.Join(dir, "build.sh"))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
