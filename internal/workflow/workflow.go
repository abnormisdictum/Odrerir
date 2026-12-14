// Package workflow describes what happens to an upload, as a small graph
// that an organization's admin edits: upload, encrypt and split, store,
// then any number of review and check steps, ending in "published" or
// "returned to the artist".
//
// The server cannot read uploaded music, so steps that look at the audio
// (format checks) run in the uploader's browser, and review steps are done
// by people whose keys the file was shared with.
package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// Node types.
const (
	Upload   = "upload"   // start: who may upload, which formats, how big
	Encrypt  = "encrypt"  // split into chunks and encrypt in the browser
	Store    = "store"    // keep the encrypted chunks
	Review   = "review"   // people with a role approve or reject
	Check    = "check"    // automated check by a bot (not built yet: passes)
	Publish  = "publish"  // end: ready for listeners
	Returned = "returned" // end: sent back to the artist
)

// Ports are the exits of a node.
const (
	Next     = "next"
	Approved = "approved"
	Rejected = "rejected"
)

// Roles a person can hold in an organization, besides being its admin.
const (
	RoleArtist    = "artist"
	RoleEditor    = "editor"
	RoleModerator = "moderator"
	RoleListener  = "listener"
	RoleBot       = "bot"
)

// Roles lists every role, in the order the interface shows them.
var Roles = []string{RoleArtist, RoleEditor, RoleModerator, RoleListener, RoleBot}

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool { return slices.Contains(Roles, r) }

// Formats an upload step can allow. Checked in the uploader's browser by
// file extension, because the server only sees encrypted data.
var Formats = []string{"wav", "flac", "aiff", "alac", "mp3", "aac", "m4a", "ogg", "opus", "wma", "dsd", "dsf"}

// ChunkSizesKB are the chunk sizes an encrypt step can use.
var ChunkSizesKB = []int{64, 256, 1024}

// Limits on a graph and its settings.
const (
	MaxNodes        = 40
	MaxLabel        = 60
	MaxUploadMB     = 64 << 10 // 64 GB
	MaxApprovals    = 5
	MaxUnfinishedHr = 168
	MaxCanvas       = 8000
)

// Node is one step. Only the settings for its type are used.
type Node struct {
	ID    string  `json:"id" yaml:"id"`
	Type  string  `json:"type" yaml:"type"`
	Label string  `json:"label,omitempty" yaml:"label,omitempty"`
	X     float64 `json:"x" yaml:"x"`
	Y     float64 `json:"y" yaml:"y"`

	Roles     []string `json:"roles,omitempty" yaml:"roles,omitempty"`           // upload: who may upload
	Formats   []string `json:"formats,omitempty" yaml:"formats,omitempty"`       // upload: allowed formats; empty = any
	MaxMB     int      `json:"max_mb,omitempty" yaml:"max_mb,omitempty"`         // upload: largest file
	ChunkKB   int      `json:"chunk_kb,omitempty" yaml:"chunk_kb,omitempty"`     // encrypt
	KeepHours int      `json:"keep_hours,omitempty" yaml:"keep_hours,omitempty"` // store: how long an unfinished upload is kept
	Role      string   `json:"role,omitempty" yaml:"role,omitempty"`             // review: who reviews
	Approvals int      `json:"approvals,omitempty" yaml:"approvals,omitempty"`   // review: approvals needed
}

// Edge connects a node's exit to the next node.
type Edge struct {
	From string `json:"from" yaml:"from"`
	Port string `json:"port" yaml:"port"`
	To   string `json:"to" yaml:"to"`
}

// Graph is a whole workflow.
type Graph struct {
	Nodes []Node `json:"nodes" yaml:"nodes"`
	Edges []Edge `json:"edges" yaml:"edges"`
}

// Default is the workflow every organization starts with: an editor and
// then a moderator approve each upload before it is published.
func Default() Graph {
	return Graph{
		Nodes: []Node{
			{ID: "upload", Type: Upload, X: 40, Y: 120, Roles: []string{RoleArtist}, MaxMB: 4096},
			{ID: "encrypt", Type: Encrypt, X: 272, Y: 120, ChunkKB: 64},
			{ID: "store", Type: Store, X: 504, Y: 120, KeepHours: 24},
			{ID: "edit", Type: Review, Label: "Editor review", X: 736, Y: 120, Role: RoleEditor, Approvals: 1},
			{ID: "moderate", Type: Review, Label: "Moderation", X: 968, Y: 120, Role: RoleModerator, Approvals: 1},
			{ID: "publish", Type: Publish, X: 1200, Y: 40},
			{ID: "returned", Type: Returned, X: 1200, Y: 220},
		},
		Edges: []Edge{
			{"upload", Next, "encrypt"}, {"encrypt", Next, "store"}, {"store", Next, "edit"},
			{"edit", Approved, "moderate"}, {"edit", Rejected, "returned"},
			{"moderate", Approved, "publish"}, {"moderate", Rejected, "returned"},
		},
	}
}

