// SPDX-License-Identifier: Elastic-2.0

package signin

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/mail"
)

type clock struct{}

func (clock) Now() time.Time { return time.Now() }

// Keep the optional capabilities of the published PostgreSQL implementation.
type storage interface {
	accounts.OIDCReturnStore
	accounts.ProfileIdentityStore
	accounts.ProfileStore
	accounts.IdleSessionStore
	accounts.SessionManagementStore
	accounts.LogoutOthersStore
	accounts.OperatorDeletionStore
	accounts.DeletionStore
	accounts.RecentDeletionStore
	accounts.TOTPStore
	accounts.MailStore
	accounts.EmailSignInStore
	accounts.APIKeyStore
	accounts.PasskeyStore
	accounts.InvitationStore
	accounts.TenantStore
	accounts.MicrosoftImportStore
}

type verifiedStore struct{ storage }

// Require provider proof before a return can be redeemed. The account address
// may have changed since invitation redemption. It is not the identity key.
func (v verifiedStore) FinishReturn(ctx context.Context, r accounts.OIDCReturn, now time.Time) error {
	if r.Phase == "failed" {
		slog.WarnContext(ctx, "provider authentication failed, check signing algorithm (RS256 required)", "provider", r.Attempt.Provider)
	}
	if r.Phase == "ready" && (r.Attempt.Kind == "login" || r.Attempt.Kind == "link") && !r.EmailVerified {
		r.Phase = "failed"
	}
	return v.storage.FinishReturn(ctx, r, now)
}

// Only full-page returns carry independent address proof.
func (v verifiedStore) TakeAttempt(context.Context, string, [32]byte, [32]byte, time.Time) (accounts.OIDCAttempt, error) {
	return accounts.OIDCAttempt{}, accounts.ErrUnauthorized
}

// Accept creates the application account in the invitation transaction.
func (s *Service) Accept(ctx context.Context, tx pgx.Tx, a accounts.Acceptance) error {
	q := sqlcgen.New(tx)
	_, err := q.GetAccount(ctx, a.AccountID)
	if err == nil {
		return accounts.ErrForbidden
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check invitation account: %w", err)
	}
	name, err := q.SharedName(ctx, a.AccountID)
	if err != nil {
		return fmt.Errorf("read invited name: %w", err)
	}
	now := s.now()
	org, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("organization ID: %w", err)
	}
	if _, err = q.InsertAccount(ctx, sqlcgen.InsertAccountParams{ID: a.AccountID, DisplayName: name, Locale: signupLanguage(ctx), Now: now}); err != nil {
		return fmt.Errorf("insert account: %w", err)
	}
	if _, err = q.InsertPersonalOrganization(ctx, sqlcgen.InsertPersonalOrganizationParams{ID: org, Name: name, OwnerAccountID: &a.AccountID, Now: now}); err != nil {
		return fmt.Errorf("insert organization: %w", err)
	}
	if err = db.SetOrganization(ctx, tx, org); err != nil {
		return err
	}
	if err = q.InsertOrganizationMember(ctx, sqlcgen.InsertOrganizationMemberParams{OrganizationID: org, AccountID: a.AccountID, Role: "owner", Now: now}); err != nil {
		return fmt.Errorf("insert owner: %w", err)
	}
	return s.auditIdentity(ctx, tx, a.AccountID, a.ID, "identity.added")
}

func (s *Service) admitted(ctx context.Context, a accounts.Account) bool {
	_, err := applicationAccount(ctx, s.Policy, a.ID, true)
	return err == nil
}

func (s *Service) rejected(ctx context.Context, id uuid.UUID, credential string) {
	err := db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		key, err := sqlcgen.New(tx).LegacyPasskeyID(ctx, sqlcgen.LegacyPasskeyIDParams{AccountID: id, Subject: credential})
		if errors.Is(err, pgx.ErrNoRows) {
			digest := sha256.Sum256([]byte(credential))
			key = uuid.UUID(digest[:16])
		} else if err != nil {
			return fmt.Errorf("identify passkey: %w", err)
		}
		return s.auditIdentity(ctx, tx, id, key, "identity.passkey_counter_rejected")
	})
	if err != nil {
		slog.ErrorContext(ctx, "could not record passkey refusal", "account_id", id)
	}
}

