package api

import (
	"context"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/manifest"
	"github.com/abnormisdictum/odrerir/internal/permissions"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/workflow"
)

// A person's folder holds files that their browser split into chunks and
// encrypted before upload. The server stores the encrypted chunks and the
// signed manifest, checks them, and serves them back to the owner only.

// MaxChunks caps one file at 1,000,000 chunks (about 64 GB).
const MaxChunks = 1_000_000

// fileKey is where a chunk is stored, inside the organization's bucket.
func fileKey(f *store.File, idx int) string {
	return fmt.Sprintf("%s%d", filePrefix(f), idx)
}

func filePrefix(f *store.File) string {
	return fmt.Sprintf("users/%s/files/%s/", f.OwnerID, f.ID)
}

// isChunkPath reports whether a request moves file chunks; those have
// a much higher per-address limit, since one upload is many requests.
func isChunkPath(p string) bool {
	return (strings.HasPrefix(p, "/api/v1/me/files/") || strings.HasPrefix(p, "/api/v1/reviews/") ||
		strings.HasPrefix(p, "/api/v1/me/library/")) && strings.Contains(p, "/chunks/")
}

type keysInput struct {
	KEMPublic     []byte `json:"kem_public"`
	MLDSAPublic   []byte `json:"mldsa_public"`
	Ed25519Public []byte `json:"ed25519_public"`
	PrivateBundle []byte `json:"private_bundle"`
}

// validKeys checks that the public keys are well-formed: X-Wing (an
// ML-KEM-768 encapsulation key followed by an X25519 key), ML-DSA-65 and
// Ed25519.
func validKeys(k keysInput) bool {
	if len(k.KEMPublic) != mlkem.EncapsulationKeySize768+32 || len(k.Ed25519Public) != ed25519.PublicKeySize ||
		len(k.PrivateBundle) == 0 || len(k.PrivateBundle) > 4096 {
		return false
	}
	if _, err := mlkem.NewEncapsulationKey768(k.KEMPublic[:mlkem.EncapsulationKeySize768]); err != nil {
		return false
	}
	_, err := mldsa.NewPublicKey(mldsa.MLDSA65(), k.MLDSAPublic)
	return err == nil
}

func (a *API) getKeys(w http.ResponseWriter, r *http.Request, c *store.Context) {
	k, err := a.store.KeysFor(r.Context(), c.User.ID)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "No encryption keys yet.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, k)
}

