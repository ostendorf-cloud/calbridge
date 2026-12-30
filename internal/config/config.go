// SPDX-License-Identifier: Elastic-2.0

// Package config reads the settings of the server from the environment.
package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	netmail "net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
)

// MaxDrainDelay is the longest drain delay the server accepts.
const MaxDrainDelay = 60 * time.Second

// MaxDatabaseWait is the longest time to wait for the database the server accepts.
const MaxDatabaseWait = 10 * time.Minute

// Bounds of the sync interval.
const (
	MinSyncInterval     = time.Minute
	MaxSyncInterval     = 24 * time.Hour
	DefaultSyncInterval = 5 * time.Minute
)

// Bounds of the token bucket of each grant, for the writes of the sync engine.
const (
	MinSyncRatePerGrant      = 0.1
	MaxSyncRatePerGrant      = 50
	DefaultSyncRatePerGrant  = 5
	MinSyncBurstPerGrant     = 1
	MaxSyncBurstPerGrant     = 100
	DefaultSyncBurstPerGrant = 10
)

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
	// ImportMicrosoftClientID pins legacy subjects without exposing a client secret to the migration job.
	ImportMicrosoftClientID string
	// ListenAddr is the address of the API.
	ListenAddr string
	// MetricsAddr is the address of the metrics endpoint.
	MetricsAddr string
	// DatabaseURL is the connection string of PostgreSQL for the API. Its role has no
	// BYPASSRLS and owns no table, so row-level security binds it.
	DatabaseURL Secret
	// MigrationDatabaseURL is the connection string of the owner of the tables. Only `migrate`
	// uses it. It is optional for every other command.
	MigrationDatabaseURL Secret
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
	// AuthRateLimit is how many requests a client address may make to the sign-in and to the
	// accept of a share in one minute.
	AuthRateLimit int
	// Share holds the limits of sharing between accounts.
	Share       ShareLimits
	OfferFooter OfferFooter
	// ConnectionMaxPerOrganization is how many connections an organization has at once, those
	// that are ending included.
	ConnectionMaxPerOrganization int
	// SMTP is the mail server. Without a host, no mail goes out.
	SMTP SMTP
	// Microsoft holds the settings of the Microsoft 365 connector. The zero value means
	// the connector is off.
	Microsoft Microsoft
	// Google holds the settings of the sign-in with Google. The zero value means the
	// sign-in is off.
	Google Google
	// SigninMicrosoft holds the settings of the sign-in with Microsoft. The zero value means
	// the sign-in is off.
	SigninMicrosoft SigninMicrosoft
	SigninOIDC      SigninOIDC
	DeprecatedOIDC  []Replacement
	// GoogleCalendar holds the settings of the Google calendar connector. The zero value means
	// the connector is off. It is a client of its own, apart from the sign-in, so a server that
	// only signs in needs no encryption keys.
	GoogleCalendar GoogleCalendar
	// GooglePush turns on the push notifications of Google Calendar on top of polling. Off by
	// default. It needs the Google calendar connector and an https APIURL.
	GooglePush bool
	// MicrosoftPush turns on the change notifications of Microsoft Graph on top of polling. Off by
	// default. It needs the Microsoft connector and an https APIURL.
	MicrosoftPush bool
	// Encryption holds the keys that seal credentials and sync tokens.
	Encryption Encryption
	// SyncInterval is how often the poller reads every tracked calendar, and how often the sync
	// worker passes every active connection to write its copies.
	SyncInterval time.Duration
	// SyncRatePerGrant is how many requests per second the sync engine makes for one connected
	// account.
	SyncRatePerGrant float64
	// SyncBurstPerGrant is how many requests the sync engine makes at once for one connected
	// account.
	SyncBurstPerGrant int
	// Apple holds the settings of the sign-in with Apple. The zero value means the sign-in
	// is off.
	Apple Apple
}

