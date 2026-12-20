// SPDX-License-Identifier: Elastic-2.0

// Package config reads the settings of the server from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// MaxDrainDelay is the longest drain delay the server accepts.
const MaxDrainDelay = 60 * time.Second

// MaxDatabaseWait is the longest time to wait for the database the server accepts.
const MaxDatabaseWait = 10 * time.Minute

// Prefix is the prefix of every environment variable of the server.
const Prefix = "CALBRIDGE_"

// Secret is a string that never shows itself in a log line, an error or an
// encoded document.
type Secret string

// String hides the value.
func (Secret) String() string { return "[redacted]" }

// GoString hides the value.
func (Secret) GoString() string { return "[redacted]" }

// LogValue hides the value in a structured log line.
func (Secret) LogValue() slog.Value { return slog.StringValue("[redacted]") }

// MarshalText hides the value in JSON and other text encodings.
func (Secret) MarshalText() ([]byte, error) { return []byte("[redacted]"), nil }

// Reveal returns the value.
func (s Secret) Reveal() string { return string(s) }

// Config holds every setting of the server. It is read once at start.
type Config struct {
	// ListenAddr is the address of the API.
	ListenAddr string
	// MetricsAddr is the address of the metrics endpoint.
	MetricsAddr string
	// DatabaseURL is the connection string of PostgreSQL.
	DatabaseURL Secret
	// DatabaseWait is how long a command waits for the database at start.
	DatabaseWait time.Duration
	// AllowedOrigins are the origins of the web app, for example https://app.example.com.
	AllowedOrigins []string
	// AllowedHosts are the host names the API answers to, with an optional port.
	AllowedHosts []string
	// LogLevel is the minimum level of the log.
	LogLevel slog.Level
	// ShutdownDrainDelay is how long the server waits between failing
	// readiness and closing the listener.
	ShutdownDrainDelay time.Duration
	// AppURL is the public address of the web app, for example
	// https://app.calbridge.de. Links the operator hands over start with it.
	AppURL string
	// APIURL is the public address of this API.
	APIURL string
	// Microsoft holds the settings of the Microsoft 365 connector. The zero value means
	// the connector is off.
	Microsoft Microsoft
}

// Microsoft holds the settings of the Microsoft 365 connector.
type Microsoft struct {
	ClientID     string
	ClientSecret Secret
	// Tenant is common, organizations, consumers or a tenant ID.
	Tenant string
}

// Enabled reports whether the connector is configured.
func (m Microsoft) Enabled() bool { return m.ClientID != "" }

// Lookup reads one environment variable. os.LookupEnv is the production value.
type Lookup func(name string) (string, bool)

