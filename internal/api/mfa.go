package api

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"rsc.io/qr"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/token"
	"github.com/abnormisdictum/odrerir/internal/totp"
)

func totpContext(userID string) string { return "totp:" + userID }

// checkSecondFactor accepts a current TOTP code or an unused recovery code.
func (a *API) checkSecondFactor(r *http.Request, userID, code string) (bool, error) {
	code = strings.TrimSpace(code)
	u, err := a.store.UserByID(r.Context(), userID)
	if err != nil || u.TOTPSecretEnc == nil {
		return false, err
	}
	if len(code) == 6 {
		secret, err := a.box.Open(u.TOTPSecretEnc, totpContext(u.ID))
		if err != nil {
			return false, err
		}
		step, ok := totp.Verify(secret, code, time.Now(), u.TOTPLastStep)
		if !ok {
			return false, nil
		}
		// Atomic: if another request used this step first, this one fails.
		if err := a.store.UseTOTPStep(r.Context(), u.ID, step); errors.Is(err, store.ErrNotFound) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		return true, nil
	}
	err = a.store.UseRecoveryCode(r.Context(), u.ID, token.Hash(normRecovery(code)))
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// verifyMFA completes a password sign-in with the second factor.
func (a *API) verifyMFA(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if !a.mfaLimit.Allow(c.Session.ID) {
		// Too many wrong codes: end this sign-in attempt entirely.
		a.store.DeleteSession(r.Context(), c.User.ID, c.Session.ID)
		a.clearCookie(w)
		fail(w, http.StatusTooManyRequests, "Too many wrong codes. Please sign in again.")
		return
	}
	var in struct{ Code string }
	if !decode(w, r, &in) {
		return
	}
	ok, err := a.checkSecondFactor(r, c.User.ID, in.Code)
	if err != nil {
		internal(w, r, err)
		return
	}
	if !ok {
		a.audit(r, c.User.OrgID, &c.User.ID, "mfa.failure", "")
		fail(w, http.StatusUnauthorized, "That code is not right. Try the newest code from your app.")
		return
	}
	if !a.promote(w, r, c, store.StageFull) {
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "login.success", "mfa")
	writeJSON(w, http.StatusOK, map[string]string{"stage": store.StageFull})
}

// totpBegin creates a new secret and returns it for the authenticator app.
func (a *API) totpBegin(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if c.User.HasMFA {
		fail(w, http.StatusConflict, "Two-factor authentication is already on.")
		return
	}
	secret := totp.NewSecret()
	if err := a.store.SetTOTPPending(r.Context(), c.User.ID, a.box.Seal(secret, totpContext(c.User.ID))); err != nil {
		internal(w, r, err)
		return
	}
	uri := totp.URI(secret, "Odrerir", c.User.Email)
	code, err := qr.Encode(uri, qr.M)
	if err != nil {
		internal(w, r, err)
		return
	}
	code.Scale = 6
	writeJSON(w, http.StatusOK, map[string]string{
		"secret": totp.Encode(secret),
		"uri":    uri,
		"qr":     "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG()),
	})
}

// totpConfirm turns two-factor authentication on once the first code works.
func (a *API) totpConfirm(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if !a.mfaLimit.Allow(c.Session.ID) {
		fail(w, http.StatusTooManyRequests, "Too many wrong codes. Please wait a minute.")
		return
	}
	var in struct{ Code string }
	if !decode(w, r, &in) {
		return
	}
	u, err := a.store.UserByID(r.Context(), c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	if u.TOTPPending == nil || u.HasMFA {
		fail(w, http.StatusConflict, "Start setting up two-factor authentication first.")
		return
	}
	secret, err := a.box.Open(u.TOTPPending, totpContext(u.ID))
	if err != nil {
		internal(w, r, err)
		return
	}
	step, ok := totp.Verify(secret, strings.TrimSpace(in.Code), time.Now(), 0)
	if !ok {
		fail(w, http.StatusBadRequest, "That code is not right. Check the time on your phone and try the newest code.")
		return
	}
	if err := a.store.ActivateTOTP(r.Context(), u.ID, u.TOTPPending, step); err != nil {
		internal(w, r, err)
		return
	}
	codes, err := a.issueRecoveryCodes(r, u.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	// Other sessions signed in without the second factor; end them.
	a.store.DeleteUserSessions(r.Context(), u.ID, c.Session.ID)
	if !a.promote(w, r, c, store.StageFull) {
		return
	}
	a.audit(r, u.OrgID, &u.ID, "mfa.enabled", "")
	if c.Session.Stage == store.StageEnroll {
		a.audit(r, u.OrgID, &u.ID, "login.success", "mfa enrolment")
	}
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

// totpDisable turns two-factor authentication off, if policy allows.
func (a *API) totpDisable(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if auth.MFARequired(c) {
		fail(w, http.StatusForbidden, "Two-factor authentication is required for your account.")
		return
	}
	var in struct{ Code string }
	if !decode(w, r, &in) {
		return
	}
	if !a.mfaLimit.Allow(c.Session.ID) {
		fail(w, http.StatusTooManyRequests, "Too many wrong codes. Please wait a minute.")
		return
	}
	ok, err := a.checkSecondFactor(r, c.User.ID, in.Code)
	if err != nil {
		internal(w, r, err)
		return
	}
	if !ok {
		fail(w, http.StatusUnauthorized, "That code is not right.")
		return
	}
	if err := a.store.ClearTOTP(r.Context(), c.User.ID); err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "mfa.disabled", "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// newRecoveryCodes replaces the recovery codes, after a current code.
func (a *API) newRecoveryCodes(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct{ Code string }
	if !decode(w, r, &in) {
		return
	}
	if !a.mfaLimit.Allow(c.Session.ID) {
		fail(w, http.StatusTooManyRequests, "Too many wrong codes. Please wait a minute.")
		return
	}
	ok, err := a.checkSecondFactor(r, c.User.ID, in.Code)
	if err != nil {
		internal(w, r, err)
		return
	}
	if !ok {
		fail(w, http.StatusUnauthorized, "That code is not right.")
		return
	}
	codes, err := a.issueRecoveryCodes(r, c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "mfa.recovery_codes", "")
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

// issueRecoveryCodes makes 10 single-use codes of 80 random bits each.
func (a *API) issueRecoveryCodes(r *http.Request, userID string) ([]string, error) {
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)
	codes := make([]string, 10)
	hashes := make([][]byte, 10)
	for i := range codes {
		b := make([]byte, 10)
		rand.Read(b)
		s := strings.ToLower(enc.EncodeToString(b)) // 16 characters
		codes[i] = s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
		hashes[i] = token.Hash(s)
	}
	return codes, a.store.ReplaceRecoveryCodes(r.Context(), userID, hashes)
}

// normRecovery strips dashes and spaces and lower-cases a recovery code.
func normRecovery(s string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(s))
}
