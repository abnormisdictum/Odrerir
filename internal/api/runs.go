package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/permissions"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/workflow"
)

// Every upload runs the organization's workflow, and every step of the run
// is recorded with its result (passed, failed, waiting) and why, so admins
// and moderators can see what happened and rerun a run once its problem is
// fixed.

// step records a finished or waiting step of a run.
func (a *API) step(ctx context.Context, run *store.Run, n *workflow.Node, status, reason string, actor *string) {
	err := a.store.StartStep(ctx, run.ID, store.Step{NodeID: n.ID, NodeType: n.Type, NodeName: n.Name(), Status: status, Reason: reason}, actor)
	if err != nil {
		slog.Error("record run step", "run", run.ID, "err", err)
	}
}

// endStep sets the result of a run's open step.
func (a *API) endStep(ctx context.Context, run *store.Run, nodeID, status, reason string, actor *string) bool {
	ok, err := a.store.EndStep(ctx, run.ID, nodeID, status, reason, actor)
	if err != nil {
		slog.Error("record run step", "run", run.ID, "err", err)
	}
	return ok
}

func (a *API) runStatus(ctx context.Context, run *store.Run, status, stage string) {
	if err := a.store.SetRunStatus(ctx, run.ID, status, stage); err != nil {
		slog.Error("record run", "run", run.ID, "err", err)
	}
	run.Status, run.Stage = status, stage
}

// startRun begins the trace of a new upload.
func (a *API) startRun(ctx context.Context, f *store.File, g workflow.Graph) {
	run, err := a.store.CreateRun(ctx, store.NewRun{OrgID: f.OrgID, FileID: f.ID, OwnerID: f.OwnerID, WorkflowVersion: *f.WorkflowVersion, StartedBy: &f.OwnerID})
	if err != nil {
		slog.Error("start run", "file", f.ID, "err", err)
		return
	}
	up := g.UploadStep()
	a.step(ctx, run, up, store.StepRunning, "Receiving encrypted chunks from the artist's browser.", &f.OwnerID)
	a.runStatus(ctx, run, store.RunRunning, up.ID)
}

// failUpload ends a run whose upload went wrong: the artist has to upload
// the file again, so there is nothing to rerun.
func (a *API) failUpload(ctx context.Context, fileID, nodeID, reason string, actor *string) {
	run, err := a.store.LatestRun(ctx, fileID)
	if err != nil || (run.Status != store.RunRunning && run.Status != store.RunWaiting) {
		return
	}
	if nodeID == workflow.Encrypt { // the chunks arrived; the manifest did not check out
		a.endStep(ctx, run, run.Stage, store.StepPassed, "Received the encrypted chunks.", actor)
		a.step(ctx, run, &workflow.Node{ID: workflow.Encrypt, Type: workflow.Encrypt}, store.StepFailed, reason, actor)
		a.runStatus(ctx, run, store.RunFailed, workflow.Encrypt)
		return
	}
	if !a.endStep(ctx, run, run.Stage, store.StepFailed, reason, actor) {
		a.step(ctx, run, &workflow.Node{ID: nodeID, Type: nodeID}, store.StepFailed, reason, actor)
	}
	a.runStatus(ctx, run, store.RunFailed, run.Stage)
}

// uploaded records the fixed steps of a checked upload and runs the rest.
func (a *API) uploaded(ctx context.Context, f *store.File, g workflow.Graph, chunks, recipients int, owner string) {
	run, err := a.store.LatestRun(ctx, f.ID)
	if err != nil {
		slog.Error("find run", "file", f.ID, "err", err)
		return
	}
	enc, st := g.EncryptStep(), g.StoreStep()
	size := int64(chunks) * int64(f.ChunkSize)
	a.endStep(ctx, run, g.UploadStep().ID, store.StepPassed, fmt.Sprintf("Received %d encrypted chunks (up to %s).", chunks, humanBytes(size)), &owner)
	a.step(ctx, run, enc, store.StepPassed, fmt.Sprintf(
		"Encrypted in the artist's browser with AES-256-GCM in %s chunks. The signed manifest checked out (ML-DSA-65 and Ed25519). The key was shared with %d reviewer(s).",
		humanBytes(int64(f.ChunkSize)), recipients), &owner)
	backup := "No backup copy (the organization keeps none)."
	if rep, _ := a.store.IsReplicated(ctx, f.OrgID); rep {
		backup = "A backup copy is kept."
	}
	a.step(ctx, run, st, store.StepPassed, fmt.Sprintf("Stored %d chunks. %s", chunks, backup), nil)
	a.walk(ctx, run, f.ID, *f.WorkflowVersion, g, st.ID)
}