// Load reads and validates the settings. It reports every problem at once.
func Load(lookup Lookup) (Config, error) {
	r := reader{lookup: lookup}

	cfg := Config{
		ListenAddr:  r.value("LISTEN_ADDR", ":8080"),
		MetricsAddr: r.value("METRICS_ADDR", ":9090"),
		DatabaseURL: Secret(r.secret("DATABASE_URL")),
	}

	r.checkAddr("LISTEN_ADDR", cfg.ListenAddr)
	r.checkAddr("METRICS_ADDR", cfg.MetricsAddr)
	if cfg.ListenAddr == cfg.MetricsAddr {
		r.fail("METRICS_ADDR", errors.New("must differ from LISTEN_ADDR"))
	}

	if dsn := cfg.DatabaseURL.Reveal(); dsn == "" {
		r.fail("DATABASE_URL", errors.New("is required"))
	} else if _, err := pgx.ParseConfig(dsn); err != nil {
		// The error of the parser is dropped: it can quote the string.
		r.fail("DATABASE_URL", errors.New("is not a valid PostgreSQL connection string"))
	}

	origins, err := parseOrigins(splitList(r.value("ALLOWED_ORIGINS", "")))
	if err != nil {
		r.fail("ALLOWED_ORIGINS", err)
	}
	cfg.AllowedOrigins = origins

	hosts, err := parseHosts(splitList(r.value("ALLOWED_HOSTS", "")))
	if err != nil {
		r.fail("ALLOWED_HOSTS", err)
	}
	cfg.AllowedHosts = hosts

	cfg.AppURL = r.publicURL("APP_URL")
	cfg.APIURL = r.publicURL("API_URL")

	cfg.Microsoft = r.microsoft()

	drain, err := time.ParseDuration(r.value("SHUTDOWN_DRAIN_DELAY", "0s"))
	if err != nil || drain < 0 || drain > MaxDrainDelay {
		r.fail("SHUTDOWN_DRAIN_DELAY", fmt.Errorf("must be a duration like 5s between 0s and %s", MaxDrainDelay))
	}
	cfg.ShutdownDrainDelay = drain

	wait, err := time.ParseDuration(r.value("DATABASE_WAIT", "60s"))
	if err != nil || wait < 0 || wait > MaxDatabaseWait {
		r.fail("DATABASE_WAIT", fmt.Errorf("must be a duration like 60s between 0s and %s", MaxDatabaseWait))
	}
	cfg.DatabaseWait = wait

	if err := cfg.LogLevel.UnmarshalText([]byte(r.value("LOG_LEVEL", "info"))); err != nil {
		r.fail("LOG_LEVEL", errors.New("must be debug, info, warn or error"))
	}

	if err := errors.Join(r.errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// LoadListenAddr reads the one setting the health check needs: the address
// the server listens on.
func LoadListenAddr(lookup Lookup) (string, error) {
	r := reader{lookup: lookup}
	addr := r.value("LISTEN_ADDR", ":8080")
	r.checkAddr("LISTEN_ADDR", addr)
	if err := errors.Join(r.errs...); err != nil {
		return "", fmt.Errorf("invalid configuration: %w", err)
	}
	return addr, nil
}

// LoadMicrosoft reads the settings of the Microsoft connector alone, for commands that
// need no database. Unlike Load it fails when the connector is not configured.
func LoadMicrosoft(lookup Lookup) (Microsoft, error) {
	r := reader{lookup: lookup}
	m := r.microsoft()
	if !m.Enabled() && len(r.errs) == 0 {
		r.fail("MICROSOFT_CLIENT_ID", errors.New("is required"))
		r.fail("MICROSOFT_CLIENT_SECRET", errors.New("is required"))
	}
	if err := errors.Join(r.errs...); err != nil {
		return Microsoft{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return m, nil
}

// ValidateServe checks the settings only the API needs.
func (c Config) ValidateServe() error {
	var errs []error
	if len(c.AllowedOrigins) == 0 {
		errs = append(errs, fmt.Errorf("%sALLOWED_ORIGINS: at least one origin is required", Prefix))
	}
	if len(c.AllowedHosts) == 0 {
		errs = append(errs, fmt.Errorf("%sALLOWED_HOSTS: at least one host is required", Prefix))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	return nil
}

// microsoft reads the three settings of the connector. They are optional together.
func (r *reader) microsoft() Microsoft {
	m := Microsoft{
		ClientID:     r.value("MICROSOFT_CLIENT_ID", ""),
		ClientSecret: Secret(r.secret("MICROSOFT_CLIENT_SECRET")),
		Tenant:       r.value("MICROSOFT_TENANT", "common"),
	}
	if (m.ClientID == "") != (m.ClientSecret == "") {
		r.fail("MICROSOFT_CLIENT_ID", errors.New("and MICROSOFT_CLIENT_SECRET must be set together"))
	}
	if !tenantName.MatchString(m.Tenant) {
		r.fail("MICROSOFT_TENANT", errors.New("must be common, organizations, consumers, a tenant ID or a domain"))
	}
	return m
}

var tenantName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

type reader struct {
	lookup Lookup
	errs   []error
}

func (r *reader) fail(name string, err error) {
	r.errs = append(r.errs, fmt.Errorf("%s%s: %w", Prefix, name, err))
}

func (r *reader) checkAddr(name, addr string) {
	if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
		r.fail(name, errors.New("must be host:port or :port"))
	}
}

// value returns the trimmed variable, or the fallback when it is empty.
func (r *reader) value(name, fallback string) string {
	if v, ok := r.lookup(Prefix + name); ok {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return fallback
}

// secret reads NAME or, when it is not set, the file named in NAME_FILE.
// Setting both is an error.
func (r *reader) secret(name string) string {
	direct := r.value(name, "")
	path := r.value(name+"_FILE", "")
	switch {
	case direct != "" && path != "":
		r.fail(name, fmt.Errorf("set either %s%s or %s%s_FILE, not both", Prefix, name, Prefix, name))
		return ""
	case path != "":
		data, err := os.ReadFile(path) //nolint:gosec // The path is operator configuration.
		if err != nil {
			r.fail(name+"_FILE", errors.New("cannot read the file"))
			return ""
		}
		return strings.TrimSpace(string(data))
	case direct != "":
		return direct
	}
	return ""
}

// publicURL reads an address like https://app.example.com. Empty is allowed: the
// commands that need it check for it.
func (r *reader) publicURL(name string) string {
	v := strings.TrimRight(r.value(name, ""), "/")
	if v == "" {
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		r.fail(name, errors.New("must be an address like https://app.example.com"))
		return ""
	}
	return v
}

func splitList(s string) []string {
	var out []string
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseOrigins(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, item := range list {
		u, err := url.Parse(item)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return nil, fmt.Errorf("%q is not an origin like https://app.example.com", item)
		}
		if strings.HasSuffix(u.Hostname(), ".") {
			return nil, fmt.Errorf("%q has a trailing dot: browsers send the origin without it", item)
		}
		if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
			return nil, fmt.Errorf("%q names the default port: browsers send the origin without it", item)
		}
		out = append(out, strings.ToLower(u.Scheme+"://"+u.Host))
	}
	return out, nil
}

func parseHosts(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, item := range list {
		item = strings.ToLower(item)
		if !validHost(item) {
			return nil, fmt.Errorf("%q is not a host name or IP address with an optional port, without a trailing dot", item)
		}
		out = append(out, item)
	}
	return out, nil
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// validHost accepts name, name:port, ipv4, ipv4:port, [ipv6] and [ipv6]:port.
func validHost(s string) bool {
	host, port := s, ""
	switch {
	case strings.HasPrefix(s, "["):
		end := strings.Index(s, "]")
		if end < 0 {
			return false
		}
		addr := s[1:end]
		if ip := net.ParseIP(addr); ip == nil || !strings.Contains(addr, ":") {
			return false
		}
		rest := s[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return false
			}
			return validPort(rest[1:])
		}
		return true
	case strings.Contains(s, ":"):
		var err error
		if host, port, err = net.SplitHostPort(s); err != nil || !validPort(port) {
			return false
		}
	}
	if net.ParseIP(host) != nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func validPort(p string) bool {
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535 && p == strconv.Itoa(n)
}