// Ports returns the exits a node type has.
func Ports(typ string) []string {
	switch typ {
	case Upload, Encrypt, Store, Check:
		return []string{Next}
	case Review:
		return []string{Approved, Rejected}
	}
	return nil
}

// IsEnd reports whether a node type finishes the workflow.
func IsEnd(typ string) bool { return typ == Publish || typ == Returned }

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// Parse reads and checks a graph.
func Parse(data []byte) (Graph, error) {
	var g Graph
	if err := json.Unmarshal(data, &g); err != nil {
		return g, errors.New("The workflow is not valid.")
	}
	return g, g.Validate()
}

// Validate checks that a graph is a workflow that can run: known steps
// with sensible settings, the fixed start (upload, encrypt, store), every
// exit connected, no loops, and every step reachable.
func (g Graph) Validate() error {
	if len(g.Nodes) == 0 || len(g.Nodes) > MaxNodes {
		return fmt.Errorf("A workflow has between 1 and %d steps.", MaxNodes)
	}
	byID := map[string]*Node{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if !idPattern.MatchString(n.ID) || byID[n.ID] != nil {
			return errors.New("Every step needs its own short id.")
		}
		byID[n.ID] = n
		if err := n.validate(); err != nil {
			return err
		}
	}
	for _, typ := range []string{Upload, Encrypt, Store} {
		if g.count(typ) != 1 {
			return fmt.Errorf("A workflow has exactly one %q step.", Title(typ))
		}
	}
	if g.count(Publish) == 0 {
		return errors.New("A workflow needs a \"Published\" ending.")
	}
	if err := g.validateEdges(byID); err != nil {
		return err
	}
	if g.byType(Upload).next(g, Next) != g.byType(Encrypt) || g.byType(Encrypt).next(g, Next) != g.byType(Store) {
		return errors.New("Upload must lead to \"Encrypt and split\", and that to \"Store\".")
	}
	return g.validateShape()
}

func (n *Node) validate() error {
	if n.X < 0 || n.X > MaxCanvas || n.Y < 0 || n.Y > MaxCanvas {
		return errors.New("A step is outside the canvas.")
	}
	if len(n.Label) > MaxLabel {
		return fmt.Errorf("A step's name has at most %d characters.", MaxLabel)
	}
	switch n.Type {
	case Upload:
		if len(n.Roles) == 0 || !allValid(n.Roles, ValidRole) {
			return errors.New("Choose who may upload.")
		}
		if !allValid(n.Formats, func(f string) bool { return slices.Contains(Formats, f) }) {
			return errors.New("Unknown file format.")
		}
		if n.MaxMB < 1 || n.MaxMB > MaxUploadMB {
			return fmt.Errorf("The largest upload is between 1 MB and %d MB.", MaxUploadMB)
		}
	case Encrypt:
		if !slices.Contains(ChunkSizesKB, n.ChunkKB) {
			return errors.New("Choose a chunk size of 64 KB, 256 KB or 1 MB.")
		}
	case Store:
		if n.KeepHours < 1 || n.KeepHours > MaxUnfinishedHr {
			return fmt.Errorf("Unfinished uploads are kept between 1 and %d hours.", MaxUnfinishedHr)
		}
	case Review:
		if n.Role != RoleEditor && n.Role != RoleModerator {
			return errors.New("A review is done by editors or moderators.")
		}
		if n.Approvals < 1 || n.Approvals > MaxApprovals {
			return fmt.Errorf("A review needs between 1 and %d approvals.", MaxApprovals)
		}
	case Check, Publish, Returned:
	default:
		return errors.New("Unknown kind of step.")
	}
	return nil
}

func allValid(xs []string, ok func(string) bool) bool {
	seen := map[string]bool{}
	for _, x := range xs {
		if !ok(x) || seen[x] {
			return false
		}
		seen[x] = true
	}
	return true
}

