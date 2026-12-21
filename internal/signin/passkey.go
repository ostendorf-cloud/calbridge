// SPDX-License-Identifier: Elastic-2.0

package signin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

// The passkeys follow decisions/0011-passkeys.md.
const (
	// ProviderPasskey is the provider of the identities that are passkeys. The subject is the
	// credential ID in base64url without padding.
	ProviderPasskey = "passkey"
	// CeremonyLifetime is how long a registration or a sign-in with a passkey may take.
	CeremonyLifetime = 5 * time.Minute

	ceremonyRegister = "register"
	ceremonyLogin    = "login"

	// relyingPartyName is the name the authenticator shows next to the passkey.
	relyingPartyName = "calbridge"
	// auditCounterRejected is the action written when the counter of a passkey went back.
	auditCounterRejected = "identity.passkey_counter_rejected"
)

var (
	// ErrPasskeysOff is the error of a server that has no relying party: its address is not set.
	ErrPasskeysOff = errors.New("signin: passkeys are off")
	// ErrCounterRegression is the error of a sign-in whose counter did not rise above a counter
	// that is above 0. The credential is kept and the refusal is in the audit trail.
	ErrCounterRegression = errors.New("signin: the counter of the passkey went back")
)

// NewWebAuthn builds the relying party. The ID is the host name of appURL without the port. The
// origins are the allowed origins of the API.
func NewWebAuthn(appURL string, origins []string) (*webauthn.WebAuthn, error) {
	u, err := url.Parse(appURL)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("is not an address with a host name")
	}
	for _, o := range origins {
		// The library takes any string as an origin. A passkey needs a real one.
		ou, err := url.Parse(o)
		if err != nil || (ou.Scheme != "https" && ou.Scheme != "http") || ou.Hostname() == "" {
			return nil, errors.New("holds an origin that is not an http or https address with a host name")
		}
	}
	w, err := webauthn.New(&webauthn.Config{
		RPID:          u.Hostname(),
		RPDisplayName: relyingPartyName,
		RPOrigins:     origins,
	})
	if err != nil {
		return nil, fmt.Errorf("relying party: %w", err)
	}
	return w, nil
}

// publicKeyOptions is the document the browser takes: the options under the key publicKey.
type publicKeyOptions struct {
	PublicKey any `json:"publicKey"`
}

// passkeyUser is an account as the WebAuthn library sees it.
type passkeyUser struct {
	id          uuid.UUID
	name        string
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte                         { return u.id[:] }
func (u passkeyUser) WebAuthnName() string                       { return u.name }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.name }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// storedCredential is what is kept of a passkey.
type storedCredential struct {
	subject         string
	publicKey       []byte
	signCount       int64
	transports      []string
	aaguid          []byte
	backupEligible  bool
	backupState     bool
	attestationType string
}

func (c storedCredential) credential() (webauthn.Credential, error) {
	id, err := base64.RawURLEncoding.DecodeString(c.subject)
	if err != nil {
		return webauthn.Credential{}, fmt.Errorf("decode credential id: %w", err)
	}
	flags := protocol.FlagUserPresent | protocol.FlagUserVerified
	if c.backupEligible {
		flags |= protocol.FlagBackupEligible
	}
	if c.backupState {
		flags |= protocol.FlagBackupState
	}
	transports := make([]protocol.AuthenticatorTransport, 0, len(c.transports))
	for _, t := range c.transports {
		transports = append(transports, protocol.AuthenticatorTransport(t))
	}
	return webauthn.Credential{
		ID:              id,
		PublicKey:       c.publicKey,
		AttestationType: c.attestationType,
		Transport:       transports,
		Flags:           webauthn.NewCredentialFlags(flags),
		Authenticator:   webauthn.Authenticator{AAGUID: c.aaguid, SignCount: uint32(max(0, min(c.signCount, 1<<32-1)))}, //nolint:gosec // G115: clamped to the range of uint32.
	}, nil
}

