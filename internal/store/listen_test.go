package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestFollowsStayInOrganization(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	org, _, err := s.CreateOrgWithAdmin(ctx, "f-"+NewID()[:8], "F", NewID()[:8]+"@example.org", "Admin")
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := s.CreateOrgWithAdmin(ctx, "g-"+NewID()[:8], "G", NewID()[:8]+"@example.org", "Admin")
	if err != nil {
		t.Fatal(err)
	}
	ann, _ := s.CreateUser(ctx, org.ID, RoleUser, NewID()[:8]+"@example.org", "Ann 100%_x")
	bob, _ := s.CreateUser(ctx, org.ID, RoleUser, NewID()[:8]+"@example.org", "Bob")
	eve, _ := s.CreateUser(ctx, other.ID, RoleUser, NewID()[:8]+"@example.org", "Eve")

	if err := s.Follow(ctx, org.ID, ann.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Follow(ctx, org.ID, ann.ID, bob.ID); err != nil {
		t.Fatalf("following twice: %v", err)
	}
	if err := s.Follow(ctx, org.ID, ann.ID, eve.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("followed someone in another organization: %v", err)
	}
	if err := s.Follow(ctx, org.ID, ann.ID, ann.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("followed themselves: %v", err)
	}
	if _, err := s.PersonInOrg(ctx, org.ID, ann.ID, eve.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("saw a profile in another organization: %v", err)
	}
	p, err := s.PersonInOrg(ctx, org.ID, ann.ID, bob.ID)
	if err != nil || p.Followers != 1 || !p.IFollow || p.IsMe || p.IsArtist {
		t.Fatalf("profile %+v %v", p, err)
	}
	if list, _ := s.Following(ctx, org.ID, ann.ID, ann.ID, 10); len(list) != 1 || list[0].ID != bob.ID {
		t.Fatalf("following %+v", list)
	}
	if list, _ := s.Followers(ctx, org.ID, ann.ID, bob.ID, 10); len(list) != 1 || list[0].ID != ann.ID {
		t.Fatalf("followers %+v", list)
	}

	// Search: by name only, wildcards are literal, other organizations unseen.
	found := func(q string) int {
		list, err := s.SearchPeople(ctx, org.ID, ann.ID, q, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	if found("bo") != 1 || found("%") != 1 || found("_x") != 1 || found("Eve") != 0 || found("example.org") != 0 {
		t.Fatal("search found the wrong people")
	}

	if err := s.Unfollow(ctx, ann.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.PersonInOrg(ctx, org.ID, ann.ID, bob.ID); p.Followers != 0 || p.IFollow {
		t.Fatalf("after unfollow %+v", p)
	}
}

func TestTrackKeyGrant(t *testing.T) {
	s, pool := testStore(t)
	ctx := context.Background()
	org, _, err := s.CreateOrgWithAdmin(ctx, "k-"+NewID()[:8], "K", NewID()[:8]+"@example.org", "Admin")
	if err != nil {
		t.Fatal(err)
	}
	artist, _ := s.CreateUser(ctx, org.ID, RoleUser, NewID()[:8]+"@example.org", "")
	listener, _ := s.CreateUser(ctx, org.ID, RoleUser, NewID()[:8]+"@example.org", "L")

	// The service key is made once and never replaced.
	if _, _, found, err := s.ServiceKey(ctx, org.ID); found || err != nil {
		t.Fatalf("a new organization has a service key: %v", err)
	}
	pub := make([]byte, 1216)
	if err := s.AddServiceKey(ctx, org.ID, pub, []byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddServiceKey(ctx, org.ID, pub, []byte{2}); err != nil {
		t.Fatal(err)
	}
	if _, sealed, found, _ := s.ServiceKey(ctx, org.ID); !found || sealed[0] != 1 {
		t.Fatal("the service key was replaced")
	}

	var fileID string
	if err := pool.QueryRow(ctx, "INSERT INTO files (org_id, owner_id, outcome) VALUES ($1,$2,'published') RETURNING id", org.ID, artist.ID).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	acct := PaymentAccount{ID: NewID(), OrgID: org.ID, OwnerID: artist.ID, Provider: "test", Label: "Test", Public: map[string]string{}, Sealed: []byte{1}}
	if err := s.CreatePaymentAccount(ctx, acct); err != nil {
		t.Fatal(err)
	}
	if err := s.PutListing(ctx, Listing{FileID: fileID, ArtistID: artist.ID, Title: "Song", Currency: "EUR", Price: 100, AccountID: acct.ID, OnSale: true}); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.StoreListings(ctx, ListingFilter{OrgID: org.ID}); len(l) != 1 || l[0].ArtistName != "Unnamed artist" || l[0].KeyShared {
		t.Fatalf("listing %+v", l)
	}
	if l, _ := s.StoreListings(ctx, ListingFilter{OrgID: org.ID, Query: "son"}); len(l) != 1 {
		t.Fatal("search by title found nothing")
	}
	if l, _ := s.StoreListings(ctx, ListingFilter{OrgID: org.ID, Query: "%"}); len(l) != 0 {
		t.Fatal("a wildcard matched")
	}
	rule, _ := json.Marshal(map[string]any{"mode": "none"})
	o, err := s.CreateOrder(ctx, Order{OrgID: org.ID, ListenerID: listener.ID, ArtistID: artist.ID, FileID: fileID, Title: "Song",
		Currency: "EUR", Price: 100, Total: 100, FeeRule: rule, AccountID: acct.ID, Provider: "test"})
	if err != nil {
		t.Fatal(err)
	}
	s.OrderStarted(ctx, o.ID, o.ID)
	if _, err := s.MarkPaid(ctx, o.ID, "p"); err != nil {
		t.Fatal(err)
	}
	waitingFor := func() string {
		lib, _ := s.Library(ctx, listener.ID)
		if len(lib) != 1 {
			t.Fatalf("library %+v", lib)
		}
		return lib[0].WaitingFor
	}
	if w := waitingFor(); w != "your_key" {
		t.Fatalf("waiting for %q", w)
	}
	if err := s.CreateKeys(ctx, listener.ID, UserKeys{KEMPublic: make([]byte, 1216), MLDSAPublic: make([]byte, 1952),
		Ed25519Public: make([]byte, 32), PrivateBundle: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if w := waitingFor(); w != "artist" {
		t.Fatalf("waiting for %q", w)
	}
	if g, _ := s.WaitingGrants(ctx, "", fileID, 10); len(g) != 0 {
		t.Fatal("a grant is ready before the artist shared the key")
	}
	if err := s.SetServiceKey(ctx, listener.ID, fileID, []byte{9}); !errors.Is(err, ErrNotFound) {
		t.Fatal("someone else shared the artist's key")
	}
	if err := s.SetServiceKey(ctx, artist.ID, fileID, []byte{9}); err != nil {
		t.Fatal(err)
	}
	g, err := s.WaitingGrants(ctx, listener.ID, "", 10)
	if err != nil || len(g) != 1 || g[0].FileID != fileID || g[0].Wrapped[0] != 9 {
		t.Fatalf("grants %+v %v", g, err)
	}
	if err := s.SetLibraryKey(ctx, listener.ID, fileID, []byte{7}); err != nil {
		t.Fatal(err)
	}
	if w := waitingFor(); w != "" {
		t.Fatalf("still waiting for %q", w)
	}
	if g, _ := s.WaitingGrants(ctx, "", "", 10); len(g) != 0 {
		t.Fatal("a granted key is still waiting")
	}
	// The file has no manifest, so it is not playable; another listener never is.
	if _, err := s.PlayableTrack(ctx, org.ID, artist.ID, fileID); !errors.Is(err, ErrNotFound) {
		t.Fatal("a track played for someone who did not buy it")
	}
}
