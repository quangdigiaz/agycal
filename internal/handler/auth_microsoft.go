package handler

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/microsoft"
)

// SetMicrosoftAuth configures Microsoft (Entra) OAuth sign-in. Identity only —
// openid/email/profile/User.Read; calendar access is a separate connection with its
// own scopes. Called from server.New when Microsoft credentials are configured.
// secure should be true when BASE_URL starts with https://.
func (h *Handler) SetMicrosoftAuth(clientID, clientSecret, tenant, redirectURL string, secure bool) {
	if tenant == "" {
		tenant = "common"
	}
	cfg := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Endpoint:     microsoft.AzureADEndpoint(tenant),
		RedirectURL:  redirectURL,
		Scopes:       []string{"openid", "email", "profile", "User.Read"},
	}
	h.authMu.Lock()
	h.microsoftAuth = cfg
	h.secureCookie = secure
	h.authMu.Unlock()
}

// LoginMicrosoft redirects to Microsoft's OAuth consent screen.
// GET /v1/auth/microsoft/login
func (h *Handler) LoginMicrosoft(w http.ResponseWriter, r *http.Request) {
	ma := h.getMicrosoftAuth()
	if ma == nil {
		http.Error(w, "Microsoft OAuth not configured", http.StatusServiceUnavailable)
		return
	}
	state, err := h.newOAuthState(w)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "auth: generate state", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// prompt=select_account so a cached SSO session can't silently pick the wrong one.
	http.Redirect(w, r, ma.AuthCodeURL(state, oauth2.AccessTypeOnline,
		oauth2.SetAuthURLParam("prompt", "select_account")), http.StatusFound)
}

// CallbackMicrosoft handles the OAuth redirect from Microsoft.
// GET /v1/auth/microsoft/callback
func (h *Handler) CallbackMicrosoft(w http.ResponseWriter, r *http.Request) {
	ma := h.getMicrosoftAuth()
	if ma == nil {
		http.Error(w, "Microsoft OAuth not configured", http.StatusServiceUnavailable)
		return
	}
	if !h.verifyOAuthState(w, r) {
		http.Redirect(w, r, "/admin/login?error=state", http.StatusFound)
		return
	}
	if r.URL.Query().Get("error") != "" {
		http.Redirect(w, r, "/admin/login?error=denied", http.StatusFound)
		return
	}

	tok, err := ma.Exchange(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		h.logger.ErrorContext(r.Context(), "auth: microsoft token exchange", "error", err)
		http.Redirect(w, r, "/admin/login?error=oauth", http.StatusFound)
		return
	}

	info, err := fetchMicrosoftIdentity(r.Context(), ma, tok)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "auth: microsoft user info", "error", err)
		http.Redirect(w, r, "/admin/login?error=userinfo", http.StatusFound)
		return
	}
	h.finishMicrosoftLogin(w, r, info)
}

// microsoftUserInfo is the subset of Graph /me fields used for sign-in.
type microsoftUserInfo struct {
	ID                string `json:"id"` // the stable object id (oid)
	Mail              string `json:"mail"`
	UserPrincipalName string `json:"userPrincipalName"`
}

// microsoftIdentity is what the login resolver gets to work with. OID+TID
// identify the Microsoft account immutably; Email is only trusted for local
// account resolution when it came from a non-guest userPrincipalName.
type microsoftIdentity struct {
	OID          string
	TID          string
	Email        string // lowercased; source decides EmailTrusted
	EmailTrusted bool   // true only when Email is a verified-domain UPN
}

// fetchMicrosoftIdentity reads the signed-in account from Graph /me plus the
// id_token, and returns the immutable identity (oid+tid) alongside the best
// email claim.
//
// Trust model: Graph `mail` is a user-editable profile property — a Microsoft
// account can set it to ANY address, including a Calnode user's email, without
// verification (the MSRC "unverified mail claim" advisory). It must therefore
// never be used on its own to pick a local account. The userPrincipalName is
// different: Entra ID enforces domain verification at the tenant level, so a
// member UPN is bound to a domain the tenant admin proved to Microsoft. The
// one UPN shape that ISN'T a real owned mailbox is a B2B guest's, synthesized
// as "user_domain.com#EXT#@resourcetenant.onmicrosoft.com" — not usable either.
//
// Resolution order: UPN (verified domain) → mail (explicitly UNTRUSTED: usable
// for display/first-binding diagnostics only, never for email-based account
// resolution). Tenants where mail==UPN keep working because the UPN is what
// gets used.
func fetchMicrosoftIdentity(ctx context.Context, cfg *oauth2.Config, tok *oauth2.Token) (*microsoftIdentity, error) {
	resp, err := cfg.Client(ctx, tok).Get("https://graph.microsoft.com/v1.0/me?$select=id,mail,userPrincipalName")
	if err != nil {
		return nil, fmt.Errorf("auth: graph /me request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("auth: graph /me status %d", resp.StatusCode)
	}
	var info microsoftUserInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("auth: decode graph /me: %w", err)
	}
	id := &microsoftIdentity{
		OID: strings.TrimSpace(info.ID),
		TID: microsoftTIDFromIDToken(tok),
	}
	if id.OID == "" {
		return nil, fmt.Errorf("auth: empty object id from Microsoft")
	}
	upn := strings.ToLower(strings.TrimSpace(info.UserPrincipalName))
	mail := strings.ToLower(strings.TrimSpace(info.Mail))
	switch {
	case upn != "" && !strings.Contains(upn, "#ext#"):
		id.Email, id.EmailTrusted = upn, true
	case mail != "":
		// B2B guest UPN or no UPN at all: `mail` is the only address we have,
		// and it is unverified — the resolver must not match a local user on it.
		id.Email, id.EmailTrusted = mail, false
	default:
		return nil, fmt.Errorf("auth: Microsoft account exposes no usable email or UPN")
	}
	return id, nil
}