// New builds the shared account service. Policy reads use a separate pool,
// since admission can run while the invitation transaction holds a connection.
// The logger gets the result lines of deletions. Without one they go to slog.Default.
func New(ctx context.Context, pool, policy *pgxpool.Pool, c config.Config, allow func(context.Context, string) bool, logger *slog.Logger) (*Service, error) {
	raw, err := (accounts.PostgresConfig{}).NewPostgres(pool)
	if err != nil {
		return nil, fmt.Errorf("open shared accounts: %w", err)
	}
	store, ok := raw.(storage)
	if !ok {
		return nil, errors.New("incomplete account storage")
	}
	if policy == nil {
		policy = pool
	}
	s := &Service{Pool: pool, Policy: policy}
	cfg := accounts.Config{Store: verifiedStore{store}, Clock: clock{}, Lifetime: 30 * 24 * time.Hour, IdleTimeout: 7 * 24 * time.Hour, Admit: s.admitted, Allow: allow, AllowLoopbackHTTP: strings.HasPrefix(c.AppURL, "http://")}
	var svc *accounts.Service
	if c.Encryption.KeyID != "" {
		svc, err = accounts.NewWithTOTP(cfg, accounts.TOTPConfig{Issuer: "calbridge", CurrentVersion: c.Encryption.KeyID, Key: func(id string) []byte { return c.Encryption.Keys[id] }})
	} else {
		svc, err = accounts.New(cfg)
	}
	if err != nil {
		return nil, fmt.Errorf("configure accounts: %w", err)
	}
	if c.SMTP.Enabled() {
		s.mailConfig = accountMail(ctx, c)
		svc, err = svc.WithMail(s.mailConfig)
		if err != nil {
			return nil, fmt.Errorf("configure account mail: %w", err)
		}
		svc, err = svc.WithEmailSignIn()
		if err != nil {
			return nil, fmt.Errorf("configure email sign-in: %w", err)
		}
	}
	// Account export and operator deletion also run with database settings alone.
	mode := accounts.SignupClosed
	if c.AppURL != "" {
		svc, err = svc.WithInvitations(accounts.InvitationConfig{Destination: c.AppURL + "/invite", Apply: s.Accept, Authorize: func(context.Context, accounts.Account, string, *accounts.ManagedInvitation) bool { return false }})
		if err != nil {
			return nil, fmt.Errorf("configure invitations: %w", err)
		}
		mode = accounts.SignupInvitationOnly
	}
	svc, err = svc.WithSignInPolicy(accounts.SignInPolicy{SignupMode: mode})
	if err != nil {
		return nil, fmt.Errorf("restrict signup: %w", err)
	}
	svc, err = svc.WithProfiles(func(_ context.Context, a accounts.Account, id uuid.UUID) bool { return a.ID == id })
	if err != nil {
		return nil, fmt.Errorf("enable profiles: %w", err)
	}
	svc, err = svc.WithAPIKeys(accounts.APIKeyConfig{Prefix: "calbridge_", Limit: 20, Create: func(context.Context, accounts.Account, string, *time.Time) bool { return true }, Use: func(context.Context, accounts.Account, accounts.APIKey, string, string) bool { return false }})
	if err != nil {
		return nil, fmt.Errorf("configure account keys: %w", err)
	}

	// All organizations are personal. Shared organizations will need a last-owner check.
	svc, err = svc.WithDeletion(accounts.DeletionConfig{Cleanup: func(ctx context.Context, id uuid.UUID, requested time.Time) (bool, error) {
		cleanup := account.Service{Pool: pool, Now: func() time.Time { return requested }, Logger: logger}
		pending, err := cleanup.Delete(ctx, id)
		if errors.Is(err, account.ErrNotFound) {
			return true, nil
		}
		return !pending, err
	}})
	if err != nil {
		return nil, fmt.Errorf("configure account deletion: %w", err)
	}
	u, err := url.Parse(c.AppURL)
	if err != nil {
		return nil, errors.New("invalid app URL")
	}
	if u.Scheme == "https" {
		if len(c.AllowedOrigins) == 0 {
			c.AllowedOrigins = []string{c.AppURL}
		}
		svc, err = svc.WithPasskeys(accounts.PasskeyConfig{RPID: u.Hostname(), Origins: c.AllowedOrigins, DisplayName: "calbridge", CookieName: "__Host-calbridge_keys", RequireUserVerification: true, CounterRejected: s.rejected})
		if err != nil {
			return nil, fmt.Errorf("CALBRIDGE_APP_URL or CALBRIDGE_ALLOWED_ORIGINS: configure passkeys: %w", err)
		}
	}
	s.Shared = svc
	return s, nil
}