// accountUser reads the account and its passkeys.
func (s *Service) accountUser(ctx context.Context, q *sqlcgen.Queries, accountID uuid.UUID) (passkeyUser, error) {
	account, err := q.GetAccount(ctx, accountID)
	if err != nil {
		if db.IsNoRows(err) {
			return passkeyUser{}, ErrAttempt
		}
		return passkeyUser{}, fmt.Errorf("read account: %w", err)
	}
	rows, err := q.ListPasskeyCredentialsOfAccount(ctx, accountID)
	if err != nil {
		return passkeyUser{}, fmt.Errorf("list passkeys: %w", err)
	}
	user := passkeyUser{id: accountID, name: account.DisplayName}
	for _, r := range rows {
		c, err := storedCredential{
			subject: r.Subject, publicKey: r.PublicKey, signCount: r.SignCount, transports: r.Transports,
			aaguid: r.Aaguid, backupEligible: r.BackupEligible, backupState: r.BackupState, attestationType: r.AttestationType,
		}.credential()
		if err != nil {
			return passkeyUser{}, err
		}
		user.credentials = append(user.credentials, c)
	}
	return user, nil
}

// storeCeremony saves the session data of a ceremony and returns the token for the browser.
func (s *Service) storeCeremony(ctx context.Context, kind string, accountID uuid.UUID, session *webauthn.SessionData) (string, error) {
	data, err := json.Marshal(session)
	if err != nil {
		return "", fmt.Errorf("encode session data: %w", err)
	}
	token, hash, err := invitation.NewToken(s.random())
	if err != nil {
		return "", err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("make id: %w", err)
	}
	var account *uuid.UUID
	if accountID != uuid.Nil {
		account = &accountID
	}
	now := s.now()
	if err := sqlcgen.New(s.Pool).InsertPasskeyCeremony(ctx, sqlcgen.InsertPasskeyCeremonyParams{
		ID: id, BrowserHash: hash, Kind: kind, AccountID: account, SessionData: data, Now: now, ExpiresAt: now.Add(CeremonyLifetime),
	}); err != nil {
		return "", fmt.Errorf("insert ceremony: %w", err)
	}
	return token, nil
}

// takeCeremony deletes the ceremony of the browser token and returns its session data. It can be
// taken once. A ceremony of another kind, another account or one that is over is ErrAttempt, and
// it is gone then too.
func (s *Service) takeCeremony(ctx context.Context, kind string, accountID uuid.UUID, browserToken string) (webauthn.SessionData, error) {
	hash, err := invitation.ParseToken(browserToken)
	if err != nil {
		return webauthn.SessionData{}, ErrAttempt
	}
	row, err := sqlcgen.New(s.Pool).TakePasskeyCeremony(ctx, hash)
	if db.IsNoRows(err) {
		return webauthn.SessionData{}, ErrAttempt
	}
	if err != nil {
		return webauthn.SessionData{}, fmt.Errorf("take ceremony: %w", err)
	}
	if row.Kind != kind || !s.now().Before(row.ExpiresAt) {
		return webauthn.SessionData{}, ErrAttempt
	}
	if kind == ceremonyRegister && (row.AccountID == nil || *row.AccountID != accountID) {
		return webauthn.SessionData{}, ErrAttempt
	}
	var session webauthn.SessionData
	if err := json.Unmarshal(row.SessionData, &session); err != nil {
		return webauthn.SessionData{}, fmt.Errorf("decode session data: %w", err)
	}
	return session, nil
}

// BeginRegistration starts the registration of a passkey for the account. It returns the options
// for the browser as JSON and the token for the cookie that binds the ceremony to the browser.
func (s *Service) BeginRegistration(ctx context.Context, accountID uuid.UUID) ([]byte, string, error) {
	if s.WebAuthn == nil {
		return nil, "", ErrPasskeysOff
	}
	q := sqlcgen.New(s.Pool)
	if err := q.DeleteExpiredPasskeyCeremonies(ctx, s.now()); err != nil {
		return nil, "", fmt.Errorf("delete expired ceremonies: %w", err)
	}
	user, err := s.accountUser(ctx, q, accountID)
	if err != nil {
		return nil, "", err
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(user.credentials))
	for _, c := range user.credentials {
		exclude = append(exclude, c.Descriptor())
	}
	creation, session, err := s.WebAuthn.BeginRegistration(user,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			RequireResidentKey: protocol.ResidentKeyRequired(),
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			UserVerification:   protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(exclude),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
	)
	if err != nil {
		return nil, "", fmt.Errorf("begin registration: %w", err)
	}
	options, err := json.Marshal(publicKeyOptions{PublicKey: creation.Response})
	if err != nil {
		return nil, "", fmt.Errorf("encode options: %w", err)
	}
	token, err := s.storeCeremony(ctx, ceremonyRegister, accountID, session)
	if err != nil {
		return nil, "", err
	}
	return options, token, nil
}