// microsoftTIDFromIDToken extracts the `tid` (tenant) claim from the OAuth
// response's id_token. "" when absent — the binding then relies on oid alone,
// which is globally unique in Entra.
func microsoftTIDFromIDToken(tok *oauth2.Token) string {
	raw, _ := tok.Extra("id_token").(string)
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		TID string `json:"tid"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	return claims.TID
}

// finishMicrosoftLogin resolves the Microsoft identity to a local user and
// starts a session. Resolution order:
//
//  1. A recorded binding (users.microsoft_oid, + microsoft_tid when both are
//     known) is authoritative — it wins regardless of the email claims.
//  2. Otherwise a trusted email (verified-domain UPN) may match a local user —
//     but only when that user has NO prior Microsoft binding; the oid+tid is
//     then recorded so later logins resolve by identity, not by mutable email.
//     A user already bound to a DIFFERENT Microsoft identity is never taken
//     over by an email match.
//  3. An untrusted email (only `mail` available) cannot resolve an unbound
//     account at all — the login is rejected.
//
// Residual risk, documented: on a user's FIRST Microsoft login the UPN→email
// match still trusts that the Entra tenant legitimately owns the UPN's domain.
// A tenant admin can mint a UPN under any domain verified to that tenant, so
// the residual exposure is an attacker controlling a tenant that verified the
// victim's mail domain — in which case they could issue passwords for that
// mailbox anyway. There is no operator-facing "connect Microsoft" linking
// surface today; adding one would let the binding be established explicitly
// instead of by first login.
func (h *Handler) finishMicrosoftLogin(w http.ResponseWriter, r *http.Request, info *microsoftIdentity) {
	ctx := r.Context()

	// 1. Bound identity lookup.
	var userID, storedTID string
	var archivedAt sql.NullString
	err := h.db.QueryRowContext(ctx,
		`SELECT id, COALESCE(microsoft_tid,''), archived_at FROM users WHERE microsoft_oid = ?`,
		info.OID).Scan(&userID, &storedTID, &archivedAt)
	if err == nil {
		if info.TID != "" && storedTID != "" && info.TID != storedTID {
			// Same oid, different tenant — impossible for a genuine Entra
			// account; treat as a conflict and fail closed.
			h.logger.WarnContext(ctx, "auth: microsoft login tid mismatch on bound oid", "user_id", userID)
			http.Redirect(w, r, "/admin/login?error=no_account", http.StatusFound)
			return
		}
		if archivedAt.Valid {
			http.Redirect(w, r, "/admin/login?error=archived", http.StatusFound)
			return
		}
		h.completeOAuthLogin(w, r, userID)
		return
	}
	if err != sql.ErrNoRows {
		h.logger.ErrorContext(ctx, "auth: microsoft binding lookup", "error", err)
		http.Redirect(w, r, "/admin/login?error=session", http.StatusFound)
		return
	}

	// 2. No binding: only a trusted (verified-domain UPN) email may resolve.
	if !info.EmailTrusted {
		h.logger.WarnContext(ctx, "auth: microsoft login with unverified mail claim only", "email", info.Email)
		http.Redirect(w, r, "/admin/login?error=no_account", http.StatusFound)
		return
	}
	var boundOID string
	err = h.db.QueryRowContext(ctx,
		`SELECT id, COALESCE(microsoft_oid,''), archived_at FROM users WHERE email = ?`,
		info.Email).Scan(&userID, &boundOID, &archivedAt)
	if err == sql.ErrNoRows {
		h.logger.WarnContext(ctx, "auth: no account for email", "email", info.Email)
		http.Redirect(w, r, "/admin/login?error=no_account", http.StatusFound)
		return
	}
	if err != nil {
		h.logger.ErrorContext(ctx, "auth: microsoft email lookup", "error", err)
		http.Redirect(w, r, "/admin/login?error=session", http.StatusFound)
		return
	}
	if archivedAt.Valid {
		http.Redirect(w, r, "/admin/login?error=archived", http.StatusFound)
		return
	}
	if boundOID != "" {
		// Email matches a user bound to a different Microsoft identity — an
		// email claim must not override an existing binding.
		h.logger.WarnContext(ctx, "auth: microsoft login email matched a differently-bound user", "user_id", userID)
		http.Redirect(w, r, "/admin/login?error=no_account", http.StatusFound)
		return
	}
	// First-claim binding: record oid+tid so this Microsoft identity — and only
	// it — resolves to this user from now on.
	if _, err := h.db.ExecContext(ctx,
		`UPDATE users SET microsoft_oid = ?, microsoft_tid = ? WHERE id = ?`,
		info.OID, info.TID, userID); err != nil {
		h.logger.ErrorContext(ctx, "auth: record microsoft binding", "error", err)
		http.Redirect(w, r, "/admin/login?error=session", http.StatusFound)
		return
	}
	h.completeOAuthLogin(w, r, userID)
}
