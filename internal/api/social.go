package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/abnormisdictum/odrerir/internal/permissions"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// People, artists and following. Everything here stays inside the
// caller's own organization, and shows names only, never emails.

const peopleLimit = 100

// member allows signed-in members of an organization.
func (a *API) member(h handler) http.Handler {
	return a.full(func(w http.ResponseWriter, r *http.Request, c *store.Context) {
		if c.User.OrgID == nil {
			fail(w, http.StatusNotFound, "Not found.")
			return
		}
		h(w, r, c)
	})
}

// seesTracks says whether the caller may see what is on sale.
func seesTracks(c *store.Context) bool { return can(c, permissions.Buy) || can(c, permissions.Listen) }

// getPerson is a profile: an artist page when they sell music.
func (a *API) getPerson(w http.ResponseWriter, r *http.Request, c *store.Context) {
	org, id := *c.User.OrgID, r.PathValue("id")
	p, err := a.store.PersonInOrg(r.Context(), org, c.User.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	following, err := a.store.Following(r.Context(), org, c.User.ID, id, peopleLimit)
	if err != nil {
		internal(w, r, err)
		return
	}
	followers, err := a.store.Followers(r.Context(), org, c.User.ID, id, peopleLimit)
	if err != nil {
		internal(w, r, err)
		return
	}
	tracks := []listingView{}
	if p.IsArtist && seesTracks(c) {
		if tracks, _, err = a.listingViews(r, c, store.ListingFilter{OrgID: org, ArtistID: id}); err != nil {
			internal(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"person": p, "tracks": tracks, "following": following, "followers": followers})
}

func (a *API) follow(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if err := a.store.Follow(r.Context(), *c.User.OrgID, c.User.ID, r.PathValue("id")); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) unfollow(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if err := a.store.Unfollow(r.Context(), c.User.ID, r.PathValue("id")); err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) myFollowing(w http.ResponseWriter, r *http.Request, c *store.Context) {
	list, err := a.store.Following(r.Context(), *c.User.OrgID, c.User.ID, c.User.ID, 500)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// searchQuery reads ?q=: trimmed, 1 to 100 characters, no control characters.
func searchQuery(r *http.Request) (string, bool) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	return q, q != "" && utf8.RuneCountInString(q) <= 100 && validText(q, 100)
}

// search finds artists, other people and tracks by name or title.
func (a *API) search(w http.ResponseWriter, r *http.Request, c *store.Context) {
	q, ok := searchQuery(r)
	if !ok {
		fail(w, http.StatusBadRequest, "Type 1 to 100 characters to search.")
		return
	}
	org := *c.User.OrgID
	people, err := a.store.SearchPeople(r.Context(), org, c.User.ID, q, 50)
	if err != nil {
		internal(w, r, err)
		return
	}
	artists, others := []store.Person{}, []store.Person{}
	for _, p := range people {
		if p.IsArtist {
			artists = append(artists, p)
		} else {
			others = append(others, p)
		}
	}
	tracks := []listingView{}
	if seesTracks(c) {
		if tracks, _, err = a.listingViews(r, c, store.ListingFilter{OrgID: org, Query: q, Limit: 50}); err != nil {
			internal(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"artists": artists, "people": others, "tracks": tracks})
}
