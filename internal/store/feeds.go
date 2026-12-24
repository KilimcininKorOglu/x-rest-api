package store

import "database/sql"

// feedCols selects a feed joined with its key's name. Every query that uses it
// joins api_keys as k.
const feedCols = `f.id, f.api_key_id, k.name, f.kind, f.target, f.count, f.created_at`

func scanFeed(sc interface{ Scan(...any) error }) (Feed, error) {
	var f Feed
	err := sc.Scan(&f.ID, &f.APIKeyID, &f.KeyName, &f.Kind, &f.Target, &f.Count, &f.Created)
	return f, err
}

// CreateFeed stores a feed of the key keyID under the SHA-256 tokenHash of its
// token.
func (s *Store) CreateFeed(keyID int64, tokenHash, kind, target string, count int) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO feeds(api_key_id, token_hash, kind, target, count) VALUES(?, ?, ?, ?, ?)`,
		keyID, tokenHash, kind, target, count)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FeedByTokenHash returns the feed whose token hashes to tokenHash, only while
// its key is enabled; otherwise it returns sql.ErrNoRows. A deleted key takes
// its feeds with it (ON DELETE CASCADE).
func (s *Store) FeedByTokenHash(tokenHash string) (Feed, error) {
	return scanFeed(s.db.QueryRow(`SELECT `+feedCols+` FROM feeds f JOIN api_keys k ON k.id = f.api_key_id
		WHERE f.token_hash = ? AND k.enabled = 1`, tokenHash))
}

// FeedsForKey returns the feeds of the key keyID, oldest first.
func (s *Store) FeedsForKey(keyID int64) ([]Feed, error) {
	return s.queryFeeds(`SELECT `+feedCols+` FROM feeds f JOIN api_keys k ON k.id = f.api_key_id
		WHERE f.api_key_id = ? ORDER BY f.id`, keyID)
}

// ListFeeds returns every feed, oldest first.
func (s *Store) ListFeeds() ([]Feed, error) {
	return s.queryFeeds(`SELECT ` + feedCols + ` FROM feeds f JOIN api_keys k ON k.id = f.api_key_id ORDER BY f.id`)
}

func (s *Store) queryFeeds(q string, args ...any) (_ []Feed, err error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer closeJoin(rows, &err)
	var out []Feed
	for rows.Next() {
		f, err := scanFeed(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// DeleteFeedForKey removes the feed id when the key keyID owns it. It returns
// sql.ErrNoRows when no feed of that key has the id, so a key cannot delete
// another key's feed.
func (s *Store) DeleteFeedForKey(id, keyID int64) error {
	return matched(s.db.Exec(`DELETE FROM feeds WHERE id = ? AND api_key_id = ?`, id, keyID))
}

// DeleteFeed removes the feed id, whichever key owns it.
func (s *Store) DeleteFeed(id int64, audit ...AuditEntry) error {
	return s.audited(audit, func(tx *sql.Tx) error {
		return matched(tx.Exec(`DELETE FROM feeds WHERE id = ?`, id))
	})
}

// matched turns an UPDATE or DELETE that matched no row into sql.ErrNoRows.
func matched(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