// walk runs a file through the workflow from the step after one that is
// done, recording each step, until it waits for people, fails, or ends.
func (a *API) walk(ctx context.Context, run *store.Run, fileID string, version int, g workflow.Graph, done string) {
	a.enter(ctx, run, fileID, version, g, nextOf(g, g.Node(done)))
}

// enter runs a step and, for steps that need nobody, the ones after it.
func (a *API) enter(ctx context.Context, run *store.Run, fileID string, version int, g workflow.Graph, n *workflow.Node) {
	for n != nil && n.Type == workflow.Check {
		a.step(ctx, run, n, store.StepPassed, "No bot is set up for this check yet, so every file passes.", nil)
		n = nextOf(g, n)
	}
	switch {
	case n == nil:
		a.runStatus(ctx, run, store.RunFailed, run.Stage) // cannot happen with a valid workflow
	case n.Type == workflow.Review:
		a.enterReview(ctx, run, fileID, version, g, n)
	case n.Type == workflow.Publish:
		a.step(ctx, run, n, store.StepPassed, "Published: ready for listeners.", nil)
		a.place(ctx, run, fileID, version, n, store.RunPublished)
	case n.Type == workflow.Returned:
		a.step(ctx, run, n, store.StepFailed, "Returned to the artist. The reviewer's note is on the review step above.", nil)
		a.place(ctx, run, fileID, version, n, store.RunReturned)
	}
}

// nextOf is where a step with a single exit leads.
func nextOf(g workflow.Graph, n *workflow.Node) *workflow.Node {
	if n == nil {
		return nil
	}
	for _, e := range g.Edges {
		if e.From == n.ID && e.Port == workflow.Next {
			return g.Node(e.To)
		}
	}
	return nil
}

// enterReview waits for reviewers, or fails at once if not enough of the
// people who review here can open the file.
func (a *API) enterReview(ctx context.Context, run *store.Run, fileID string, version int, g workflow.Graph, n *workflow.Node) {
	able, err := a.store.AbleReviewers(ctx, fileID, n.Role)
	if err != nil {
		slog.Error("count reviewers", "file", fileID, "err", err)
	}
	if able < n.Approvals {
		a.step(ctx, run, n, store.StepFailed, fmt.Sprintf(
			"Needs %d approval(s) from %ss, but only %d %s with the role can open this file. A file can only be opened by reviewers who had an encryption key when it was uploaded. Give the %s role to one of them and rerun, or ask the artist to upload the file again.",
			n.Approvals, n.Role, able, plural(able, "person", "people"), n.Role), nil)
		a.place(ctx, run, fileID, version, n, store.RunFailed)
		return
	}
	a.step(ctx, run, n, store.StepWaiting, fmt.Sprintf("Waiting for %d approval(s) from %ss. %d can open the file.", n.Approvals, n.Role, able), nil)
	a.place(ctx, run, fileID, version, n, store.RunWaiting)
}

// place puts the file at a step and records the run's status.
func (a *API) place(ctx context.Context, run *store.Run, fileID string, version int, n *workflow.Node, status string) {
	var outcome *string
	if workflow.IsEnd(n.Type) {
		outcome = outcomeOf(n)
	}
	if err := a.store.SetFileStage(ctx, fileID, version, n.ID, outcome); err != nil {
		slog.Error("move file", "file", fileID, "err", err)
	}
	a.runStatus(ctx, run, status, n.ID)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// --- Runs ---

func (a *API) listRuns(w http.ResponseWriter, r *http.Request, c *store.Context) {
	orgID := r.PathValue("org")
	status := r.URL.Query().Get("status")
	if !validRunStatus(status) {
		fail(w, http.StatusBadRequest, "Unknown status.")
		return
	}
	runs, err := a.store.ListRuns(r.Context(), orgID, store.RunFilter{Status: status, Limit: 300})
	if err != nil {
		internal(w, r, err)
		return
	}
	counts, err := a.store.RunCounts(r.Context(), orgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "counts": counts, "can_rerun": auth.CanManageOrg(c, orgID) || can(c, permissions.RunsRerun)})
}

func validRunStatus(s string) bool {
	switch s {
	case "", store.RunRunning, store.RunWaiting, store.RunPublished, store.RunReturned, store.RunFailed:
		return true
	}
	return false
}

