package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Only explicitly selected operator files and tracked build inputs belong
// in this private source kit. Never walk a live installation or its bin/.
func laptopInput(path string) bool {
	if !filepath.IsLocal(path) || filepath.ToSlash(filepath.Clean(path)) != path {
		return false
	}
	switch {
	case strings.HasPrefix(path, "cmd/"), strings.HasPrefix(path, "internal/"), strings.HasPrefix(path, "db/migrations/"):
		return strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") &&
			!strings.HasSuffix(path, "_integration.go") ||
			strings.HasPrefix(path, "db/migrations/") && strings.HasSuffix(path, ".sql")
	default:
		return false
	}
}

func laptopBundle(ctx context.Context, dir string) ([]byte, error) {
	paths := []string{
		"Dockerfile", ".dockerignore", "compose.yaml", "go.mod", "go.sum", "relay.ps1",
		"internal/version/VERSION", "cmd/relay-admin/grants.sql",
		"deploy/init.sql", "deploy/roles.sql", "deploy/local/backup.sh", "deploy/local/compose.yaml",
		"deploy/local/privacy.ps1", "deploy/local/relay.sh", "deploy/internal/compose.yaml",
		"deploy/internal/functions.sh", "deploy/internal/journal.sh", "deploy/internal/journal.yaml",
		"deploy/internal/laptop.sh", "deploy/internal/recovery.sh", "deploy/internal/worker.sql",
		"deploy/laptop/tasks.ps1", "deploy/laptop/storage.ps1", "deploy/laptop/offline.ps1",
		"deploy/recovery/backup.sh",
		"docs/release/LAPTOP-INSTALL.md", "docs/release/INSTALL.md", "docs/release/laptop-audit.md",
		"docs/release/laptop-capacity.md", "docs/runbooks/LAPTOP.md", "docs/runbooks/JOURNAL.md",
		"docs/runbooks/INTERNAL.md", "docs/runbooks/INTERNAL-RECOVERY.md", "docs/runbooks/RECEIVER.md",
		"docs/SECURITY.md", "docs/contracts/API.md", "docs/contracts/openapi.yaml",
		"examples/internal/payment/main.go", "examples/internal/receiver.sh",
		"examples/internal/receiver/Dockerfile", "examples/internal/receiver/Dockerfile.dockerignore",
		"examples/internal/receiver/main.go",
	}
	tracked, err := exec.CommandContext(ctx, "git", "ls-files", "-z", "--", "cmd", "internal", "db/migrations").Output()
	if err != nil {
		return nil, fmt.Errorf("list tracked sources: %w", err)
	}
	for _, path := range strings.Split(string(tracked), "\x00") {
		if laptopInput(path) {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	launcher := filepath.Join(dir, "relay-laptop.exe")
	build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-H=windowsgui", "-o", launcher, "./tools/laptop")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64", "GOAMD64=v1", "GOFLAGS=", "GOEXPERIMENT=", "GOWORK=off", "GOTOOLCHAIN=local")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return nil, fmt.Errorf("build task launcher: %w", err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("missing or unsafe kit input %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		// These are text inputs. Match the repository's LF policy even when
		// a Windows editor leaves mixed line endings in the checkout.
		if err := add(z, path, bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), 0644); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(launcher)
	if err != nil {
		return nil, err
	}
	if err := add(z, "bin/relay-laptop.exe", data, 0755); err != nil {
		return nil, err
	}
	notices, err := licenses(ctx, build.Env)
	if err != nil {
		return nil, err
	}
	if err := add(z, "THIRD_PARTY_NOTICES.txt", notices, 0644); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
