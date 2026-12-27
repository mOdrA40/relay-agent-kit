// Command relay-observe launches the local observer without a console.
// Build with -ldflags=-H=windowsgui. The scheduler supplies only the project.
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
	if len(args) != 1 || !regexp.MustCompile("^relayinternal[0-9a-f]{20}$").MatchString(args[0]) {
		return 2
	}
	self, err := os.Executable()
	if err != nil {
		return 1
	}
	root := filepath.Dir(filepath.Dir(self))
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-File",
		filepath.Join(root, "deploy", "laptop", "observe.ps1"), "-ExpectedProject", args[0])
	cmd.Dir = root
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return 1
	}
	return 0
}
