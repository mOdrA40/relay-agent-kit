package config

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"
)

type Database struct {
	Timeout  time.Duration
	MaxConns int32
}

func DB(get func(string) string) (Database, error) {
	d, err := Duration(get("RELAY_DB_TIMEOUT"), "RELAY_DB_TIMEOUT", 5*time.Second)
	if err != nil || d < time.Millisecond || d > 10*time.Second {
		return Database{}, errors.New("invalid RELAY_DB_TIMEOUT")
	}
	n, err := PositiveInt(get("RELAY_DB_MAX_CONNS"), "RELAY_DB_MAX_CONNS", 20, 128)
	return Database{Timeout: d, MaxConns: int32(n)}, err
}

func Duration(raw, name string, fallback time.Duration) (time.Duration, error) {
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return value, nil
}

func PositiveInt(raw, name string, fallback, maxValue int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > maxValue {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return value, nil
}

// Logger returns a default JSON logger with a sanitized error on invalid input.
func Logger(out io.Writer, raw string) (*slog.Logger, error) {
	level := slog.LevelInfo
	var err error
	switch raw {
	case "", "info":
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		err = errors.New("invalid RELAY_LOG_LEVEL")
	}
	return slog.New(slog.NewJSONHandler(out, &slog.HandlerOptions{Level: level})), err
}