type englishSignup struct{}

func signupLanguage(ctx context.Context) string {
	if ctx.Value(englishSignup{}) == true {
		return "en"
	}
	return "de"
}

// Handler carries the invitation language through the queued sign-in mail.
// Only Accept reads it on confirmation, so a login cannot change an existing preference.
func (s *Service) Handler(origin, session, csrf string) (http.Handler, error) {
	base, err := s.Shared.Handler(origin, session, csrf)
	if err != nil {
		return nil, fmt.Errorf("account handler: %w", err)
	}
	var english http.Handler
	if s.mailConfig.Submit != nil {
		// Submit runs after the request with its own context. Share the queue and
		// its concurrency limit, passing only the language to the worker.
		cfg := s.mailConfig
		cfg.Submit = func(work func(context.Context)) bool {
			return s.mailConfig.Submit(func(ctx context.Context) {
				work(context.WithValue(ctx, englishSignup{}, true))
			})
		}
		localized, err := s.Shared.WithMail(cfg)
		if err != nil {
			return nil, fmt.Errorf("configure English links: %w", err)
		}
		english, err = localized.Handler(origin, session, csrf)
		if err != nil {
			return nil, fmt.Errorf("configure English link handler: %w", err)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if english != nil && r.Method == http.MethodPost && r.URL.Path == "/v1/accounts/current/deletion" {
			if cookie, err := r.Cookie(session); err == nil {
				if person, err := s.Authenticate(r.Context(), cookie.Value); err == nil && person.Locale == "en" {
					english.ServeHTTP(w, r)
					return
				}
			}
		}
		if r.Header.Get("Accept-Language") == "en-US" {
			switch r.URL.Path {
			case "/v1/email-sign-ins":
				if english != nil {
					english.ServeHTTP(w, r)
					return
				}
			case "/v1/email-sign-ins/confirm":
				r = r.WithContext(context.WithValue(r.Context(), englishSignup{}, true))
			}
		}
		base.ServeHTTP(w, r)
	}), nil
}

type delivery struct {
	sender mail.Sender
	origin string
}

