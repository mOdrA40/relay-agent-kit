// Command release builds local candidates from the repository root.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"relay.local/relay/internal/version"
)

func main() {
	check := flag.Bool("check", false, "compare existing artifacts with a fresh build")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if err := run(ctx, *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, check bool) error {
	v := version.String()
	if runtime.Version() != "go1.27.5" || !filepath.IsLocal(v) || filepath.Base(v) != v || !strings.HasPrefix(v, "v") {
		return errors.New("invalid version or toolchain")
	}
	dest := filepath.Join("dist", v)
	info, err := os.Lstat(dest)
	if err == nil {
		if !info.IsDir() {
			return errors.New("expected a release directory")
		}
		check = true // Never replace an existing candidate.
	} else if check || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll("dist", 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp("dist", ".build-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	out := filepath.Join(work, "artifacts")
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	var sums strings.Builder
	for _, target := range []string{"linux", "windows", "laptop-windows"} {
		name := "relay-" + v + "-" + target + "-amd64.zip"
		data, err := bundle(ctx, target, work)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(data), name)
		if err := os.WriteFile(filepath.Join(out, name), data, 0644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(out, "SHA256SUMS"), []byte(sums.String()), 0644); err != nil {
		return err
	}
	if check {
		if err := compare(out, dest); err != nil {
			return err
		}
	} else if err := os.Rename(out, dest); err != nil {
		return err
	}
	fmt.Print(sums.String())
	return nil
}

func compare(expected, actual string) error {
	files, err := os.ReadDir(expected)
	if err != nil {
		return err
	}
	found, err := os.ReadDir(actual)
	if err != nil {
		return err
	}
	if len(files) != len(found) {
		return errors.New("unexpected release file count")
	}
	for i, f := range files {
		if f.Name() != found[i].Name() || !found[i].Type().IsRegular() {
			return errors.New("unexpected release entry")
		}
		want, err := digest(filepath.Join(expected, f.Name()))
		if err != nil {
			return err
		}
		got, err := digest(filepath.Join(actual, f.Name()))
		if err != nil {
			return err
		}
		if !bytes.Equal(want, got) {
			return fmt.Errorf("release mismatch: %s", f.Name())
		}
	}
	return nil
}

func digest(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

func bundle(ctx context.Context, target, work string) ([]byte, error) {
	bin := filepath.Join(work, target)
	if target == "laptop-windows" {
		return laptopBundle(ctx, bin)
	}
	env := append(os.Environ(), "CGO_ENABLED=0", "GOOS="+target, "GOARCH=amd64", "GOAMD64=v1", "GOWORK=off", "GOFLAGS=", "GOEXPERIMENT=", "GOTOOLCHAIN=local")
	build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-o", bin+string(os.PathSeparator), "./cmd/...")
	build.Env, build.Stderr = env, os.Stderr
	if err := build.Run(); err != nil {
		return nil, fmt.Errorf("build: %w", err)
	}
	notices, err := licenses(ctx, env)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	if err := add(z, "THIRD_PARTY_NOTICES.txt", notices, 0644); err != nil {
		return nil, err
	}
	for _, path := range []string{"docs/release/INSTALL.md", "docs/contracts/API.md", "docs/contracts/openapi.yaml", "examples/publish/main.go", "examples/publish/README.md"} {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := add(z, path, data, 0644); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"relay-admin", "relay-api", "relay-worker"} {
		file := name
		if target == "windows" {
			file += ".exe"
		}
		path := filepath.Join(bin, file)
		if target == runtime.GOOS && runtime.GOARCH == "amd64" {
			stdout, err := exec.CommandContext(ctx, path, "--version").Output()
			if err != nil || string(stdout) != name+" "+version.String()+"\n" {
				return nil, fmt.Errorf("%s version check failed", name)
			}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := add(z, "bin/"+file, data, 0755); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func add(z *zip.Writer, name string, data []byte, mode fs.FileMode) error {
	h := zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)}
	h.SetMode(mode)
	w, err := z.CreateHeader(&h)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func licenses(ctx context.Context, env []string) ([]byte, error) {
	root := exec.CommandContext(ctx, "go", "env", "GOROOT")
	root.Env = env
	dir, err := root.Output()
	if err != nil {
		return nil, fmt.Errorf("locate Go license: %w", err)
	}
	list := exec.CommandContext(ctx, "go", "list", "-mod=readonly", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/...")
	list.Env, list.Stderr = env, os.Stderr
	data, err := list.Output()
	if err != nil {
		return nil, fmt.Errorf("list runtime modules: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	slices.Sort(lines)
	lines = append([]string{runtime.Version() + "\t" + strings.TrimSpace(string(dir))}, slices.Compact(lines)...)
	var out bytes.Buffer
	for _, line := range lines {
		module, dir, ok := strings.Cut(line, "\t")
		if !ok || dir == "" {
			return nil, errors.New("missing module metadata")
		}
		found := false
		for _, name := range []string{"LICENSE", "LICENSE.txt", "NOTICE"} {
			b, err := os.ReadFile(filepath.Join(dir, name))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&out, "--- %s / %s ---\n%s\n", module, name, b)
			if name != "NOTICE" {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("missing license for %s", module)
		}
	}
	return out.Bytes(), nil
}
