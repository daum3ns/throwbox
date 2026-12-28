// Package prompts holds the instructions that Claude gets in every box.
package prompts

import _ "embed"

//go:embed base.md
var Base string