// validateEdges checks that every exit is connected exactly once, to a
// step that exists, and that ends have no exits.
func (g Graph) validateEdges(byID map[string]*Node) error {
	seen := map[[2]string]bool{}
	for _, e := range g.Edges {
		from, to := byID[e.From], byID[e.To]
		if from == nil || to == nil || !slices.Contains(Ports(from.Type), e.Port) {
			return errors.New("A connection points to a step or exit that does not exist.")
		}
		if to.Type == Upload {
			return errors.New("Nothing can lead back to the upload.")
		}
		k := [2]string{e.From, e.Port}
		if seen[k] {
			return fmt.Errorf("%q has two connections from one exit.", from.Name())
		}
		seen[k] = true
	}
	for _, n := range g.Nodes {
		for _, p := range Ports(n.Type) {
			if !seen[[2]string{n.ID, p}] {
				return fmt.Errorf("Connect the %q exit of %q.", p, n.Name())
			}
		}
	}
	return nil
}

// validateShape checks there are no loops and every step can be reached.
func (g Graph) validateShape() error {
	const (
		unseen = iota
		active
		done
	)
	mark := map[string]int{}
	var visit func(id string) error
	visit = func(id string) error {
		switch mark[id] {
		case active:
			return errors.New("The workflow has a loop. Every path must end.")
		case done:
			return nil
		}
		mark[id] = active
		for _, e := range g.Edges {
			if e.From == id {
				if err := visit(e.To); err != nil {
					return err
				}
			}
		}
		mark[id] = done
		return nil
	}
	if err := visit(g.byType(Upload).ID); err != nil {
		return err
	}
	for _, n := range g.Nodes {
		if mark[n.ID] != done {
			return fmt.Errorf("%q cannot be reached from the upload.", n.Name())
		}
	}
	return nil
}

func (g Graph) count(typ string) int {
	n := 0
	for _, x := range g.Nodes {
		if x.Type == typ {
			n++
		}
	}
	return n
}

func (g Graph) byType(typ string) *Node {
	for i := range g.Nodes {
		if g.Nodes[i].Type == typ {
			return &g.Nodes[i]
		}
	}
	return nil
}

// Node finds a step by id.
func (g Graph) Node(id string) *Node {
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			return &g.Nodes[i]
		}
	}
	return nil
}

func (n *Node) next(g Graph, port string) *Node {
	if n == nil {
		return nil
	}
	for _, e := range g.Edges {
		if e.From == n.ID && e.Port == port {
			return g.Node(e.To)
		}
	}
	return nil
}

// Title is the default name of a node type.
func Title(typ string) string {
	return map[string]string{
		Upload: "Upload", Encrypt: "Encrypt and split", Store: "Store", Review: "Review",
		Check: "Automated check", Publish: "Published", Returned: "Returned to artist",
	}[typ]
}

// Name is a step's label, or its type's name.
func (n *Node) Name() string {
	if n.Label != "" {
		return n.Label
	}
	return Title(n.Type)
}

// UploadStep, EncryptStep and StoreStep return the fixed start steps of
// a valid graph.
func (g Graph) UploadStep() *Node  { return g.byType(Upload) }
func (g Graph) EncryptStep() *Node { return g.byType(Encrypt) }
func (g Graph) StoreStep() *Node   { return g.byType(Store) }

// Settle moves from a step through every step that needs nobody (store,
// automated checks) and returns the first step that waits for people, or
// an ending.
func (g Graph) Settle(id string) *Node {
	n := g.Node(id)
	for n != nil && !IsEnd(n.Type) && n.Type != Review {
		n = n.next(g, Next)
	}
	return n
}

// AfterUpload is where a freshly uploaded file goes.
func (g Graph) AfterUpload() *Node { return g.Settle(g.StoreStep().ID) }

// Decide follows a review step's exit and settles.
func (g Graph) Decide(id, port string) *Node {
	n := g.Node(id).next(g, port)
	if n == nil {
		return nil
	}
	return g.Settle(n.ID)
}

// ReviewRoles lists the roles that review files in this workflow: a file's
// key is shared with the people holding them when it is uploaded.
func (g Graph) ReviewRoles() []string {
	var out []string
	for _, n := range g.Nodes {
		if n.Type == Review && !slices.Contains(out, n.Role) {
			out = append(out, n.Role)
		}
	}
	return out
}
