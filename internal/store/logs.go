package store

import (
	"database/sql"
	"time"
)

// InsertLog records one /v1 request.
func (s *Store) InsertLog(l RequestLog) error {
	_, err := s.db.Exec(
		`INSERT INTO request_logs
		 (api_key_id, account_id, method, path, query, status, duration_ms, upstream_status, error, remote_ip, request_id)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.APIKeyID, l.AccountID, l.Method, l.Path, l.Query, l.Status,
		l.DurationMS, l.UpstreamStatus, l.Error, l.RemoteIP, l.RequestID)
	return err
}

// ListLogs returns request logs newest-first, filtered by path substring or
// request id.
func (s *Store) ListLogs(f LogFilter) (_ []RequestLog, err error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := s.db.Query(
		`SELECT id, ts, api_key_id, account_id, method, path, query, status,
		        duration_ms, upstream_status, error, remote_ip, request_id
		 FROM request_logs
		 WHERE (? = '' OR path LIKE '%' || ? || '%' OR request_id = ?)
		 ORDER BY id DESC LIMIT ? OFFSET ?`,
		f.Path, f.Path, f.Path, f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}
	defer closeJoin(rows, &err)

	var out []RequestLog
	for rows.Next() {
		l, err := scanLog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func scanLog(sc interface{ Scan(...any) error }) (RequestLog, error) {
	var l RequestLog
	var apiKeyID, accountID, upstream sql.NullInt64
	err := sc.Scan(&l.ID, &l.TS, &apiKeyID, &accountID, &l.Method, &l.Path, &l.Query,
		&l.Status, &l.DurationMS, &upstream, &l.Error, &l.RemoteIP, &l.RequestID)
	if err != nil {
		return RequestLog{}, err
	}
	if apiKeyID.Valid {
		l.APIKeyID = &apiKeyID.Int64
	}
	if accountID.Valid {
		l.AccountID = &accountID.Int64
	}
	if upstream.Valid {
		n := int(upstream.Int64)
		l.UpstreamStatus = &n
	}
	return l, nil
}

// CountLogs returns the total number of request logs.
func (s *Store) CountLogs() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM request_logs`).Scan(&n)
	return n, err
}

// CountLogsFiltered returns how many request logs match the filter. The logs
// view needs the filtered total, because the page count follows the filter.
func (s *Store) CountLogsFiltered(f LogFilter) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM request_logs
		 WHERE (? = '' OR path LIKE '%' || ? || '%' OR request_id = ?)`, f.Path, f.Path, f.Path).Scan(&n)
	return n, err
}

// sqliteStamp formats t the way SQLite's CURRENT_TIMESTAMP writes the ts
// column (UTC, second precision), so a bound time compares as text correctly.
func sqliteStamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }

// CountFailedSince counts requests at or after since that failed on the
// service's side: a 5xx answer, or an error from x.com (upstream_status is
// recorded only then), which fail passes on with x.com's own 4xx status, such
// as a 429 rate limit. A 4xx the server gave without asking x.com is the
// caller's mistake and is not counted.
func (s *Store) CountFailedSince(since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM request_logs WHERE (status >= 500 OR upstream_status IS NOT NULL) AND ts >= ?`,
		sqliteStamp(since)).Scan(&n)
	return n, err
}

// DeleteLogsOlderThan removes logs older than the given number of days. A value
// of zero or less disables retention and deletes nothing.
func (s *Store) DeleteLogsOlderThan(days int) (int64, error) {
	if days <= 0 {
		return 0, nil
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)
	res, err := s.db.Exec(`DELETE FROM request_logs WHERE ts < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