// createKeys stores a person's first keys. Keys cannot be replaced, because
// files already wrapped to them would become unreadable; only the
// passphrase protecting the private keys can change.
func (a *API) createKeys(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in keysInput
	if !decode(w, r, &in) {
		return
	}
	if !validKeys(in) {
		fail(w, http.StatusBadRequest, "The keys are not valid.")
		return
	}
	err := a.store.CreateKeys(r.Context(), c.User.ID, store.UserKeys{
		KEMPublic: in.KEMPublic, MLDSAPublic: in.MLDSAPublic, Ed25519Public: in.Ed25519Public, PrivateBundle: in.PrivateBundle,
	})
	if errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "You already have encryption keys.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "keys.created", "")
	a.grantWaiting(r.Context(), c.User.ID, "") // purchases made before the key existed
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// putBundle replaces the encrypted private keys (after a passphrase change).
func (a *API) putBundle(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		PrivateBundle []byte `json:"private_bundle"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.PrivateBundle) == 0 || len(in.PrivateBundle) > 4096 {
		fail(w, http.StatusBadRequest, "The key bundle is not valid.")
		return
	}
	if err := a.store.SetPrivateBundle(r.Context(), c.User.ID, in.PrivateBundle); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "No encryption keys yet.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "keys.passphrase_changed", "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// createFile starts an upload into the caller's folder.
func (a *API) createFile(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if c.User.OrgID == nil {
		fail(w, http.StatusBadRequest, "Files belong to an organization. Join one first.")
		return
	}
	if _, err := a.store.KeysFor(r.Context(), c.User.ID); err != nil {
		fail(w, http.StatusBadRequest, "Set up your encryption key first.")
		return
	}
	orgID := *c.User.OrgID
	g, version, err := a.currentWorkflow(r.Context(), orgID, true)
	if err != nil {
		internal(w, r, err)
		return
	}
	if !can(c, permissions.Upload) {
		fail(w, http.StatusForbidden, "Your organization does not let your group upload music.")
		return
	}
	// The key is shared with everyone who reviews in this workflow.
	recipients, err := a.store.RecipientsFor(r.Context(), orgID, c.User.ID, g.ReviewRoles())
	if err != nil {
		internal(w, r, err)
		return
	}
	f, err := a.store.CreateFile(r.Context(), store.NewFile{
		OrgID: orgID, OwnerID: c.User.ID, WorkflowVersion: version,
		ChunkSize: g.EncryptStep().ChunkKB << 10, MaxBytes: int64(g.UploadStep().MaxMB) << 20, KeepHours: g.StoreStep().KeepHours,
	})
	if err != nil {
		internal(w, r, err)
		return
	}
	a.startRun(r.Context(), f, g)
	writeJSON(w, http.StatusOK, map[string]any{"file": f, "chunk_size": f.ChunkSize, "recipients": recipients})
}

// ownFile loads the file in the path, if it is in the caller's folder.
func (a *API) ownFile(w http.ResponseWriter, r *http.Request, c *store.Context) (*store.File, bool) {
	f, err := a.store.OwnFile(r.Context(), c.User.ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return nil, false
	} else if err != nil {
		internal(w, r, err)
		return nil, false
	}
	return f, true
}

// chunkIndex reads the chunk number in the path.
func chunkIndex(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= MaxChunks {
		fail(w, http.StatusBadRequest, "Not a valid chunk number.")
		return 0, false
	}
	return n, true
}

// putChunk stores one encrypted chunk of an upload.
func (a *API) putChunk(w http.ResponseWriter, r *http.Request, c *store.Context) {
	idx, ok := chunkIndex(w, r)
	if !ok {
		return
	}
	f, ok := a.ownFile(w, r, c)
	if !ok {
		return
	}
	if f.State != "uploading" {
		fail(w, http.StatusConflict, "This file is already finished.")
		return
	}
	if idx > 0 && int64(idx)*int64(f.ChunkSize) >= f.MaxBytes {
		fail(w, http.StatusRequestEntityTooLarge, "This file is larger than your organization allows.")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(f.ChunkSize)+16))
	if err != nil || len(data) < 16 {
		fail(w, http.StatusBadRequest, "A chunk is too small or too large.")
		return
	}
	replicate, err := a.store.IsReplicated(r.Context(), f.OrgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	key := fileKey(f, idx)
	backupErr, err := a.storage.Put(r.Context(), f.OrgID, key, data, replicate)
	if err != nil {
		slog.Error("store chunk", "file", f.ID, "err", err)
		fail(w, http.StatusServiceUnavailable, "File storage is not available. Try again shortly.")
		return
	}
	if backupErr != nil {
		a.store.QueueSync(r.Context(), f.OrgID, key)
	}
	hash := sha256.Sum256(data)
	if err := a.store.PutChunk(r.Context(), f.ID, idx, hash[:], len(data)); err != nil {
		internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// finishFile checks the signed manifest against the stored chunks and the
// owner's keys, and marks the file ready.
func (a *API) finishFile(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Manifest   []byte `json:"manifest"`
		SigMLDSA   []byte `json:"sig_mldsa"`
		SigEd25519 []byte `json:"sig_ed25519"`
	}
	if !decodeMax(w, r, &in, 1<<20) {
		return
	}
	f, ok := a.ownFile(w, r, c)
	if !ok {
		return
	}
	if f.State != "uploading" {
		fail(w, http.StatusConflict, "This file is already finished.")
		return
	}
	keys, err := a.store.KeysFor(r.Context(), c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	hashes, err := a.store.ChunkHashes(r.Context(), f.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	m, err := manifest.Check(in.Manifest, in.SigMLDSA, in.SigEd25519,
		manifest.Keys{MLDSA: keys.MLDSAPublic, Ed25519: keys.Ed25519Public},
		manifest.Expect{FileID: f.ID, OrgID: f.OrgID, OwnerID: f.OwnerID, ChunkSize: f.ChunkSize, Hashes: hashes})
	if err == nil {
		if n, e := a.store.MembersOf(r.Context(), f.OrgID, m.RecipientIDs()); e != nil || n != len(m.Recipients) {
			err = errors.New("A reviewer in the manifest is not in your organization.")
		}
	}
	if err != nil {
		a.failUpload(r.Context(), f.ID, workflow.Encrypt, err.Error()+" The artist has to upload the file again.", &c.User.ID)
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	g, err := a.workflowAt(r.Context(), f)
	if err != nil {
		internal(w, r, err)
		return
	}
	err = a.store.FinishFile(r.Context(), f.ID, store.Finished{
		Chunks: m.ChunkCount, Manifest: in.Manifest, SigMLDSA: in.SigMLDSA, SigEd25519: in.SigEd25519,
		Recipients: m.RecipientIDs(), Stage: g.StoreStep().ID,
	})
	if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &f.OrgID, &c.User.ID, "file.uploaded", f.ID)
	a.uploaded(r.Context(), f, g, m.ChunkCount, len(m.Recipients), c.User.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// fileView is a file with the name of the workflow step it is at.
type fileView struct {
	store.File
	StageName string `json:"stage_name"`
}

func (a *API) listFiles(w http.ResponseWriter, r *http.Request, c *store.Context) {
	files, err := a.store.ListFiles(r.Context(), c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	out, err := a.withStageNames(r.Context(), files)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": out})
}

// withStageNames adds each file's step name, reading each workflow version once.
func (a *API) withStageNames(ctx context.Context, files []store.File) ([]fileView, error) {
	graphs := map[int]workflow.Graph{}
	out := make([]fileView, len(files))
	for i := range files {
		f := &files[i]
		out[i].File = *f
		if f.Stage == nil {
			continue
		}
		v := 0
		if f.WorkflowVersion != nil {
			v = *f.WorkflowVersion
		}
		g, ok := graphs[v]
		if !ok {
			var err error
			if g, err = a.workflowAt(ctx, f); err != nil {
				return nil, err
			}
			graphs[v] = g
		}
		if n := g.Node(*f.Stage); n != nil {
			out[i].StageName = n.Name()
		}
	}
	return out, nil
}

// getChunk sends one encrypted chunk of a finished file to its owner. If
// the main store fails and the organization keeps backup copies, it comes
// from the backup store.
func (a *API) getChunk(w http.ResponseWriter, r *http.Request, c *store.Context) {
	idx, ok := chunkIndex(w, r)
	if !ok {
		return
	}
	f, ok := a.ownFile(w, r, c)
	if !ok {
		return
	}
	a.sendChunk(w, r, f, idx)
}

// sendChunk sends one encrypted chunk of a finished file.
func (a *API) sendChunk(w http.ResponseWriter, r *http.Request, f *store.File, idx int) {
	if f.State != "ready" || f.ChunkCount == nil || idx >= *f.ChunkCount {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	replicate, err := a.store.IsReplicated(r.Context(), f.OrgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	data, err := a.storage.Get(r.Context(), f.OrgID, fileKey(f, idx), replicate)
	if err != nil {
		slog.Error("read chunk", "file", f.ID, "idx", idx, "err", err)
		fail(w, http.StatusServiceUnavailable, "File storage is not available. Try again shortly.")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

// deleteFile removes a file and its chunks from the caller's folder.
func (a *API) deleteFile(w http.ResponseWriter, r *http.Request, c *store.Context) {
	f, ok := a.ownFile(w, r, c)
	if !ok {
		return
	}
	if err := a.removeFile(r.Context(), f); err != nil {
		slog.Error("delete file", "file", f.ID, "err", err)
		fail(w, http.StatusServiceUnavailable, "File storage is not available. Try again shortly.")
		return
	}
	reason := "The artist deleted the file."
	if f.State == "uploading" {
		reason = deleteReason(r)
	}
	a.failUpload(r.Context(), f.ID, workflow.Upload, reason, &c.User.ID)
	a.audit(r, &f.OrgID, &c.User.ID, "file.deleted", f.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// removeFile deletes a file's chunks from storage, then its records.
func (a *API) removeFile(ctx context.Context, f *store.File) error {
	replicate, err := a.store.IsReplicated(ctx, f.OrgID)
	if err != nil {
		return err
	}
	if err := a.storage.DeletePrefix(ctx, f.OrgID, filePrefix(f), replicate); err != nil {
		return err
	}
	return a.store.DeleteFile(ctx, f.ID)
}

// CleanupUploads deletes uploads that were never finished.
func (a *API) CleanupUploads(ctx context.Context) {
	files, err := a.store.StaleUploads(ctx)
	if err != nil {
		slog.Warn("cleanup uploads", "err", err)
		return
	}
	for i := range files {
		// Record first: removing the file unlinks its runs.
		a.failUpload(ctx, files[i].ID, workflow.Upload, "The upload did not finish in the time the workflow allows, so its chunks were deleted.", nil)
		if err := a.removeFile(ctx, &files[i]); err != nil {
			slog.Warn("cleanup upload", "file", files[i].ID, "err", err)
		}
	}
}

// outcomeOf is set when a step is an ending.
func outcomeOf(n *workflow.Node) *string {
	var o string
	switch n.Type {
	case workflow.Publish:
		o = "published"
	case workflow.Returned:
		o = "returned"
	default:
		return nil
	}
	return &o
}
