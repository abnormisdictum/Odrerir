package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Person is a member of an organization as other members see them: never
// their email or roles, only their name and what they do in the open.
type Person struct {
	ID        string `json:"id"`
	Name      string `json:"name"` // "" if they set none
	IsArtist  bool   `json:"is_artist"`
	Followers int    `json:"followers"`
	Following int    `json:"following"`
	IFollow   bool   `json:"i_follow"` // the viewer follows them
	IsMe      bool   `json:"is_me"`
}

// personCols needs $1 = the viewer's id and the users table as u. Counts
// include only enabled people in the same organization.
const personCols = `u.id, u.name,
	EXISTS (SELECT 1 FROM listings l JOIN files f ON f.id=l.file_id
		WHERE l.artist_id=u.id AND l.org_id=u.org_id AND l.on_sale AND f.outcome='published'),
	(SELECT count(*) FROM follows x JOIN users y ON y.id=x.follower_id
		WHERE x.followee_id=u.id AND y.org_id=u.org_id AND NOT y.disabled),
	(SELECT count(*) FROM follows x JOIN users y ON y.id=x.followee_id
		WHERE x.follower_id=u.id AND y.org_id=u.org_id AND NOT y.disabled),
	EXISTS (SELECT 1 FROM follows x WHERE x.follower_id=$1 AND x.followee_id=u.id),
	u.id=$1`

func collectPeople(rows pgx.Rows, err error) ([]Person, error) {
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Person, error) {
		var p Person
		return p, r.Scan(&p.ID, &p.Name, &p.IsArtist, &p.Followers, &p.Following, &p.IFollow, &p.IsMe)
	})
}

// PersonInOrg reads one enabled member of the viewer's organization.
func (s *Store) PersonInOrg(ctx context.Context, orgID, viewerID, id string) (*Person, error) {
	list, err := collectPeople(s.db.Read.Query(ctx, "SELECT "+personCols+` FROM users u
		WHERE u.id=$3 AND u.org_id=$2 AND NOT u.disabled`, viewerID, orgID, id))
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// SearchPeople finds enabled members of an organization by name. Emails
// are never searched, so they cannot be guessed.
func (s *Store) SearchPeople(ctx context.Context, orgID, viewerID, q string, limit int) ([]Person, error) {
	return collectPeople(s.db.Read.Query(ctx, "SELECT "+personCols+` FROM users u
		WHERE u.org_id=$2 AND NOT u.disabled AND u.name <> '' AND u.name ILIKE $3 ESCAPE '\'
		ORDER BY lower(u.name), u.id LIMIT $4`, viewerID, orgID, likePattern(q), limit))
}

// Following lists whom a person follows, in their organization, newest first.
func (s *Store) Following(ctx context.Context, orgID, viewerID, personID string, limit int) ([]Person, error) {
	return collectPeople(s.db.Read.Query(ctx, "SELECT "+personCols+` FROM follows f JOIN users u ON u.id=f.followee_id
		WHERE f.follower_id=$3 AND u.org_id=$2 AND NOT u.disabled ORDER BY f.created_at DESC LIMIT $4`,
		viewerID, orgID, personID, limit))
}

// Followers lists who follows a person, in their organization, newest first.
func (s *Store) Followers(ctx context.Context, orgID, viewerID, personID string, limit int) ([]Person, error) {
	return collectPeople(s.db.Read.Query(ctx, "SELECT "+personCols+` FROM follows f JOIN users u ON u.id=f.follower_id
		WHERE f.followee_id=$3 AND u.org_id=$2 AND NOT u.disabled ORDER BY f.created_at DESC LIMIT $4`,
		viewerID, orgID, personID, limit))
}

// Follow makes the follower follow an enabled member of their own
// organization. ErrNotFound if there is no such member.
func (s *Store) Follow(ctx context.Context, orgID, followerID, followeeID string) error {
	if followerID == followeeID {
		return ErrNotFound
	}
	_, err := s.db.Write.Exec(ctx, `INSERT INTO follows (follower_id, followee_id)
		SELECT $2, u.id FROM users u WHERE u.id=$3 AND u.org_id=$1 AND NOT u.disabled
		ON CONFLICT DO NOTHING`, orgID, followerID, followeeID)
	if err != nil {
		return mapErr(err)
	}
	var ok bool
	err = s.db.Write.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM follows f JOIN users u ON u.id=f.followee_id
		WHERE f.follower_id=$1 AND f.followee_id=$2 AND u.org_id=$3)`, followerID, followeeID, orgID).Scan(&ok)
	if err == nil && !ok {
		err = ErrNotFound
	}
	return mapErr(err)
}

// Unfollow stops following someone (doing nothing if they did not).
func (s *Store) Unfollow(ctx context.Context, followerID, followeeID string) error {
	_, err := s.db.Write.Exec(ctx, "DELETE FROM follows WHERE follower_id=$1 AND followee_id=$2", followerID, followeeID)
	return mapErr(err)
}
