package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// QueryIDOverride is a persisted queryId override for one GraphQL operation.
type QueryIDOverride struct {
	Operation string
	QueryID   string
	UpdatedAt time.Time
}

// SaveManifest stores the queryIds and the feature-flag names a refresh found,
// per operation, all or none: a part of them would mix two x.com releases. An
// operation the refresh did not find keeps what is stored.
func (s *Store) SaveManifest(ids map[string]string, flags map[string][]string) error {
	return s.inTx(func(tx *sql.Tx) error {
		for op, qid := range ids {
			_, err := tx.Exec(
				`INSERT INTO query_ids(operation, query_id, updated_at) VALUES(?, ?, ?)
				 ON CONFLICT(operation) DO UPDATE SET query_id = excluded.query_id, updated_at = excluded.updated_at`,
				op, qid, time.Now().UTC())
			if err != nil {
				return err
			}
			// A release that gives op no flags leaves it out of flags.
			if _, err := tx.Exec(`DELETE FROM feature_flags WHERE operation = ?`, op); err != nil {
				return err
			}
		}
		for op, names := range flags {
			list, err := json.Marshal(names)
			if err != nil {
				return err
			}
			_, err = tx.Exec(
				`INSERT INTO feature_flags(operation, flags) VALUES(?, ?)
				 ON CONFLICT(operation) DO UPDATE SET flags = excluded.flags`,
				op, string(list))
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// AllFeatureFlags returns the stored feature-flag names per operation.
func (s *Store) AllFeatureFlags() (_ map[string][]string, err error) {
	rows, err := s.db.Query(`SELECT operation, flags FROM feature_flags`)
	if err != nil {
		return nil, err
	}
	defer closeJoin(rows, &err)
	out := map[string][]string{}
	for rows.Next() {
		var op, list string
		if err := rows.Scan(&op, &list); err != nil {
			return nil, err
		}
		var names []string
		if err := json.Unmarshal([]byte(list), &names); err != nil {
			return nil, fmt.Errorf("feature flags of %s: %w", op, err)
		}
		out[op] = names
	}
	return out, rows.Err()
}

// AllQueryIDs returns every stored queryId override as operation -> queryId.
func (s *Store) AllQueryIDs() (_ map[string]string, err error) {
	rows, err := s.db.Query(`SELECT operation, query_id FROM query_ids`)
	if err != nil {
		return nil, err
	}
	defer closeJoin(rows, &err)
	out := map[string]string{}
	for rows.Next() {
		var op, qid string
		if err := rows.Scan(&op, &qid); err != nil {
			return nil, err
		}
		out[op] = qid
	}
	return out, rows.Err()
}

// ListQueryIDs returns overrides with timestamps, for the admin view.
func (s *Store) ListQueryIDs() (_ []QueryIDOverride, err error) {
	rows, err := s.db.Query(`SELECT operation, query_id, updated_at FROM query_ids ORDER BY operation`)
	if err != nil {
		return nil, err
	}
	defer closeJoin(rows, &err)
	var out []QueryIDOverride
	for rows.Next() {
		var o QueryIDOverride
		if err := rows.Scan(&o.Operation, &o.QueryID, &o.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