// ICloudEnabled reports whether the iCloud connector is on. It needs no client of its own: a
// person signs in with an Apple ID and an app-specific password. It needs the encryption keys,
// like every connector, so it is on when the keys are set.
func (c Config) ICloudEnabled() bool { return len(c.Encryption.Keys) > 0 }

// Bounds of the share settings.
const (
	MinShareOfferTTL = time.Hour
	MaxShareOfferTTL = 90 * 24 * time.Hour
	// MaxShareLimit is the largest value of a count limit.
	MaxShareLimit = 100000
)

// OfferFooter contains only the public operator information used in share offers.
type OfferFooter struct{ OperatorName, ImprintURL, PrivacyURL string }

// ShareLimits are the limits of sharing between accounts, counted for each organization.
type ShareLimits struct {
	// MaxOpenOffers is how many offers an organization has open at once.
	MaxOpenOffers int
	// MaxAccepted is how many accepted shares an organization has.
	MaxAccepted int
	// MaxOffersPerDay is how many offers an organization sends in 24 hours.
	MaxOffersPerDay int
	// OfferTTL is how long an offer is valid.
	OfferTTL time.Duration
}

// SMTP is the mail server for outgoing mail.
type SMTP struct {
	Host     string
	Port     int
	Username string
	Password Secret
	// From is the plain sender address, for example calbridge@example.org.
	From string
	// FromName is the name in front of the sender address. It is empty when the setting has no name.
	FromName string
}

// Enabled reports whether a mail server is configured.
func (s SMTP) Enabled() bool { return s.Host != "" }

// Local reports whether the host is this machine. Only then the connection may skip STARTTLS.
func (s SMTP) Local() bool { return s.Host == "localhost" || s.Host == "127.0.0.1" }

// Microsoft holds the settings of the Microsoft 365 connector.
type Microsoft struct {
	ClientID     string
	ClientSecret Secret
	// Tenant is common, organizations, consumers or a tenant ID.
	Tenant string
	// AuthURL, LoginURL and GraphURL are the addresses of the authorize page (the browser opens
	// it), the base of the token endpoint and the base of Graph. Empty means Microsoft; a
	// stand-in such as the Microsoft stub of Compose sets them.
	AuthURL  string
	LoginURL string
	GraphURL string
}

// Enabled reports whether the connector is configured.
func (m Microsoft) Enabled() bool { return m.ClientID != "" }

// Google uses issuer discovery and the callback on the application origin.
type Google struct {
	ClientID     string
	ClientSecret Secret
}

// Enabled reports whether the sign-in with Google is configured.
func (g Google) Enabled() bool { return g.ClientID != "" }

// GoogleCalendar holds the settings of the Google calendar connector. The redirect address is
// APIURL plus /v1/connect/google/callback.
type GoogleCalendar struct {
	ClientID     string
	ClientSecret Secret
}

// Enabled reports whether the connector is configured.
func (g GoogleCalendar) Enabled() bool { return g.ClientID != "" }

// Keys are encryption keys by ID. They never show themselves in a log line or a printed value.
type Keys map[string][]byte

// String hides the keys.
func (Keys) String() string { return "[redacted]" }

// GoString hides the keys.
func (Keys) GoString() string { return "[redacted]" }

// LogValue hides the keys in a structured log line.
func (Keys) LogValue() slog.Value { return slog.StringValue("[redacted]") }

// Encryption holds the keys of the keyring and the ID of the key that seals new data.
type Encryption struct {
	// KeyID names the current key.
	KeyID string
	// Keys are the keys by ID. An old key stays until no row names it.
	Keys Keys
}

// SigninMicrosoft holds the settings of the sign-in with Microsoft. It is its own app
// registration and not the one of the calendar connector (decisions/0006). The redirect address
// is AppURL plus /auth/v1/oidc/microsoft/callback.
type SigninMicrosoft struct {
	ClientID     string
	ClientSecret Secret
}

// Enabled reports whether the sign-in with Microsoft is configured.
func (m SigninMicrosoft) Enabled() bool { return m.ClientID != "" }

// SigningKey is a private key that never shows itself in a log line, an error or an encoded
// document, like Secret.
type SigningKey struct{ key *ecdsa.PrivateKey }

