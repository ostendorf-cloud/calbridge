// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi

// LoginError and SignUpError are the two places this package decides
// what an internal/auth refusal is answered with. They are exported to
// a test only: reaching the shed path through a real request would mean
// holding every one of internal/auth's derivation slots for the length
// of the request, which is a race to arrange and nothing to do with what
// the mapping has to get right. ProviderSignInError is the third, for the
// refusals a provider callback can end in.
var (
	LoginError          = loginError
	SignUpError         = signUpError
	ProviderSignInError = providerSignInError
)

// NewSPAHandler is exported to a test only: it lets the escaping of the
// public site and MCP URLs be tested on their own, with a value NewHandler refuses
// because the legal redirects need a bare origin.
var NewSPAHandler = newSPAHandler
