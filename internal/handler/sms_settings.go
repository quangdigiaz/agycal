package handler

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/calnode/calnode/internal/secret"
)

// smsSettingsJSON is the admin view of the SMS provider config (migration
// 00079). The Twilio auth token is write-only: GET returns has_token instead of
// the secret, matching how smtp_pass_enc is never echoed.
type smsSettingsJSON struct {
	Provider          string `json:"provider"` // "" | "log" | "webhook" | "twilio"
	WebhookURL        string `json:"webhook_url"`
	TwilioSID         string `json:"twilio_account_sid"`
	TwilioFrom        string `json:"twilio_from"`
	HasTwilioToken    bool   `json:"has_twilio_token"`
	DailyLimit        int    `json:"daily_limit"` // billed segments per UTC day; 0 = unlimited
	SegmentsUsedToday int    `json:"segments_used_today"`
}

// GetSMSSettings handles GET /v1/settings/sms (admin).
func (h *Handler) GetSMSSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	_ = user
	var out smsSettingsJSON
	var token, tokenEnc string
	err := h.db.QueryRowContext(r.Context(), `
		SELECT sms_provider, sms_webhook_url, sms_twilio_sid, sms_twilio_token,
		       sms_twilio_token_enc, sms_twilio_from, sms_daily_limit
		FROM server_settings WHERE id = 1`).
		Scan(&out.Provider, &out.WebhookURL, &out.TwilioSID, &token,
			&tokenEnc, &out.TwilioFrom, &out.DailyLimit)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out.HasTwilioToken = token != "" || tokenEnc != ""
	var used int
	if err := h.db.QueryRowContext(r.Context(), `
		SELECT COALESCE(SUM(segments), 0) FROM sms_log
		WHERE status = 'sent' AND created_at >= strftime('%Y-%m-%dT00:00:00Z','now')`).Scan(&used); err == nil {
		out.SegmentsUsedToday = used
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// UpdateSMSSettings handles PATCH /v1/settings/sms (admin). Every field is
// optional; the Twilio token is write-only — omit it to keep the stored one,
// send "" to clear — and is stored encrypted in sms_twilio_token_enc so the
// masked GET round-trips safely.
func (h *Handler) UpdateSMSSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	_ = user
	var req struct {
		Provider    *string `json:"provider"`
		WebhookURL  *string `json:"webhook_url"`
		TwilioSID   *string `json:"twilio_account_sid"`
		TwilioToken *string `json:"twilio_auth_token"`
		TwilioFrom  *string `json:"twilio_from"`
		DailyLimit  *int    `json:"daily_limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Provider != nil {
		switch *req.Provider {
		case "", "log", "webhook", "twilio":
		default:
			h.writeError(w, http.StatusBadRequest, "provider must be '', 'log', 'webhook' or 'twilio'")
			return
		}
	}
	if req.DailyLimit != nil && *req.DailyLimit < 0 {
		h.writeError(w, http.StatusBadRequest, "daily_limit cannot be negative (0 = unlimited)")
		return
	}
	if req.WebhookURL != nil && *req.WebhookURL != "" {
		u, err := url.ParseRequestURI(*req.WebhookURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			h.writeError(w, http.StatusBadRequest, "webhook_url must be a valid http or https URL")
			return
		}
		// Validate only when the URL actually changes: the editor round-trips the
		// whole form, so re-checking an unchanged URL would make an install with a
		// legitimately stored (now-rejected) URL unsaveable — while the dial-time
		// SSRF guard (netutil.SafeTransportAllowing) still enforces on every send.
		var storedURL string
		if err := h.db.QueryRowContext(r.Context(),
			`SELECT sms_webhook_url FROM server_settings WHERE id = 1`).Scan(&storedURL); err != nil {
			h.writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if *req.WebhookURL != storedURL {
			if err := validateWebhookURL(r.Context(), u, h.webhookAllowedCIDRs); err != nil {
				h.writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	var sets []string
	var args []any
	set := func(col string, v any) { sets = append(sets, col+" = ?"); args = append(args, v) }
	if req.Provider != nil {
		set("sms_provider", *req.Provider)
	}
	if req.WebhookURL != nil {
		set("sms_webhook_url", *req.WebhookURL)
	}
	if req.TwilioSID != nil {
		set("sms_twilio_sid", *req.TwilioSID)
	}
	if req.TwilioToken != nil {
		// Pointer semantics like storeEmailSecret: omitted = keep, "" = clear,
		// non-empty = encrypt into sms_twilio_token_enc. The legacy plaintext
		// column is always blanked so cleartext stops landing in backups.
		enc := ""
		if *req.TwilioToken != "" {
			var err error
			enc, err = secret.Encrypt(h.encKey, *req.TwilioToken)
			if err != nil {
				h.logger.ErrorContext(r.Context(), "encrypt twilio token", "error", err)
				h.writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
		}
		set("sms_twilio_token_enc", enc)
		set("sms_twilio_token", "")
	}
	if req.TwilioFrom != nil {
		set("sms_twilio_from", *req.TwilioFrom)
	}
	if req.DailyLimit != nil {
		set("sms_daily_limit", *req.DailyLimit)
	}
	if len(sets) == 0 {
		h.writeError(w, http.StatusBadRequest, "nothing to update")
		return
	}
	set("updated_at", "datetime('now')")
	// updated_at needs a literal, not a bound value — fix the last clause.
	sets[len(sets)-1] = "updated_at = datetime('now')"
	args = args[:len(args)-1]
	_, err := h.db.ExecContext(r.Context(),
		"UPDATE server_settings SET "+strings.Join(sets, ", ")+" WHERE id = 1", args...)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "update sms settings", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.GetSMSSettings(w, r)
}