// String hides the key.
func (SigningKey) String() string { return "[redacted]" }

// GoString hides the key.
func (SigningKey) GoString() string { return "[redacted]" }

// LogValue hides the key in a structured log line.
func (SigningKey) LogValue() slog.Value { return slog.StringValue("[redacted]") }

// MarshalText hides the key in JSON and other text encodings.
func (SigningKey) MarshalText() ([]byte, error) { return []byte("[redacted]"), nil }

// NewSigningKey wraps a key.
func NewSigningKey(key *ecdsa.PrivateKey) SigningKey { return SigningKey{key: key} }

// Key returns the key, or nil when none is set.
func (k SigningKey) Key() *ecdsa.PrivateKey { return k.key }

// Apple holds the settings of the sign-in with Apple. The redirect address is not a setting:
// it is AppURL plus /auth/v1/oidc/apple/callback.
type Apple struct {
	// ServiceID is the Services ID of the Apple Developer account. It is the client ID.
	ServiceID string
	// TeamID is the ID of the team.
	TeamID string
	// KeyID is the ID of the key for Sign in with Apple.
	KeyID string
	// PrivateKey signs the client secret. It is a P-256 key.
	PrivateKey SigningKey
}

// Enabled reports whether the sign-in with Apple is configured.
func (a Apple) Enabled() bool { return a.ServiceID != "" }

// Lookup reads one environment variable. os.LookupEnv is the production value.
type Lookup func(name string) (string, bool)

