package config

import (
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Secrets loads the credentials for one process. Startup errors deliberately
// omit file paths, URL parser errors and secret values.
func Secrets(get func(string) string, role string, needKey bool) (dsn, key string, err error) {
	mode := get("RELAY_ENV")
	if mode != "" && mode != "local" && mode != "production" {
		return "", "", errors.New("invalid RELAY_ENV")
	}
	production := mode == "production"
	if production && (get("DATABASE_URL") != "" || get("RELAY_MASTER_KEY_B64") != "") {
		return "", "", errors.New("production requires file credentials")
	}
	dsn, ok := credential(get, "DATABASE_URL", production)
	if !ok || (production && !productionDatabase(get, dsn, role)) {
		return "", "", errors.New("invalid database credentials")
	}
	if needKey {
		key, ok = credential(get, "RELAY_MASTER_KEY_B64", production)
		if !ok {
			return "", "", errors.New("invalid master key source")
		}
	}
	return dsn, key, nil
}

func credential(get func(string) string, name string, production bool) (string, bool) {
	direct, file := get(name), get(name+"_FILE")
	if file == "" {
		return direct, direct != "" && !production
	}
	if direct != "" || (production && !filepath.IsAbs(file)) {
		return "", false
	}
	// Reject devices and named pipes before opening, then check the actual
	// descriptor too. Secret mounts and parent directories must be trusted.
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	f, err := os.Open(file)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	if production && runtime.GOOS != "windows" && info.Mode().Perm()&^os.FileMode(0640) != 0 {
		return "", false
	}
	const maxBytes = 8192
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+3))
	if err != nil {
		return "", false
	}
	value := string(data)
	if strings.HasSuffix(value, "\n") {
		value = strings.TrimSuffix(value[:len(value)-1], "\r")
	}
	return value, value != "" && len(value) <= maxBytes && !strings.ContainsAny(value, "\r\n\x00")
}

func productionDatabase(get func(string) string, dsn, role string) bool {
	// pgx merges ambient settings, including service files, with URI options.
	// Require a self-contained connection string in the production profile.
	for _, name := range strings.Fields("PGHOST PGPORT PGDATABASE PGUSER PGPASSWORD PGPASSFILE PGAPPNAME PGCONNECT_TIMEOUT PGSSLMODE PGSSLKEY PGSSLCERT PGSSLCERTMODE PGSSLSNI PGSSLROOTCERT PGSSLPASSWORD PGSSLNEGOTIATION PGTARGETSESSIONATTRS PGSERVICE PGSERVICEFILE PGTZ PGOPTIONS PGMINPROTOCOLVERSION PGMAXPROTOCOLVERSION PGCHANNELBINDING PGREQUIREAUTH") {
		if get(name) != "" {
			return false
		}
	}
	// pgx splits userinfo on the first literal @, net/url on the last.
	if (!strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://")) ||
		strings.Count(dsn, "@") != 1 || strings.ContainsAny(dsn, "# \t") {
		return false
	}
	u, err := url.Parse(dsn)
	if err != nil || role == "" || u.User.Username() != role || !validDBHost(u.Hostname()) || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	password, _ := u.User.Password()
	if password == "" || strings.ContainsAny(password, "\x00\r\n") || len(u.Path) < 2 || strings.ContainsAny(u.Path[1:], "/\x00\r\n") {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) != 2 || len(q["sslmode"]) != 1 || q.Get("sslmode") != "verify-full" || len(q["sslrootcert"]) != 1 {
		return false
	}
	ca := q.Get("sslrootcert")
	return path.IsAbs(ca) && ca != "/" && path.Clean(ca) == ca && !strings.ContainsAny(ca, "\x00\r\n")
}

func validDBHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' {
				continue
			}
			return false
		}
	}
	return true
}
