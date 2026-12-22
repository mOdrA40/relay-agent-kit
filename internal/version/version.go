// Package version identifies release binaries without loading runtime configuration.
package version

import (
	_ "embed"
	"fmt"
	"io"
	"strings"
)

//go:embed VERSION
var release string

// String returns the release identifier shared by the CLI and packaging tools.
func String() string {
	return strings.TrimSpace(release)
}

// Print handles only a standalone --version flag, leaving other commands untouched.
func Print(out io.Writer, name string, args []string) (bool, error) {
	if len(args) != 1 || args[0] != "--version" {
		return false, nil
	}
	_, err := fmt.Fprintln(out, name, String())
	return true, err
}