// fileRuns lists the runs of one of the caller's own files.
func (a *API) fileRuns(w http.ResponseWriter, r *http.Request, c *store.Context) {
	f, ok := a.ownFile(w, r, c)
	if !ok {
		return
	}
	runs, err := a.store.RunsOfFile(r.Context(), f.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// rerun starts a new run of a failed or returned upload: from the step
// where it stopped (same workflow version), or from the start with the
// organization's current workflow. Decisions from the old run are kept
// in its trace, not carried over.
func (a *API) rerun(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		From string `json:"from"` // "step" or "start"
	}
	if !decode(w, r, &in) {
		return
	}
	if in.From != "step" && in.From != "start" {
		fail(w, http.StatusBadRequest, "Rerun from the failed step or from the start.")
		return
	}
	orgID := r.PathValue("org")
	old, err := a.store.RunInOrg(r.Context(), orgID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	f, g, start, err := a.rerunPlan(r.Context(), old, in.From)
	if err != nil {
		failErr(w, r, err)
		return
	}
	run, err := a.store.CreateRun(r.Context(), store.NewRun{OrgID: orgID, FileID: f.ID, OwnerID: f.OwnerID,
		WorkflowVersion: start.version, RerunOf: &old.ID, StartedBy: &c.User.ID})
	if err != nil {
		internal(w, r, err)
		return
	}
	if err := a.store.ClearReviews(r.Context(), f.ID); err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &orgID, &c.User.ID, "run.rerun", fmt.Sprintf("%s from %s (attempt %d)", f.ID, in.From, run.Attempt))
	carried := fmt.Sprintf("Carried over from attempt %d: the file is already encrypted and stored.", old.Attempt)
	if in.From == "start" {
		for _, n := range []*workflow.Node{g.UploadStep(), g.EncryptStep(), g.StoreStep()} {
			a.step(r.Context(), run, n, store.StepPassed, carried, &c.User.ID)
		}
		a.walk(r.Context(), run, f.ID, start.version, g, g.StoreStep().ID)
	} else {
		a.step(r.Context(), run, &workflow.Node{ID: "rerun", Type: "rerun", Label: "Rerun"}, store.StepPassed,
			fmt.Sprintf("Rerun of attempt %d from \"%s\". %s", old.Attempt, start.node.Name(), carried), &c.User.ID)
		a.enter(r.Context(), run, f.ID, start.version, g, start.node)
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run.ID})
}

type rerunStart struct {
	version int
	node    *workflow.Node
}

// rerunPlan checks a run can be rerun and works out where it starts.
func (a *API) rerunPlan(ctx context.Context, old *store.Run, from string) (*store.File, workflow.Graph, rerunStart, error) {
	var g workflow.Graph
	var none rerunStart
	if !old.Latest {
		return nil, g, none, userError("A newer run of this file exists. Rerun that one instead.")
	}
	if old.Status != store.RunFailed && old.Status != store.RunReturned {
		return nil, g, none, userError("Only failed or returned runs can be rerun.")
	}
	if old.FileID == nil || old.OwnerID == nil {
		return nil, g, none, userError("The file was deleted, so the artist has to upload it again.")
	}
	f, err := a.store.OwnFile(ctx, *old.OwnerID, *old.FileID)
	if err != nil || f.State != "ready" {
		return nil, g, none, userError("This upload never finished, so the artist has to upload it again.")
	}
	if from == "start" {
		g, v, err := a.currentWorkflow(ctx, f.OrgID, true)
		return f, g, rerunStart{version: v}, err
	}
	w, err := a.store.WorkflowVersion(ctx, f.OrgID, old.WorkflowVersion)
	if err != nil {
		return nil, g, none, err
	}
	if g, err = workflow.Parse(w.Graph); err != nil {
		return nil, g, none, err
	}
	n := failedStep(old, g)
	if n == nil {
		return nil, g, none, userError("This run did not stop at a step that can be rerun. Rerun it from the start.")
	}
	return f, g, rerunStart{version: old.WorkflowVersion, node: n}, nil
}

// failedStep is the review or check step where a run stopped.
func failedStep(run *store.Run, g workflow.Graph) *workflow.Node {
	for i := len(run.Steps) - 1; i >= 0; i-- {
		s := run.Steps[i]
		if s.Status == store.StepFailed && (s.NodeType == workflow.Review || s.NodeType == workflow.Check) {
			return g.Node(s.NodeID)
		}
	}
	return nil
}

// deleteReason is the reason an artist's browser gives for deleting an
// unfinished upload (for the run's trace), cut to a sane length.
func deleteReason(r *http.Request) string {
	reason := strings.TrimSpace(r.URL.Query().Get("reason"))
	if len(reason) > 300 {
		reason = reason[:300]
	}
	if reason == "" {
		return "The artist cancelled the upload before it finished."
	}
	return "The upload stopped in the artist's browser: " + reason
}
