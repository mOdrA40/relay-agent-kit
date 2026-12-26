// Command relay-laptop runs the two local scheduler actions without opening
// a terminal. Build with -ldflags=-H=windowsgui and install under bin/.
package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 2 || (args[0] != "internal-reconcile" && args[0] != "internal-scheduled-backup") ||
		!regexp.MustCompile("^relayinternal[0-9a-f]{20}$").MatchString(args[1]) {
		return 2
	}
	self, err := os.Executable()
	if err != nil {
		return 1
	}
	root := filepath.Dir(filepath.Dir(self))
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-File",
		filepath.Join(root, "relay.ps1"), args[0], "-ExpectedProject", args[1])
	cmd.Dir = root
	// A hidden console inherited by Bash and Docker avoids a new window per child.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return 1
	}
	return 0
}
