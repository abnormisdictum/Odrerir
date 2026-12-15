package api

import (
	"errors"
	"net/http"

	"github.com/abnormisdictum/odrerir/internal/password"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// Self-registration. An organization's admin may open sign-ups; then
// anyone with the organization's join link can make an account. New
// accounts are plain members with only the listener role, so they can
// listen and buy but not upload or sell until an admin gives them more.

const joinClosed = "This organization does not take sign-ups. Ask its administrator for an invitation."

// joinableOrg finds the organization in the link if it takes sign-ups now.
// One that requires single sign-on takes new people through its identity
// provider instead.
func (a *API) joinableOrg(r *http.Request) (*store.Org, bool) {
	org, err := a.store.OrgBySlug(r.Context(), r.PathValue("slug"))
	if err != nil || !org.OpenJoin || org.Disabled || org.RequireSSO {
		return nil, false
	}
	return org, true
}

// joinInfo names an organization that takes sign-ups, for its join page.
func (a *API) joinInfo(w http.ResponseWriter, r *http.Request) {
	org, ok := a.joinableOrg(r)
	if !ok {
		fail(w, http.StatusNotFound, joinClosed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": org.Name})
}

// joinForm is what the join page sends.
type joinForm struct{ Email, Name, Password string }

// check cleans the email and name and checks the password policy.
func (in *joinForm) check() error {
	in.Email = normEmail(in.Email)
	name, ok := cleanName(in.Name, true)
	if in.Email == "" || !ok {
		return userError("Enter a valid email address and name.")
	}
	in.Name = name
	if password.CheckPolicy(in.Password) != nil {
		return userError("The password must be 12 to 256 characters long.")
	}
	return nil
}

// join makes an account for someone signing up. The answer is the same
// whether or not the email already had an account, so it reveals nobody's
// account; the person then signs in as usual.
func (a *API) join(w http.ResponseWriter, r *http.Request) {
	if !a.authLimit.Allow(clientKey(r)) {
		fail(w, http.StatusTooManyRequests, "Too many attempts. Please wait a minute.")
		return
	}
	var in joinForm
	if !decode(w, r, &in) {
		return
	}
	org, ok := a.joinableOrg(r)
	if !ok {
		fail(w, http.StatusNotFound, joinClosed)
		return
	}
	if err := in.check(); err != nil {
		failErr(w, r, err)
		return
	}
	u, err := a.store.RegisterUser(r.Context(), org.ID, in.Email, in.Name, password.Hash(in.Password))
	if err != nil && !errors.Is(err, store.ErrConflict) {
		internal(w, r, err)
		return
	}
	if err == nil {
		a.audit(r, &org.ID, &u.ID, "user.registered", u.Email)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