// FinishRegistration checks the answer of the device and adds the passkey to the account. The
// ceremony is used up whatever the outcome. Every failure of the ceremony or of the check is
// ErrAttempt. A credential that belongs to an account already is ErrIdentityInUse. It returns
// the new identity.
func (s *Service) FinishRegistration(ctx context.Context, accountID uuid.UUID, browserToken string, body []byte) (Identity, error) {
	if s.WebAuthn == nil {
		return Identity{}, ErrPasskeysOff
	}
	session, err := s.takeCeremony(ctx, ceremonyRegister, accountID, browserToken)
	if err != nil {
		return Identity{}, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
	if err != nil {
		return Identity{}, ErrAttempt
	}
	user, err := s.accountUser(ctx, sqlcgen.New(s.Pool), accountID)
	if err != nil {
		return Identity{}, err
	}
	credential, err := s.WebAuthn.CreateCredential(user, session, parsed)
	if err != nil {
		return Identity{}, ErrAttempt
	}
	var added Identity
	err = db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		added, err = s.AddPasskey(ctx, tx, accountID, credential)
		return err
	})
	if err != nil {
		return Identity{}, err
	}
	return added, nil
}

// AddPasskey adds the credential to the account as an identity, inside the transaction tx of the
// caller. It is the third writer of identities, next to ResolveSignIn and LinkIdentity. A
// credential that is on an account already, this one or another, is ErrIdentityInUse.
func (s *Service) AddPasskey(ctx context.Context, tx pgx.Tx, accountID uuid.UUID, credential *webauthn.Credential) (Identity, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Identity{}, fmt.Errorf("make id: %w", err)
	}
	subject := base64.RawURLEncoding.EncodeToString(credential.ID)
	if err := s.addIdentity(ctx, tx, accountID, id, ProviderPasskey, Claims{Subject: subject}); err != nil {
		if db.IsUniqueViolation(err, "identities_provider_subject_key") {
			return Identity{}, ErrIdentityInUse
		}
		return Identity{}, err
	}
	aaguid := credential.Authenticator.AAGUID
	if len(aaguid) != 16 {
		aaguid = make([]byte, 16)
	}
	transports := make([]string, 0, len(credential.Transport))
	for _, t := range credential.Transport {
		transports = append(transports, string(t))
	}
	now := s.now()
	if err := sqlcgen.New(tx).InsertPasskeyCredential(ctx, sqlcgen.InsertPasskeyCredentialParams{
		IdentityID: id, PublicKey: credential.PublicKey, SignCount: int64(credential.Authenticator.SignCount),
		Transports: transports, Aaguid: aaguid, BackupEligible: credential.Flags.BackupEligible,
		BackupState: credential.Flags.BackupState, AttestationType: credential.AttestationType, Now: now,
	}); err != nil {
		return Identity{}, fmt.Errorf("insert passkey: %w", err)
	}
	return Identity{ID: id, Provider: ProviderPasskey, CreatedAt: now, LastUsedAt: now}, nil
}

// BeginLogin starts a sign-in with a discoverable passkey. The options name no credential, and
// the ceremony belongs to no account.
func (s *Service) BeginLogin(ctx context.Context) ([]byte, string, error) {
	if s.WebAuthn == nil {
		return nil, "", ErrPasskeysOff
	}
	if err := sqlcgen.New(s.Pool).DeleteExpiredPasskeyCeremonies(ctx, s.now()); err != nil {
		return nil, "", fmt.Errorf("delete expired ceremonies: %w", err)
	}
	assertion, session, err := s.WebAuthn.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, "", fmt.Errorf("begin login: %w", err)
	}
	options, err := json.Marshal(publicKeyOptions{PublicKey: assertion.Response})
	if err != nil {
		return nil, "", fmt.Errorf("encode options: %w", err)
	}
	token, err := s.storeCeremony(ctx, ceremonyLogin, uuid.Nil, session)
	if err != nil {
		return nil, "", err
	}
	return options, token, nil
}

