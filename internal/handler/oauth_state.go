package handler

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// oauthStateTTL bounds how long a minted OAuth state stays redeemable.
const oauthStateTTL = 10 * time.Minute

// errInvalidState is the single failure reason for every bad state — callers get
// the same generic message whether the blob failed to decrypt, is malformed,
// expired, or already consumed.
var errInvalidState = errors.New("invalid or expired state")

// oauthState is the parsed, decrypted state payload:
// provider | userID | nonce | issuedAt(unix). Fields are encrypted with the
// server key, so issuedAt cannot be forged and the nonce cannot be guessed.
type oauthState struct {
	Provider  string
	UserID    string
	Nonce     string
	IssuedAt  time.Time
	SessionID string // filled from the oauth_states row, not the token
}

// encodeOAuthState builds the plaintext payload that gets encrypted into the
// provider's state parameter.
func encodeOAuthState(provider, userID, nonce string, issuedAt time.Time) string {
	return strings.Join([]string{provider, userID, nonce,
		strconv.FormatInt(issuedAt.Unix(), 10)}, stateSep)
}

// parseOAuthState splits a decrypted payload into its fields. Legacy states
// (provider|userID, no nonce/issuedAt) fail closed here.
func parseOAuthState(raw string) (oauthState, error) {
	parts := strings.Split(raw, stateSep)
	if len(parts) != 4 {
		return oauthState{}, errInvalidState
	}
	unix, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return oauthState{}, errInvalidState
	}
	st := oauthState{
		Provider: parts[0],
		UserID:   parts[1],
		Nonce:    parts[2],
		IssuedAt: time.Unix(unix, 0).UTC(),
	}
	if st.Provider == "" || st.UserID == "" || st.Nonce == "" {
		return oauthState{}, errInvalidState
	}
	if time.Since(st.IssuedAt) > oauthStateTTL || st.IssuedAt.After(time.Now().Add(time.Minute)) {
		return oauthState{}, errInvalidState
	}
	return st, nil
}

// mintOAuthState records a fresh single-use nonce for the connect flow and
// returns it. sessionID is the caller's session-cookie value ('' for API-key
// callers, who have no session to bind to).
func (h *Handler) mintOAuthState(ctx context.Context, userID, sessionID, provider string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	nonce := hex.EncodeToString(b)
	// Opportunistically prune rows that outlived the TTL — the table stays tiny.
	cutoff := time.Now().UTC().Add(-oauthStateTTL).Format(time.RFC3339Nano)
	_, _ = h.db.ExecContext(ctx, `DELETE FROM oauth_states WHERE created_at < ?`, cutoff)
	if _, err := h.db.ExecContext(ctx,
		`INSERT INTO oauth_states (nonce, user_id, session_id, provider) VALUES (?, ?, ?, ?)`,
		nonce, userID, sessionID, provider); err != nil {
		return "", err
	}
	return nonce, nil
}

// consumeOAuthState atomically deletes the nonce row — the single-use guarantee.
// A replayed (or never-issued) nonce finds no row. Returns errInvalidState on
// any inconsistency between the encrypted payload and the stored row.
func (h *Handler) consumeOAuthState(ctx context.Context, st oauthState) (oauthState, error) {
	var userID, sessionID, provider string
	err := h.db.QueryRowContext(ctx,
		`DELETE FROM oauth_states WHERE nonce = ? RETURNING user_id, session_id, provider`,
		st.Nonce).Scan(&userID, &sessionID, &provider)
	if err == sql.ErrNoRows {
		return oauthState{}, errInvalidState
	}
	if err != nil {
		return oauthState{}, fmt.Errorf("oauth state: %w", err)
	}
	if userID != st.UserID || provider != st.Provider {
		return oauthState{}, errInvalidState
	}
	st.SessionID = sessionID
	return st, nil
}

// checkOAuthSession rejects the callback when it arrives on a DIFFERENT valid
// session than the one that minted the state (the connect-CSRF case). An
// unauthenticated callback is allowed — the consumed single-use nonce is the
// capability — which keeps cookie-less/redirect flows working; the tradeoff is
// that a logged-out browser can still complete a flow its link started.
func (h *Handler) checkOAuthSession(r *http.Request, st oauthState) bool {
	if st.SessionID == "" {
		return true // minted via API key; nothing to bind to
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" || c.Value == st.SessionID {
		return true // no session presented, or the same session
	}
	// A different cookie: only reject when it resolves to a real session —
	// a stale/forged cookie isn't evidence of a session swap.
	if _, _, ok := h.sessionUser(r); ok {
		return false
	}
	return true
}

// sessionIDFromRequest returns the caller's session-cookie value ('' for
// API-key-authenticated requests, which carry no cookie).
func sessionIDFromRequest(r *http.Request) string {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		return c.Value
	}
	return ""
}
