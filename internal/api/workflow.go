package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/workflow"
)

// currentWorkflow returns an organization's workflow and its version. An
// organization that never saved one runs the default, saved as version 1
// the first time a file needs it.
func (a *API) currentWorkflow(ctx context.Context, orgID string, save bool) (workflow.Graph, int, error) {
	w, err := a.store.CurrentWorkflow(ctx, orgID)
	if errors.Is(err, store.ErrNotFound) {
		g := workflow.Default()
		if !save {
			return g, 0, nil
		}
		data, _ := json.Marshal(g)
		v, err := a.store.SaveWorkflow(ctx, orgID, data, nil)
		if errors.Is(err, store.ErrConflict) {
			return a.currentWorkflow(ctx, orgID, false) // saved by someone else just now
		}
		return g, v, err
	} else if err != nil {
		return workflow.Graph{}, 0, err
	}
	g, err := workflow.Parse(w.Graph)
	return g, w.Version, err
}

// workflowAt returns the version of the workflow a file runs under.
func (a *API) workflowAt(ctx context.Context, f *store.File) (workflow.Graph, error) {
	if f.WorkflowVersion == nil {
		return workflow.Default(), nil
	}
	w, err := a.store.WorkflowVersion(ctx, f.OrgID, *f.WorkflowVersion)
	if err != nil {
		return workflow.Graph{}, err
	}
	return workflow.Parse(w.Graph)
}

// workflowOptions is what the editor needs to offer valid choices.
func workflowOptions() map[string]any {
	return map[string]any{
		"roles": workflow.Roles, "formats": workflow.Formats, "chunk_sizes_kb": workflow.ChunkSizesKB,
		"max_nodes": workflow.MaxNodes, "max_upload_mb": workflow.MaxUploadMB, "max_approvals": workflow.MaxApprovals,
		"max_keep_hours": workflow.MaxUnfinishedHr, "default": workflow.Default(),
	}
}

func (a *API) getWorkflow(w http.ResponseWriter, r *http.Request, c *store.Context) {
	orgID := r.PathValue("org")
	g, v, err := a.currentWorkflow(r.Context(), orgID, false)
	if err != nil {
		internal(w, r, err)
		return
	}
	counts, err := a.store.RoleCounts(r.Context(), orgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"graph": g, "version": v, "options": workflowOptions(), "role_counts": counts})
}

// putWorkflow saves a new version of the workflow. Files already uploaded
// keep running under the version they started with.
func (a *API) putWorkflow(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Graph       json.RawMessage `json:"graph"`
		BaseVersion int             `json:"base_version"`
	}
	if !decodeMax(w, r, &in, 256<<10) {
		return
	}
	orgID := r.PathValue("org")
	v, err := a.saveWorkflow(r, c, orgID, in.Graph, &in.BaseVersion)
	if err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": v})
}

// saveWorkflow checks and stores a workflow. With a base version, it is
// refused if someone saved another version since.
func (a *API) saveWorkflow(r *http.Request, c *store.Context, orgID string, data []byte, base *int) (int, error) {
	g, err := workflow.Parse(data)
	if err != nil {
		return 0, userError(err.Error())
	}
	if base != nil {
		_, cur, err := a.currentWorkflow(r.Context(), orgID, false)
		if err != nil {
			return 0, err
		}
		if cur != *base {
			return 0, userError("Someone else saved the workflow while you were editing. Reload to see their changes.")
		}
	}
	clean, _ := json.Marshal(g) // stored as parsed, so unknown fields are dropped
	v, err := a.store.SaveWorkflow(r.Context(), orgID, clean, &c.User.ID)
	if errors.Is(err, store.ErrConflict) {
		return 0, userError("Someone else saved the workflow at the same moment. Reload and try again.")
	} else if err != nil {
		return 0, err
	}
	a.audit(r, &orgID, &c.User.ID, "workflow.saved", "version "+strconv.Itoa(v))
	return v, nil
}

// canUpload reports whether a member's roles let them upload.
func canUpload(g workflow.Graph, roles []string) bool {
	return slices.ContainsFunc(g.UploadStep().Roles, func(r string) bool { return slices.Contains(roles, r) })
}

// uploadRules tells the uploader's browser what the workflow allows, so it
// can refuse a file before encrypting it.
func (a *API) uploadRules(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if c.User.OrgID == nil {
		writeJSON(w, http.StatusOK, map[string]any{"can_upload": false})
		return
	}
	g, _, err := a.currentWorkflow(r.Context(), *c.User.OrgID, false)
	if err != nil {
		internal(w, r, err)
		return
	}
	up := g.UploadStep()
	writeJSON(w, http.StatusOK, map[string]any{
		"can_upload": canUpload(g, c.User.Roles), "uploader_roles": up.Roles,
		"formats": up.Formats, "max_bytes": int64(up.MaxMB) << 20, "chunk_size": g.EncryptStep().ChunkKB << 10,
	})
}
