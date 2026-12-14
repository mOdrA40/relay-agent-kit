package config

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDB(t *testing.T) {
	c, err := DB(func(string) string { return "" })
	if err != nil || c.MaxConns != 20 || c.Timeout != 5*time.Second {
		t.Fatal("wrong defaults")
	}
	for _, fields := range []map[string]string{
		{"RELAY_DB_MAX_CONNS": "129"}, {"RELAY_DB_MAX_CONNS": "-1"}, {"RELAY_DB_TIMEOUT": "11s"},
		{"RELAY_DB_TIMEOUT": "private-marker"}, {"RELAY_DB_TIMEOUT": "3us"},
	} {
		if _, err := DB(func(key string) string { return fields[key] }); err == nil || strings.Contains(err.Error(), "private-marker") {
			t.Fatal("invalid configuration accepted or disclosed")
		}
	}
}

func TestJSONLogger(t *testing.T) {
	var output bytes.Buffer
	logger, err := Logger(&output, "warn")
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("suppressed")
	logger.Warn("known warning", "component", "queue")
	var line map[string]string
	if json.Unmarshal(output.Bytes(), &line) != nil || line["level"] != "WARN" || line["component"] != "queue" {
		t.Fatal("expected one structured warning")
	}
	if _, err := Logger(&output, "private-marker"); err == nil || strings.Contains(err.Error(), "private-marker") {
		t.Fatal("invalid log level accepted or exposed")
	}
}
