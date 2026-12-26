package version

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestPrint(t *testing.T) {
	for _, name := range []string{"relay-api", "relay-worker", "relay-admin"} {
		var out strings.Builder
		ok, err := Print(&out, name, []string{"--version"})
		if err != nil || !ok || out.String() != name+" v0.2.0-rc.2\n" {
			t.Fatalf("version for %s: handled=%t, output=%q, err=%v", name, ok, out.String(), err)
		}
	}
}

func TestPrintIgnoresOtherCommands(t *testing.T) {
	for _, args := range [][]string{nil, {"version"}, {"--version", "extra"}, {"dispatch", "--version"}} {
		var out strings.Builder
		if ok, err := Print(&out, "relay-worker", args); err != nil || ok || out.Len() != 0 {
			t.Errorf("unexpected handling of %q", args)
		}
	}
}

func TestPrintWriteFailure(t *testing.T) {
	r, w := io.Pipe()
	_ = r.Close()
	ok, err := Print(w, "relay-api", []string{"--version"})
	if !ok || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("handled=%t, err=%v", ok, err)
	}
}
