package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/abnormisdictum/odrerir/internal/keyservice"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// Listening to bought tracks. The artist's browser wraps each listed
// track's key K to the organization's service key; the key service wraps
// it again to each buyer. The buyer's browser opens K with their own
// private key and decrypts the chunks as they stream. The server only
// ever sends encrypted chunks.

// grantWaiting gives buyers whose track key waits their key, where both
// the artist's shared key and the buyer's public key now exist. Empty
// arguments mean any listener or any track. Failures are logged and the
// keys keep waiting, so the next run tries again.
func (a *API) grantWaiting(ctx context.Context, listenerID, fileID string) {
	list, err := a.store.WaitingGrants(ctx, listenerID, fileID, 200)
	if err != nil {
		slog.Warn("waiting track keys", "err", err)
		return
	}
	for _, g := range list {
		if err := a.grant(ctx, g); err != nil {
			slog.Error("track key grant failed; it keeps waiting", "file", g.FileID, "listener", g.ListenerID, "err", err)
		}
	}
}

// grant wraps one track key to one listener.
func (a *API) grant(ctx context.Context, g store.Grant) error {
	wrapped, err := a.keys.Rewrap(ctx, keyservice.Rewrap{OrgID: g.OrgID, FileID: g.FileID, ListenerID: g.ListenerID,
		Wrapped: g.Wrapped, ListenerKey: g.ListenerKey})
	if errors.Is(err, keyservice.ErrNotConfigured) {
		return nil
	} else if err != nil {
		return err
	}
	if err := a.store.SetLibraryKey(ctx, g.ListenerID, g.FileID, wrapped); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	a.auditBg(ctx, g.OrgID, "track_key.granted", g.FileID+" "+g.ListenerID)
	return nil
}

// serviceKey gives an artist's browser the organization's service public
// key, to wrap their track keys to.
func (a *API) serviceKey(w http.ResponseWriter, r *http.Request, c *store.Context) {
	pub, err := a.keys.PublicKey(r.Context(), *c.User.OrgID)
	if errors.Is(err, keyservice.ErrNotConfigured) {
		fail(w, http.StatusServiceUnavailable, "Playback for buyers is switched off on this server.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]byte{"kem_public": pub})
}

// putServiceKey stores a listed track's key, wrapped to the service key
// by the artist's browser, then gives waiting buyers their keys.
func (a *API) putServiceKey(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		ServiceKey []byte `json:"service_key"`
	}
	if !decode(w, r, &in) {
		return
	}
	org, file := *c.User.OrgID, r.PathValue("id")
	if len(in.ServiceKey) == 0 || len(in.ServiceKey) > 4096 {
		fail(w, http.StatusBadRequest, "The track key is not valid.")
		return
	}
	if err := a.keys.Check(r.Context(), org, file, in.ServiceKey); errors.Is(err, keyservice.ErrNotConfigured) {
		fail(w, http.StatusServiceUnavailable, "Playback for buyers is switched off on this server.")
		return
	} else if err != nil {
		fail(w, http.StatusBadRequest, "The track key does not open with this organization's key service.")
		return
	}
	if err := a.store.SetServiceKey(r.Context(), c.User.ID, file, in.ServiceKey); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Put the track on sale first.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &org, &c.User.ID, "track_key.shared", file)
	a.grantWaiting(r.Context(), "", file)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// libraryTrack is what the caller's player needs to open a track they
// bought: the signed manifest, the artist's signing keys and the track
// key wrapped to the caller.
func (a *API) libraryTrack(w http.ResponseWriter, r *http.Request, c *store.Context) {
	t, err := a.store.PlayableTrack(r.Context(), *c.User.OrgID, c.User.ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "This track is not ready to play.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// libraryChunk sends one encrypted chunk of a track the caller bought.
func (a *API) libraryChunk(w http.ResponseWriter, r *http.Request, c *store.Context) {
	idx, ok := chunkIndex(w, r)
	if !ok {
		return
	}
	t, err := a.store.PlayableTrack(r.Context(), *c.User.OrgID, c.User.ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.sendChunk(w, r, t.File, idx)
}
