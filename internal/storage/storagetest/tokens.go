// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package storagetest

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// This file holds the API token half of the fake: the tokens and the
// append-only MCP audit log. It imitates the same things the real tables
// do. Every read and write is bounded by the scope, FindByHash needs no
// scope like api_tokens_find_by_hash, and a second revoke of one token
// reports not found. WithUser here is not a transaction, so a test about
// a change and its audit row committing together belongs in the
// integration suite.

// APITokens returns the API token repository.
func (s *Store) APITokens() storage.APITokenRepository { return &apiTokens{store: s} }

// MCPAudit returns the MCP audit log repository.
func (s *Store) MCPAudit() storage.MCPAuditRepository { return &mcpAudit{store: s} }

// CountAPITokens reports how many tokens are stored.
func (s *Store) CountAPITokens() int { return s.count(func() int { return len(s.tokens) }) }

// AuditEntries returns every audit row of every user, in the order they
// were recorded, for a test asserting on what a call left behind.
func (s *Store) AuditEntries() []storage.MCPAuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]storage.MCPAuditEntry(nil), s.audit...)
}

// deleteTokensOf removes a user's audit rows and then its tokens, the
// order account deletion runs them in. The caller already holds the lock.
func (s *Store) deleteTokensOf(userID uuid.UUID) {
	kept := s.audit[:0]

	for _, entry := range s.audit {
		if entry.UserID != userID {
			kept = append(kept, entry)
		}
	}

	s.audit = kept

	for hash, id := range s.tokenHashes {
		if s.tokens[id].UserID == userID {
			delete(s.tokenHashes, hash)
		}
	}

	for id, token := range s.tokens {
		if token.UserID == userID {
			delete(s.tokens, id)
		}
	}

	order := s.tokenOrder[:0]

	for _, id := range s.tokenOrder {
		if _, ok := s.tokens[id]; ok {
			order = append(order, id)
		}
	}

	s.tokenOrder = order
}

type apiTokens struct{ store *Store }

// Create implements storage.APITokenRepository.
func (r *apiTokens) Create(_ context.Context, token storage.APIToken, hash []byte) (storage.APIToken, error) {
	return r.create(token, hash, 0, time.Time{})
}

// CreateWithinLimit implements storage.APITokenRepository. The count and
// the insert happen under one hold of the store's lock.
func (r *apiTokens) CreateWithinLimit(
	_ context.Context, token storage.APIToken, hash []byte, limit int, at time.Time,
) (storage.APIToken, error) {
	return r.create(token, hash, limit, at)
}

// create stores the token. A limit of zero or less skips the count.
func (r *apiTokens) create(token storage.APIToken, hash []byte, limit int, at time.Time) (storage.APIToken, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	scope, err := r.store.scoped()
	if err != nil {
		return storage.APIToken{}, err
	}

	if limit > 0 {
		live := 0

		for _, existing := range r.store.tokens {
			if existing.UserID == scope && existing.Usable(at) {
				live++
			}
		}

		if live >= limit {
			return storage.APIToken{}, storage.ErrLimitReached
		}
	}

	if token.UserID != scope {
		return storage.APIToken{}, storage.ErrNotFound
	}

	if _, taken := r.store.tokenHashes[string(hash)]; taken {
		return storage.APIToken{}, storage.ErrConflict
	}

	token.ID = uuid.New()
	token.RevokedAt = nil
	token.CreatedAt = fixedTime
	r.store.tokens[token.ID] = token
	r.store.tokenHashes[string(hash)] = token.ID
	r.store.tokenOrder = append(r.store.tokenOrder, token.ID)

	return token, nil
}

// List implements storage.APITokenRepository.
func (r *apiTokens) List(_ context.Context) ([]storage.APIToken, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	scope, err := r.store.scoped()
	if err != nil {
		return nil, err
	}

	var found []storage.APIToken

	for _, id := range r.store.tokenOrder {
		if token := r.store.tokens[id]; token.UserID == scope {
			found = append(found, token)
		}
	}

	return found, nil
}

// Revoke implements storage.APITokenRepository.
func (r *apiTokens) Revoke(_ context.Context, id uuid.UUID, at time.Time) (storage.APIToken, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	scope, err := r.store.scoped()
	if err != nil {
		return storage.APIToken{}, err
	}

	token, ok := r.store.tokens[id]
	if !ok || token.UserID != scope || token.RevokedAt != nil {
		return storage.APIToken{}, storage.ErrNotFound
	}

	token.RevokedAt = &at
	r.store.tokens[id] = token

	return token, nil
}

// FindByHash implements storage.APITokenRepository. It needs no scope.
func (r *apiTokens) FindByHash(_ context.Context, hash []byte) (storage.APIToken, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	id, ok := r.store.tokenHashes[string(hash)]
	if !ok {
		return storage.APIToken{}, storage.ErrNotFound
	}

	return r.store.tokens[id], nil
}

type mcpAudit struct{ store *Store }

// Record implements storage.MCPAuditRepository.
func (r *mcpAudit) Record(_ context.Context, entry storage.MCPAuditEntry) (storage.MCPAuditEntry, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	scope, err := r.store.scoped()
	if err != nil {
		return storage.MCPAuditEntry{}, err
	}

	// mcp_audit_log_user_id_token_id_fkey: the token has to be one of
	// the scoped user's own.
	if token, ok := r.store.tokens[entry.TokenID]; entry.UserID != scope || !ok || token.UserID != scope {
		return storage.MCPAuditEntry{}, storage.ErrNotFound
	}

	entry.ID = uuid.New()
	entry.CreatedAt = fixedTime
	r.store.audit = append(r.store.audit, entry)

	return entry, nil
}

// List implements storage.MCPAuditRepository.
func (r *mcpAudit) List(_ context.Context) ([]storage.MCPAuditEntry, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	scope, err := r.store.scoped()
	if err != nil {
		return nil, err
	}

	var found []storage.MCPAuditEntry

	for _, entry := range r.store.audit {
		if entry.UserID == scope {
			found = append(found, entry)
		}
	}

	return found, nil
}