// Load reads and validates the settings. It reports every problem at once.
func Load(lookup Lookup) (Config, error) {
	r := reader{lookup: lookup}

	cfg := Config{
		ListenAddr:  r.value("LISTEN_ADDR", ":8080"),
		MetricsAddr: r.value("METRICS_ADDR", ":9090"),
		DatabaseURL: Secret(r.secret("DATABASE_URL")),

		MigrationDatabaseURL: Secret(r.secret("MIGRATION_DATABASE_URL")),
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

	if dsn := cfg.MigrationDatabaseURL.Reveal(); dsn != "" {
		if _, err := pgx.ParseConfig(dsn); err != nil {
			r.fail("MIGRATION_DATABASE_URL", errors.New("is not a valid PostgreSQL connection string"))
		}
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

	operator, _ := r.lookup(Prefix + "OPERATOR_NAME")
	if strings.IndexFunc(operator, unicode.IsControl) >= 0 || !utf8.ValidString(operator) {
		r.fail("OPERATOR_NAME", errors.New("must be a name without control characters"))
	}
	cfg.OfferFooter = OfferFooter{OperatorName: strings.TrimSpace(operator), ImprintURL: r.legalURL("IMPRINT_URL"), PrivacyURL: r.legalURL("PRIVACY_URL")}
	cfg.AppURL = r.publicURL("APP_URL")
	cfg.APIURL = r.publicURL("API_URL")

	cfg.Microsoft = r.microsoft()
	cfg.Google = r.google()
	cfg.SigninOIDC = r.signinOIDC()
	for _, pair := range []Replacement{{"ISSUER", "ISSUER"}, {"CLIENT_ID", "CLIENT_ID"}, {"CLIENT_SECRET", "CLIENT_SECRET"}, {"CLIENT_SECRET_FILE", "CLIENT_SECRET_FILE"}, {"BUTTON_NAME", "NAME"}} {
		old := "SIGNIN_OIDC_" + pair.Old
		if r.value(old, "") != "" {
			cfg.DeprecatedOIDC = append(cfg.DeprecatedOIDC, Replacement{Prefix + old, Prefix + "OIDC_" + pair.New})
		}
	}
	cfg.SigninMicrosoft = r.signinMicrosoft()
	cfg.ImportMicrosoftClientID = r.value("IMPORT_MICROSOFT_CLIENT_ID", cfg.SigninMicrosoft.ClientID)
	if cfg.SigninMicrosoft.Enabled() && cfg.ImportMicrosoftClientID != "" && cfg.ImportMicrosoftClientID != cfg.SigninMicrosoft.ClientID {
		r.fail("IMPORT_MICROSOFT_CLIENT_ID", errors.New("must match SIGNIN_MICROSOFT_CLIENT_ID"))
	}
	if cfg.SigninMicrosoft.Enabled() && cfg.SigninMicrosoft.ClientID == cfg.Microsoft.ClientID {
		r.fail("SIGNIN_MICROSOFT_CLIENT_ID", errors.New("must differ from MICROSOFT_CLIENT_ID: the sign-in and the calendar connector are separate app registrations"))
	}
	cfg.GoogleCalendar = r.googleCalendar()
	cfg.GooglePush = r.boolean("GOOGLE_PUSH")
	cfg.MicrosoftPush = r.boolean("MICROSOFT_PUSH")
	cfg.Encryption = r.encryption()
	cfg.SyncInterval = r.syncInterval("SYNC_INTERVAL", DefaultSyncInterval)
	cfg.SyncRatePerGrant = r.syncRate("SYNC_RATE_PER_GRANT", DefaultSyncRatePerGrant)
	cfg.SyncBurstPerGrant = r.syncBurst("SYNC_BURST_PER_GRANT", DefaultSyncBurstPerGrant)
	cfg.Apple = r.apple()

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

	cfg.AuthRateLimit = r.count("AUTH_RATE_LIMIT", 20)
	cfg.ConnectionMaxPerOrganization = r.count("CONNECTION_MAX_PER_ORGANIZATION", 20)
	cfg.Share = ShareLimits{
		MaxOpenOffers:   r.count("SHARE_MAX_OPEN_OFFERS", 10),
		MaxAccepted:     r.count("SHARE_MAX_ACCEPTED", 20),
		MaxOffersPerDay: r.count("SHARE_MAX_OFFERS_PER_DAY", 5),
		OfferTTL:        r.offerTTL("SHARE_OFFER_TTL", 14*24*time.Hour),
	}
	cfg.SMTP = r.smtp()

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

// LoadGoogleCalendar reads the settings of the Google calendar connector alone, for commands
// that need no database. Unlike Load it fails when the connector is not configured.
func LoadGoogleCalendar(lookup Lookup) (GoogleCalendar, error) {
	r := reader{lookup: lookup}
	g := r.googleCalendar()
	if !g.Enabled() && len(r.errs) == 0 {
		r.fail("GOOGLE_CALENDAR_CLIENT_ID", errors.New("is required"))
		r.fail("GOOGLE_CALENDAR_CLIENT_SECRET", errors.New("is required"))
	}
	if err := errors.Join(r.errs...); err != nil {
		return GoogleCalendar{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return g, nil
}

// ValidateMigrate checks the setting only `migrate` needs: the URL of the owner of the tables.
func (c Config) ValidateMigrate() error {
	if c.MigrationDatabaseURL.Reveal() == "" {
		return fmt.Errorf("invalid configuration: %sMIGRATION_DATABASE_URL: is required", Prefix)
	}
	return nil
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
	if c.Google.Enabled() {
		if c.AppURL == "" {
			errs = append(errs, fmt.Errorf("%sAPP_URL: is required when the sign-in with Google is on", Prefix))
		}
		if c.APIURL == "" {
			errs = append(errs, fmt.Errorf("%sAPI_URL: is required when the sign-in with Google is on", Prefix))
		}
	}
	if c.SigninOIDC.Enabled() && (c.AppURL == "" || c.APIURL == "") {
		errs = append(errs, fmt.Errorf("%sAPP_URL and %sAPI_URL are required for OpenID Connect", Prefix, Prefix))
	}
	if c.SigninMicrosoft.Enabled() {
		if c.AppURL == "" {
			errs = append(errs, fmt.Errorf("%sAPP_URL: is required when the sign-in with Microsoft is on", Prefix))
		}
		if c.APIURL == "" {
			errs = append(errs, fmt.Errorf("%sAPI_URL: is required when the sign-in with Microsoft is on", Prefix))
		}
	}
	if c.GooglePush {
		if !c.GoogleCalendar.Enabled() {
			errs = append(errs, fmt.Errorf("%sGOOGLE_PUSH: needs the Google calendar connector, set %sGOOGLE_CALENDAR_CLIENT_ID", Prefix, Prefix))
		}
		if !strings.HasPrefix(c.APIURL, "https://") {
			errs = append(errs, fmt.Errorf("%sAPI_URL: must be an https address when %sGOOGLE_PUSH is on, because Google calls it", Prefix, Prefix))
		}
	}
	if c.MicrosoftPush {
		if !c.Microsoft.Enabled() {
			errs = append(errs, fmt.Errorf("%sMICROSOFT_PUSH: needs the Microsoft connector, set %sMICROSOFT_CLIENT_ID", Prefix, Prefix))
		}
		if !strings.HasPrefix(c.APIURL, "https://") {
			errs = append(errs, fmt.Errorf("%sAPI_URL: must be an https address when %sMICROSOFT_PUSH is on, because Microsoft calls it", Prefix, Prefix))
		}
	}
	// A connector stores credentials, so it needs keys. Keys that are set have to be usable even
	// when no connector is on, so a wrong ID shows at the start and not with the first grant.
	if c.GoogleCalendar.Enabled() || c.Microsoft.Enabled() || len(c.Encryption.Keys) > 0 || c.Encryption.KeyID != "" {
		switch {
		case len(c.Encryption.Keys) == 0:
			errs = append(errs, fmt.Errorf("%sENCRYPTION_KEYS: is required when a calendar connector is configured", Prefix))
		case c.Encryption.KeyID == "":
			errs = append(errs, fmt.Errorf("%sENCRYPTION_KEY_ID: is required when a calendar connector is configured", Prefix))
		default:
			if _, ok := c.Encryption.Keys[c.Encryption.KeyID]; !ok {
				errs = append(errs, fmt.Errorf("%sENCRYPTION_KEY_ID: is not an ID in %sENCRYPTION_KEYS", Prefix, Prefix))
			}
		}
	}
	if c.Apple.Enabled() {
		if c.AppURL == "" {
			errs = append(errs, fmt.Errorf("%sAPP_URL: is required when the sign-in with Apple is on", Prefix))
		}
		if c.APIURL == "" {
			errs = append(errs, fmt.Errorf("%sAPI_URL: is required when the sign-in with Apple is on", Prefix))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	return nil
}

// signinMicrosoft reads the two settings of the sign-in with Microsoft. They are optional
// together.
func (r *reader) signinMicrosoft() SigninMicrosoft {
	m := SigninMicrosoft{
		ClientID:     r.value("SIGNIN_MICROSOFT_CLIENT_ID", ""),
		ClientSecret: Secret(r.secret("SIGNIN_MICROSOFT_CLIENT_SECRET")),
	}
	if (m.ClientID == "") != (m.ClientSecret == "") {
		r.fail("SIGNIN_MICROSOFT_CLIENT_ID", errors.New("and SIGNIN_MICROSOFT_CLIENT_SECRET must be set together"))
	}
	return m
}

// apple reads the four settings of the sign-in with Apple. They are optional together. The
// key is a PEM text in PKCS#8 form, the .p8 file of Apple, and it is read like a secret: from
// the variable or from the file named in APPLE_PRIVATE_KEY_FILE. No error quotes the key.
func (r *reader) apple() Apple {
	a := Apple{
		ServiceID: r.value("APPLE_SERVICE_ID", ""),
		TeamID:    r.value("APPLE_TEAM_ID", ""),
		KeyID:     r.value("APPLE_KEY_ID", ""),
	}
	pemText := r.secret("APPLE_PRIVATE_KEY")
	if a.ServiceID == "" && a.TeamID == "" && a.KeyID == "" && pemText == "" {
		return a
	}
	if a.ServiceID == "" || a.TeamID == "" || a.KeyID == "" || pemText == "" {
		r.fail("APPLE_SERVICE_ID", errors.New("APPLE_TEAM_ID, APPLE_KEY_ID and APPLE_PRIVATE_KEY must be set together"))
		return Apple{}
	}
	key, err := parseSigningKey(pemText)
	if err != nil {
		r.fail("APPLE_PRIVATE_KEY", err)
		return Apple{}
	}
	a.PrivateKey = SigningKey{key: key}
	return a
}

// parseSigningKey reads a PEM PKCS#8 P-256 private key. The errors do not quote the input.
func parseSigningKey(text string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("must be a private key in PEM form (PKCS#8)")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("must be a private key in PEM form (PKCS#8)")
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("must be an elliptic curve key on P-256")
	}
	return key, nil
}

// google reads the two settings of the sign-in with Google. They are optional together.
func (r *reader) google() Google {
	g := Google{
		ClientID:     r.value("GOOGLE_CLIENT_ID", ""),
		ClientSecret: Secret(r.secret("GOOGLE_CLIENT_SECRET")),
	}
	if (g.ClientID == "") != (g.ClientSecret == "") {
		r.fail("GOOGLE_CLIENT_ID", errors.New("and GOOGLE_CLIENT_SECRET must be set together"))
	}
	for _, key := range []string{"GOOGLE_AUTH_URL", "GOOGLE_TOKEN_URL", "GOOGLE_JWKS_URL", "GOOGLE_ISSUER"} {
		if r.value(key, "") != "" {
			r.fail(key, errors.New("removed: use OIDC_ISSUER and its client for a test provider"))
		}
	}
	return g
}

// googleCalendar reads the two settings of the connector. They are optional together.
func (r *reader) googleCalendar() GoogleCalendar {
	g := GoogleCalendar{
		ClientID:     r.value("GOOGLE_CALENDAR_CLIENT_ID", ""),
		ClientSecret: Secret(r.secret("GOOGLE_CALENDAR_CLIENT_SECRET")),
	}
	if (g.ClientID == "") != (g.ClientSecret == "") {
		r.fail("GOOGLE_CALENDAR_CLIENT_ID", errors.New("and GOOGLE_CALENDAR_CLIENT_SECRET must be set together"))
	}
	return g
}

// encryption reads the keys and the current key ID. Whether they are needed is a question of
// ValidateServe. The error of the parser names the entry and never a key.
func (r *reader) encryption() Encryption {
	e := Encryption{KeyID: r.value("ENCRYPTION_KEY_ID", "")}
	keys, err := secretbox.ParseKeys(r.secret("ENCRYPTION_KEYS"))
	if err != nil {
		r.fail("ENCRYPTION_KEYS", err)
		return e
	}
	if len(keys) > 0 {
		e.Keys = Keys(keys)
	}
	return e
}

// boolean reads true or false. An empty value is false.
func (r *reader) boolean(name string) bool {
	switch r.value(name, "") {
	case "", "false":
		return false
	case "true":
		return true
	}
	r.fail(name, errors.New("must be true or false"))
	return false
}

// syncInterval reads a duration between MinSyncInterval and MaxSyncInterval.
func (r *reader) syncInterval(name string, fallback time.Duration) time.Duration {
	text := r.value(name, "")
	if text == "" {
		return fallback
	}
	d, err := time.ParseDuration(text)
	if err != nil || d < MinSyncInterval || d > MaxSyncInterval {
		r.fail(name, fmt.Errorf("must be a duration like 5m between %s and %s", MinSyncInterval, MaxSyncInterval))
		return fallback
	}
	return d
}

// syncRate reads a number of requests per second between MinSyncRatePerGrant and
// MaxSyncRatePerGrant.
func (r *reader) syncRate(name string, fallback float64) float64 {
	text := r.value(name, "")
	if text == "" {
		return fallback
	}
	n, err := strconv.ParseFloat(text, 64)
	// NaN fails both comparisons, so it is caught by the negation.
	if err != nil || !(n >= MinSyncRatePerGrant && n <= MaxSyncRatePerGrant) {
		r.fail(name, fmt.Errorf("must be a number like 5 between %g and %d", MinSyncRatePerGrant, MaxSyncRatePerGrant))
		return fallback
	}
	return n
}

// syncBurst reads a whole number between MinSyncBurstPerGrant and MaxSyncBurstPerGrant.
func (r *reader) syncBurst(name string, fallback int) int {
	text := r.value(name, "")
	if text == "" {
		return fallback
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < MinSyncBurstPerGrant || n > MaxSyncBurstPerGrant {
		r.fail(name, fmt.Errorf("must be a whole number between %d and %d", MinSyncBurstPerGrant, MaxSyncBurstPerGrant))
		return fallback
	}
	return n
}

// microsoft reads the settings of the connector. The client ID and secret are optional together.
func (r *reader) microsoft() Microsoft {
	m := Microsoft{
		ClientID:     r.value("MICROSOFT_CLIENT_ID", ""),
		ClientSecret: Secret(r.secret("MICROSOFT_CLIENT_SECRET")),
		Tenant:       r.value("MICROSOFT_TENANT", "common"),
		AuthURL:      r.endpointURL("MICROSOFT_AUTH_URL"),
		LoginURL:     r.endpointURL("MICROSOFT_LOGIN_URL"),
		GraphURL:     r.endpointURL("MICROSOFT_GRAPH_URL"),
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
	return r.secretFrom(name, name)
}

// Read both forms from the same source, but report errors under the current name.
func (r *reader) secretFrom(name, source string) string {
	direct := r.value(source, "")
	path := r.value(source+"_FILE", "")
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

// count reads a positive integer.
func (r *reader) count(name string, fallback int) int {
	text := r.value(name, "")
	if text == "" {
		return fallback
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 || n > MaxShareLimit {
		r.fail(name, fmt.Errorf("must be a whole number between 1 and %d", MaxShareLimit))
		return fallback
	}
	return n
}

// offerTTL reads a duration between MinShareOfferTTL and MaxShareOfferTTL.
func (r *reader) offerTTL(name string, fallback time.Duration) time.Duration {
	text := r.value(name, "")
	if text == "" {
		return fallback
	}
	d, err := time.ParseDuration(text)
	if err != nil || d < MinShareOfferTTL || d > MaxShareOfferTTL {
		r.fail(name, fmt.Errorf("must be a duration like 336h between %s and %s", MinShareOfferTTL, MaxShareOfferTTL))
		return fallback
	}
	return d
}

// smtp reads the mail server. The settings are optional. A host needs a sender, and a user name
// needs a password. Outside this machine the server has to offer STARTTLS, which the sender checks.
func (r *reader) smtp() SMTP {
	s := SMTP{
		Host:     strings.ToLower(r.value("SMTP_HOST", "")),
		Username: r.value("SMTP_USERNAME", ""),
		Password: Secret(r.secret("SMTP_PASSWORD")),
		From:     r.value("SMTP_FROM", ""),
	}
	s.Port = 587
	if text := r.value("SMTP_PORT", ""); text != "" {
		if !validPort(text) {
			r.fail("SMTP_PORT", errors.New("must be a port between 1 and 65535"))
		} else {
			s.Port, _ = strconv.Atoi(text)
		}
	}
	if s.Host == "" {
		if s.From != "" || s.Username != "" || s.Password != "" {
			r.fail("SMTP_HOST", errors.New("is required when another SMTP setting is set"))
		}
		return s
	}
	if !validHost(s.Host) || strings.Contains(s.Host, ":") && !strings.HasPrefix(s.Host, "[") {
		r.fail("SMTP_HOST", errors.New("must be a host name or IP address without a port"))
	}
	if s.From == "" {
		r.fail("SMTP_FROM", errors.New("is required when SMTP_HOST is set"))
	} else if name, address, ok := parseSender(s.From); ok {
		s.FromName, s.From = name, address
	} else {
		r.fail("SMTP_FROM", errors.New("must be one address like calbridge@example.org or Calbridge <calbridge@example.org>"))
	}
	if (s.Username == "") != (s.Password == "") {
		r.fail("SMTP_USERNAME", errors.New("and the password are set together"))
	}
	return s
}

// parseSender splits one address with or without a name, such as Calbridge <calbridge@example.org>.
// It refuses control characters, also in an encoded name, so no value can add a mail header.
func parseSender(text string) (name, address string, ok bool) {
	addr, err := netmail.ParseAddress(text)
	if err != nil || strings.ContainsFunc(text, unicode.IsControl) || strings.ContainsFunc(addr.Name, unicode.IsControl) {
		return "", "", false
	}
	// ParseAddress drops the quotes of a local part such as "a b", and the address without them
	// is not valid.
	if (&netmail.Address{Address: addr.Address}).String() != "<"+addr.Address+">" {
		return "", "", false
	}
	return strings.TrimSpace(addr.Name), addr.Address, true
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

// endpointURL reads the address of an endpoint of a provider: http or https, with a host and no
// fragment. Empty is allowed and means the default of the provider.
func (r *reader) endpointURL(name string) string {
	v := r.value(name, "")
	if v == "" {
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Fragment != "" || u.User != nil {
		r.fail(name, errors.New("must be an address like https://accounts.example.com/token"))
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

// Replacement names a deprecated variable and its successor.
type Replacement struct{ Old, New string }

// SigninOIDC holds the operator's OpenID Connect registration.
type SigninOIDC struct {
	Issuer, ClientID, Name, Icon string
	ClientSecret                 Secret
}

// Enabled reports whether the operator configured an issuer.
func (s SigninOIDC) Enabled() bool { return s.Issuer != "" }

func (r *reader) signinOIDC() SigninOIDC {
	variable := "OIDC_CLIENT_SECRET"
	if r.value(variable, "") == "" && r.value(variable+"_FILE", "") == "" {
		variable = "SIGNIN_OIDC_CLIENT_SECRET"
	}
	s := SigninOIDC{
		Issuer:       r.value("OIDC_ISSUER", r.value("SIGNIN_OIDC_ISSUER", "")),
		ClientID:     r.value("OIDC_CLIENT_ID", r.value("SIGNIN_OIDC_CLIENT_ID", "")),
		ClientSecret: Secret(r.secretFrom("OIDC_CLIENT_SECRET", variable)),
		Name:         r.value("OIDC_NAME", r.value("SIGNIN_OIDC_BUTTON_NAME", "")),
		Icon:         r.value("OIDC_ICON", ""),
	}
	if s.Icon != "" && s.Icon != "keycloak" {
		r.fail("OIDC_ICON", errors.New("use keycloak or leave empty"))
	}
	if s.Issuer == "" && s.ClientID == "" && s.ClientSecret == "" {
		return SigninOIDC{}
	}
	if s.Issuer == "" || s.ClientID == "" || s.ClientSecret == "" {
		r.fail("OIDC_ISSUER", errors.New("set issuer, client ID and client secret together"))
	}
	u, err := url.Parse(s.Issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(s.Issuer, "?# ") {
		r.fail("OIDC_ISSUER", errors.New("use an HTTPS issuer without credentials, query or fragment"))
	} else if s.Name == "" {
		s.Name = u.Hostname()
	}
	return s
}

func (r *reader) legalURL(name string) string {
	raw, _ := r.lookup(Prefix + name)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	decoded, decodeErr := url.PathUnescape(raw)
	if err == nil && u.Port() != "" {
		_, err = strconv.ParseUint(u.Port(), 10, 16)
	}
	if err != nil || decodeErr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		strings.HasSuffix(u.Host, ":") || strings.Contains(raw, "\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 ||
		!utf8.ValidString(decoded) || strings.IndexFunc(decoded, unicode.IsControl) >= 0 {
		r.fail(name, errors.New("must be an absolute HTTP or HTTPS address without credentials or control characters"))
		return ""
	}
	return raw
}
