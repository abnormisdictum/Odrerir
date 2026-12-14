package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/workflow"
)

// Editors and moderators review files at the workflow's review steps. A
// reviewer's browser opens the file with the key the uploader shared with
// them; the server only checks who may fetch what and moves the file on.

// reviewerRoles are the caller's roles that review.
func reviewerRoles(c *store.Context) []string {
	var out []string
	for _, r := range c.User.Roles {
		if r == workflow.RoleEditor || r == workflow.RoleModerator {
			out = append(out, r)
		}
	}
	return out
}

// reviewItem is a file waiting for the caller, with what their browser
// needs to check and open it.
type reviewItem struct {
	store.File
	StageName    string `json:"stage_name"`
	Approvals    int    `json:"approvals"`
	Needed       int    `json:"approvals_needed"`
	OwnerName    string `json:"owner_name"`
	OwnerMLDSA   []byte `json:"owner_mldsa_public"`
	OwnerEd25519 []byte `json:"owner_ed25519_public"`
}

func (a *API) listReviews(w http.ResponseWriter, r *http.Request, c *store.Context) {
	roles := reviewerRoles(c)
	if c.User.OrgID == nil || len(roles) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"files": []reviewItem{}})
		return
	}
	files, err := a.store.ReviewQueue(r.Context(), c.User.ID, *c.User.OrgID, roles)
	if err != nil {
		internal(w, r, err)
		return
	}
	out := make([]reviewItem, 0, len(files))
	for i := range files {
		item, err := a.reviewItem(r, &files[i])
		if err != nil {
			internal(w, r, err)
			return
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": out})
}

func (a *API) reviewItem(r *http.Request, f *store.File) (reviewItem, error) {
	item := reviewItem{File: *f}
	g, err := a.workflowAt(r.Context(), f)
	if err != nil {
		return item, err
	}
	if n := g.Node(*f.Stage); n != nil {
		item.StageName, item.Needed = n.Name(), n.Approvals
	}
	if item.Approvals, err = a.store.Approvals(r.Context(), f.ID, *f.Stage); err != nil {
		return item, err
	}
	owner, err := a.store.UserByID(r.Context(), f.OwnerID)
	if err != nil {
		return item, err
	}
	item.OwnerName = owner.Name
	if item.OwnerName == "" {
		item.OwnerName = owner.Email
	}
	keys, err := a.store.KeysFor(r.Context(), f.OwnerID)
	if err != nil {
		return item, err
	}
	item.OwnerMLDSA, item.OwnerEd25519 = keys.MLDSAPublic, keys.Ed25519Public
	return item, nil
}

// reviewFile loads the file in the path if it waits for the caller.
func (a *API) reviewFile(w http.ResponseWriter, r *http.Request, c *store.Context) (*store.File, bool) {
	roles := reviewerRoles(c)
	if c.User.OrgID == nil || len(roles) == 0 {
		fail(w, http.StatusNotFound, "Not found.")
		return nil, false
	}
	f, err := a.store.ReviewFile(r.Context(), c.User.ID, *c.User.OrgID, roles, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "This file is no longer waiting for you.")
		return nil, false
	} else if err != nil {
		internal(w, r, err)
		return nil, false
	}
	return f, true
}

func (a *API) reviewChunk(w http.ResponseWriter, r *http.Request, c *store.Context) {
	idx, ok := chunkIndex(w, r)
	if !ok {
		return
	}
	f, ok := a.reviewFile(w, r, c)
	if !ok {
		return
	}
	a.sendChunk(w, r, f, idx)
}

// decide records a reviewer's decision and moves the file on when the
// step is settled: at once on a rejection, or when enough people approved.
func (a *API) decide(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if (in.Decision != workflow.Approved && in.Decision != workflow.Rejected) || !utf8.ValidString(in.Note) || len(in.Note) > 2000 {
		fail(w, http.StatusBadRequest, "Approve or reject, with a note of up to 2000 characters.")
		return
	}
	if in.Decision == workflow.Rejected && in.Note == "" {
		fail(w, http.StatusBadRequest, "Tell the artist why: a note is needed to reject.")
		return
	}
	f, ok := a.reviewFile(w, r, c)
	if !ok {
		return
	}
	g, err := a.workflowAt(r.Context(), f)
	if err != nil {
		internal(w, r, err)
		return
	}
	step := g.Node(*f.Stage)
	if step == nil || !slices.Contains(reviewerRoles(c), step.Role) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	if err := a.store.AddReview(r.Context(), f.ID, step.ID, c.User.ID, in.Decision, in.Note); errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "You already decided on this file.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &f.OrgID, &c.User.ID, "file.review."+in.Decision, f.ID+" at "+step.ID)
	if err := a.advance(r, f, g, step, in.Decision, in.Note, c); err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// advance records a decision in the run and moves the file on once the
// step is settled: at once on a rejection, or when enough people approved.
// Closing the open step is the gate, so two decisions at once move it once.
func (a *API) advance(r *http.Request, f *store.File, g workflow.Graph, step *workflow.Node, decision, note string, c *store.Context) error {
	ctx := r.Context()
	run, err := a.store.LatestRun(ctx, f.ID)
	if err != nil {
		return err
	}
	who := c.User.Name
	if who == "" {
		who = c.User.Email
	}
	if note != "" {
		note = ": " + note
	}
	port := decision
	if decision == workflow.Approved {
		n, err := a.store.Approvals(ctx, f.ID, step.ID)
		if err != nil {
			return err
		}
		if n < step.Approvals {
			a.endStep(ctx, run, step.ID, store.StepWaiting, fmt.Sprintf("%d of %d approvals so far. Last approved by %s%s", n, step.Approvals, who, note), &c.User.ID)
			return nil
		}
		if !a.endStep(ctx, run, step.ID, store.StepPassed, fmt.Sprintf("Approved (%d of %d). Last approval by %s%s", n, step.Approvals, who, note), &c.User.ID) {
			return nil
		}
	} else if !a.endStep(ctx, run, step.ID, store.StepFailed, "Rejected by "+who+note, &c.User.ID) {
		return nil
	}
	a.enter(ctx, run, f.ID, *f.WorkflowVersion, g, targetOf(g, step, port))
	a.audit(r, &f.OrgID, nil, "file.moved", f.ID+" from "+step.ID)
	return nil
}

// targetOf is where a step's exit leads.
func targetOf(g workflow.Graph, n *workflow.Node, port string) *workflow.Node {
	for _, e := range g.Edges {
		if e.From == n.ID && e.Port == port {
			return g.Node(e.To)
		}
	}
	return nil
}
