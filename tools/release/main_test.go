package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCompare(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write := func(dir, name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(a, "candidate.zip", "known")
	if compare(a, b) == nil {
		t.Fatal("accepted missing archive")
	}
	write(b, "candidate.zip", "known")
	if err := compare(a, b); err != nil {
		t.Fatal(err)
	}
	write(b, "candidate.zip", "other")
	if compare(a, b) == nil {
		t.Fatal("accepted changed bytes")
	}
	write(b, "candidate.zip", "known")
	write(b, ".env", "unexpected")
	if compare(a, b) == nil {
		t.Fatal("accepted extra file")
	}
}

func TestZipEntry(t *testing.T) {
	pack := func() []byte {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		if err := add(z, "bin/relay-api", []byte("demo"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	data := pack()
	if !bytes.Equal(data, pack()) {
		t.Fatal("unstable ZIP output")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(z.File) != 1 || z.File[0].Mode().Perm() != 0755 || z.File[0].Name != "bin/relay-api" {
		t.Fatal("incorrect entry")
	}
}