// FinishLogin checks the answer of the device and opens a session. It never creates an account
// or an identity. An unknown credential, a user handle that is not the account of the credential,
// a bad signature and a ceremony that is missing, used or over are all ErrAttempt, and the
// ceremony is used up. A counter that did not rise above a counter above 0 is
// ErrCounterRegression, and a disabled account is ErrNotAllowed.
func (s *Service) FinishLogin(ctx context.Context, browserToken string, body []byte) (uuid.UUID, string, error) {
	if s.WebAuthn == nil {
		return uuid.Nil, "", ErrPasskeysOff
	}
	session, err := s.takeCeremony(ctx, ceremonyLogin, uuid.Nil, browserToken)
	if err != nil {
		return uuid.Nil, "", err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		return uuid.Nil, "", ErrAttempt
	}
	q := sqlcgen.New(s.Pool)
	var row sqlcgen.GetPasskeyCredentialBySubjectRow
	// A database error is no refusal: it ends as an error of the server, not as ErrAttempt.
	var lookupErr error
	lookup := func(rawID, userHandle []byte) (webauthn.User, error) {
		var err error
		row, err = q.GetPasskeyCredentialBySubject(ctx, base64.RawURLEncoding.EncodeToString(rawID))
		if err != nil {
			if !db.IsNoRows(err) {
				lookupErr = err
			}
			return nil, err
		}
		if string(userHandle) != string(row.AccountID[:]) {
			return nil, errors.New("the user handle is not the account of the credential")
		}
		c, err := storedCredential{
			subject: base64.RawURLEncoding.EncodeToString(rawID), publicKey: row.PublicKey, signCount: row.SignCount,
			transports: row.Transports, aaguid: row.Aaguid, backupEligible: row.BackupEligible,
			backupState: row.BackupState, attestationType: row.AttestationType,
		}.credential()
		if err != nil {
			return nil, err
		}
		return passkeyUser{id: row.AccountID, credentials: []webauthn.Credential{c}}, nil
	}
	_, credential, err := s.WebAuthn.ValidatePasskeyLogin(lookup, session, parsed)
	if lookupErr != nil {
		return uuid.Nil, "", fmt.Errorf("read passkey: %w", lookupErr)
	}
	if err != nil {
		return uuid.Nil, "", ErrAttempt
	}

	count := int64(parsed.Response.AuthenticatorData.Counter)
	if row.SignCount > 0 && count <= row.SignCount {
		err := db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
			return s.auditIdentity(ctx, tx, row.AccountID, row.IdentityID, auditCounterRejected)
		})
		if err != nil {
			return uuid.Nil, "", err
		}
		return uuid.Nil, "", ErrCounterRegression
	}

	var token string
	err = db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		tq := sqlcgen.New(tx)
		account, err := tq.GetAccount(ctx, row.AccountID)
		if err != nil {
			return fmt.Errorf("read account: %w", err)
		}
		if account.State != "active" {
			return ErrNotAllowed
		}
		now := s.now()
		if err := tq.UpdatePasskeyCredentialUse(ctx, sqlcgen.UpdatePasskeyCredentialUseParams{
			IdentityID: row.IdentityID, SignCount: count, BackupState: credential.Flags.BackupState, Now: now,
		}); err != nil {
			return fmt.Errorf("update passkey: %w", err)
		}
		if err := tq.TouchIdentity(ctx, sqlcgen.TouchIdentityParams{ID: row.IdentityID, Email: "", Now: now}); err != nil {
			return fmt.Errorf("touch identity: %w", err)
		}
		token, err = s.CreateSession(ctx, tx, row.AccountID)
		return err
	})
	if err != nil {
		return uuid.Nil, "", err
	}
	return row.AccountID, token, nil
}
