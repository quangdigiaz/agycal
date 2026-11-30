package handler

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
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

// oauthLinkCookieName carries the browser-bound token that ties an OAuth
// connect flow to the browser that will perform the provider consent. It is
// set on the connect endpoint's response for EVERY caller — including API-key
// initiations, which have no session to bind to — so the state is never a
// bearer credential usable by a different browser.
const oauthLinkCookieName = "calnode_oauth_link"

// errInvalidState is the single failure reason for every bad state — callers get
// the same generic message whether the blob failed to decrypt, is malformed,
// expired, or already consumed.
var errInvalidState = errors.New("invalid or expired state")

// oauthState is the parsed, decrypted state payload:
// provider | userID | nonce | issuedAt(unix). Fields are encrypted with the
// server key, so issuedAt cannot be forged and the nonce cannot be guessed.
type oauthState struct {
	Provider   string
	UserID     string
	Nonce      string
	IssuedAt   time.Time
	SessionID  string // filled from the oauth_states row, not the token
	CookieHash string // filled from the oauth_states row, not the token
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

// oauthLinkHash is the stored form of the link-cookie token: HMAC-SHA256 under
// the server encryption key, so a database read cannot mint a cookie that
// satisfies a recorded binding.
func (h *Handler) oauthLinkHash(token string) string {
	mac := hmac.New(sha256.New, h.encKey[:])
	mac.Write([]byte(token))
	return hex.EncodeToString(mac.Sum(nil))
}

// mintOAuthLink sets the browser-bound link cookie on the response and returns
// the hash to record on the oauth_states row. Called by every connect endpoint
// BEFORE minting the state, so the state always has at least one binding even
// when the caller authenticated with an API key.
func (h *Handler) mintOAuthLink(w http.ResponseWriter) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- HttpOnly/SameSite/Secure are all set; Secure is h.secureCookie (dynamic on BASE_URL scheme), which gosec's static check can't verify
		Name:     oauthLinkCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(oauthStateTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secureCookie,
	})
	return h.oauthLinkHash(token), nil
}

// mintOAuthState records a fresh single-use nonce for the connect flow and
// returns it. sessionID is the caller's session-cookie value ("" for API-key
// callers, who have no session to bind to); cookieHash is the HMAC of the link
// cookie just set on the response. At least one of the two must be present —
// an unbound state would be a bearer token, so writing one is an error.
func (h *Handler) mintOAuthState(ctx context.Context, userID, sessionID, cookieHash, provider string) (string, error) {
	if sessionID == "" && cookieHash == "" {
		return "", errors.New("oauth state: no browser binding (session or link cookie required)")
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	nonce := hex.EncodeToString(b)
	// Opportunistically prune rows that outlived the TTL — the table stays tiny.
	cutoff := time.Now().UTC().Add(-oauthStateTTL).Format(time.RFC3339Nano)
	_, _ = h.db.ExecContext(ctx, `DELETE FROM oauth_states WHERE created_at < ?`, cutoff)
	if _, err := h.db.ExecContext(ctx,
		`INSERT INTO oauth_states (nonce, user_id, session_id, cookie_hash, provider) VALUES (?, ?, ?, ?, ?)`,
		nonce, userID, sessionID, cookieHash, provider); err != nil {
		return "", err
	}
	return nonce, nil
}

// consumeOAuthState atomically deletes the nonce row — the single-use guarantee.
// A replayed (or never-issued) nonce finds no row. Returns errInvalidState on
// any inconsistency between the encrypted payload and the stored row.
func (h *Handler) consumeOAuthState(ctx context.Context, st oauthState) (oauthState, error) {
	var userID, sessionID, cookieHash, provider string
	err := h.db.QueryRowContext(ctx,
		`DELETE FROM oauth_states WHERE nonce = ? RETURNING user_id, session_id, cookie_hash, provider`,
		st.Nonce).Scan(&userID, &sessionID, &cookieHash, &provider)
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
	st.CookieHash = cookieHash
	return st, nil
}

// checkOAuthSession binds the callback to the browser that initiated the
// connect: it passes when EITHER the presented session cookie equals the
// session recorded at mint time OR the presented link cookie's hash equals the
// recorded cookie_hash. A state carries at least one binding by construction
// (mintOAuthState refuses to write an unbound row), so a callback that matches
// neither — a stranger's browser completing a flow it didn't start — is
// rejected. This closes the connect-CSRF where an API-key-initiated link, sent
// to a victim, attached the victim's provider credentials to the initiator.
func (h *Handler) checkOAuthSession(r *http.Request, st oauthState) bool {
	if st.SessionID == "" && st.CookieHash == "" {
		return false // unbound state: fail closed
	}
	if st.CookieHash != "" {
		if c, err := r.Cookie(oauthLinkCookieName); err == nil && c.Value != "" &&
			subtle.ConstantTimeCompare([]byte(h.oauthLinkHash(c.Value)), []byte(st.CookieHash)) == 1 {
			return true
		}
	}
	if st.SessionID != "" {
		if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" && c.Value == st.SessionID {
			return true
		}
	}
	return false
}

// sessionIDFromRequest returns the caller's session-cookie value (” for
// API-key-authenticated requests, which carry no cookie).
func sessionIDFromRequest(r *http.Request) string {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		return c.Value
	}
	return ""
}
