package workflow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultIsValid(t *testing.T) {
	g := Default()
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	if n := g.AfterUpload(); n.ID != "edit" {
		t.Fatalf("after upload: %s", n.ID)
	}
	if n := g.Decide("edit", Approved); n.ID != "moderate" {
		t.Fatalf("after editor approves: %s", n.ID)
	}
	if n := g.Decide("moderate", Rejected); n.Type != Returned {
		t.Fatalf("after moderator rejects: %s", n.ID)
	}
	if r := g.ReviewRoles(); len(r) != 2 {
		t.Fatalf("review roles %v", r)
	}
}

func TestSettleSkipsChecks(t *testing.T) {
	g := Default()
	g.Nodes = append(g.Nodes, Node{ID: "bot", Type: Check, X: 1, Y: 1})
	g.Edges[2] = Edge{"store", Next, "bot"}
	g.Edges = append(g.Edges, Edge{"bot", Next, "edit"})
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	if n := g.AfterUpload(); n.ID != "edit" {
		t.Fatalf("after upload: %s", n.ID)
	}
}

func TestNoReviewPublishesAtOnce(t *testing.T) {
	g := Default()
	g.Edges[2] = Edge{"store", Next, "publish"}
	g.Nodes = g.Nodes[:3]
	g.Nodes = append(g.Nodes, Node{ID: "publish", Type: Publish})
	g.Edges = g.Edges[:3]
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	if n := g.AfterUpload(); n.Type != Publish {
		t.Fatalf("after upload: %s", n.ID)
	}
}

func TestInvalid(t *testing.T) {
	cases := map[string]func(g *Graph){
		"loop":        func(g *Graph) { g.Edges[4] = Edge{"edit", Rejected, "edit"} },
		"open exit":   func(g *Graph) { g.Edges = g.Edges[:len(g.Edges)-1] },
		"two edges":   func(g *Graph) { g.Edges = append(g.Edges, Edge{"edit", Approved, "publish"}) },
		"unreachable": func(g *Graph) { g.Nodes = append(g.Nodes, Node{ID: "lost", Type: Publish}) },
		"second upload": func(g *Graph) {
			g.Nodes = append(g.Nodes, Node{ID: "u2", Type: Upload, Roles: []string{"artist"}, MaxMB: 1})
		},
		"bad chunk":       func(g *Graph) { g.Nodes[1].ChunkKB = 100 },
		"bad role":        func(g *Graph) { g.Nodes[3].Role = "listener" },
		"no uploaders":    func(g *Graph) { g.Nodes[0].Roles = nil },
		"bad format":      func(g *Graph) { g.Nodes[0].Formats = []string{"exe"} },
		"skip encrypt":    func(g *Graph) { g.Edges[0] = Edge{"upload", Next, "store"} },
		"back to upload":  func(g *Graph) { g.Edges[4] = Edge{"edit", Rejected, "upload"} },
		"duplicate id":    func(g *Graph) { g.Nodes[6].ID = "publish" },
		"no publish":      func(g *Graph) { g.Nodes[5].Type = Returned },
		"unknown type":    func(g *Graph) { g.Nodes[6].Type = "teleport" },
		"too many approv": func(g *Graph) { g.Nodes[3].Approvals = 9 },
		"off canvas":      func(g *Graph) { g.Nodes[3].X = -5 },
	}
	for name, spoil := range cases {
		g := Default()
		spoil(&g)
		if err := g.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseRoundTrip(t *testing.T) {
	data, _ := json.Marshal(Default())
	if _, err := Parse(data); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]byte(`{"nodes":`)); err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Fatal("broken JSON accepted")
	}
}