func (d delivery) Send(ctx context.Context, m accounts.Message) error {
	switch m.Purpose {
	case accounts.InvitationMail, accounts.InvitationConfirmation, accounts.Confirmation, accounts.PasswordReset, accounts.EmailSignIn, accounts.NewSignIn:
	// Use the standard account templates below.
	case accounts.DeletionConfirmation:
		m.Link = d.origin + "/account-deletion#" + m.Token
		expires := m.ExpiresAt.UTC().Format(time.RFC3339)
		m.Subject = "Calbridge · Konto löschen?"
		m.Body = "Für dein Calbridge-Konto mit dieser Adresse wurde die Löschung beantragt. Erst wenn du auf der verlinkten Seite bestätigst, endet dein Zugriff und Calbridge löscht dein Konto unwiderruflich. Der Link gilt bis " + expires + ". Ohne Bestätigung ändert sich nichts. Wenn du das nicht warst, ignoriere die E-Mail und prüfe deine Anmeldearten."
		if signupLanguage(ctx) == "en" {
			m.Subject = "Calbridge · Delete account?"
			m.Body = "Someone requested deletion of the Calbridge account with this address. Confirming on the linked page ends access and permanently deletes your account. The link expires at " + expires + ". Nothing changes without confirmation. If you did not ask for this, ignore this email and check your sign-in methods."
		}
	case accounts.DeletionCompleted:
		m.Token, m.Link = "", ""
		m.Subject = "Calbridge · Konto gelöscht / Account deleted"
		m.Body = "Calbridge hat dein Konto gelöscht. Entferne den Zugriff bei Microsoft und iCloud selbst.\n\nCalbridge deleted your account. Remove access at Microsoft and iCloud yourself."
	}
	if m.Link == "" && m.Token != "" {
		action := map[accounts.MailPurpose]string{accounts.EmailSignIn: "mailLogin", accounts.Confirmation: "confirmEmail", accounts.PasswordReset: "reset"}[m.Purpose]
		if action == "" {
			return errors.New("unknown account link")
		}
		if m.Purpose == accounts.EmailSignIn {
			tag := "de-DE"
			if signupLanguage(ctx) == "en" {
				tag = "en-US"
			}
			action += "&locale=" + tag
		}
		m.Link = d.origin + "/account-mail?action=" + action + "#" + m.Token
	}
	if m.Subject == "" {
		m.Subject = map[accounts.MailPurpose]string{accounts.Confirmation: "Confirm your email address", accounts.EmailSignIn: "Sign in to calbridge", accounts.PasswordReset: "Reset your password", accounts.NewSignIn: "New sign-in"}[m.Purpose]
		m.Subject = "calbridge · " + m.Subject
	}
	body := m.Body
	if body == "" {
		body = m.Subject + "\n" + m.EventTime.UTC().Format(time.RFC3339)
	}
	if m.Link != "" && !strings.Contains(body, m.Link) {
		body += "\n" + m.Link
	}
	return d.sender.Send(ctx, mail.Message{To: m.Recipient, Subject: m.Subject, Text: body})
}

func accountMail(root context.Context, c config.Config) accounts.MailConfig {
	return accounts.MailConfig{Mail: delivery{mail.NewSMTP(c.SMTP), c.AppURL}, PasswordReset: true, Submit: NewMailQueue(root)}
}

type mailRequestKey struct{}

// WithMailRequest marks address checks that use the mail allowance.
func WithMailRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, mailRequestKey{}, true)
}

// IsMailRequest reports whether the address check is for mail delivery.
func IsMailRequest(ctx context.Context) bool {
	sending, _ := ctx.Value(mailRequestKey{}).(bool)
	return sending
}

// NewMailQueue shares a bounded set of workers across account mail languages.
func NewMailQueue(root context.Context) func(func(context.Context)) bool {
	slots := make(chan struct{}, 16)
	return func(work func(context.Context)) bool {
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				// accounts-go checks the invitation address after submission.
				ctx, cancel := context.WithTimeout(WithMailRequest(root), time.Minute)
				defer cancel()
				work(ctx)
			}()
			return true
		default:
			return false
		}
	}
}

// CheckWrite compares the proof to the hash of this session.
func (s *Service) CheckWrite(ctx context.Context, token, proof string) (bool, error) {
	if len(token) != 43 || len(proof) != 43 {
		return false, nil
	}
	h, p := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(proof))
	expected, err := sqlcgen.New(s.Pool).SessionProof(ctx, h[:])
	if db.IsNoRows(err) {
		return false, ErrUnauthenticated
	}
	if err != nil {
		return false, fmt.Errorf("read session proof: %w", err)
	}
	return subtle.ConstantTimeCompare(expected, p[:]) == 1, nil
}
