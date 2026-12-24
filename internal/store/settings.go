package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

// Setting keys used across the app.
const (
	SettingProxy          = "proxy"
	SettingUserAgent      = "user_agent"
	SettingClientProfile  = "client_profile"
	SettingTxID           = "tx_id"
	SettingEnableWrites   = "enable_writes"
	SettingLogRetention   = "log_retention_days"
	SettingPublicFallback = "enable_public_fallback"
	// SettingEnableSearchFeeds allows creating search feeds. They read
	// SearchTimeline on a fixed schedule, which x.com watches for bot-like
	// traffic, so creating one is opt-in; saved search feeds keep serving.
	SettingEnableSearchFeeds = "enable_search_feeds"
	// SettingAutoRefreshQueryIDs runs the queryId refresh at startup and then
	// every hour, so a fresh install picks up rotated ids without a manual
	// admin refresh. Off by default because the first refresh downloads x.com's
	// client chunks.
	SettingAutoRefreshQueryIDs = "auto_refresh_query_ids"
	// SettingDailyRequestLimit caps the reads sent per account per UTC day
	// (0 = unlimited), so a single account is not overused in one day.
	SettingDailyRequestLimit = "daily_request_limit"
	// SettingRateLimitReserve is the share of an op's x-rate-limit-limit, in
	// percent, an account keeps unused: rotation skips the account on the op
	// once its remaining requests fall to that share (0 = use the whole limit).
	SettingRateLimitReserve = "rate_limit_reserve_pct"
	// SettingBackupKeep is how many daily backups stay on disk (0 = take none).
	SettingBackupKeep = "backup_keep"
)

// DefaultRateLimitReserve is the reserve percent when the setting is unset.
const DefaultRateLimitReserve = 10

// DefaultBackupKeep is the number of daily backups kept when the setting is
// unset.
const DefaultBackupKeep = 7

// BackupKeep returns the number of daily backups to keep: DefaultBackupKeep
// when unset, an error for a stored value that is not 0 or a positive whole
// number.
func (s *Store) BackupKeep() (int, error) {
	v, err := s.GetSetting(SettingBackupKeep, "")
	if err != nil {
		return 0, err
	}
	if v == "" {
		return DefaultBackupKeep, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("setting %s holds %q, not a whole number of 0 or more", SettingBackupKeep, v)
	}
	return n, nil
}

// LogRetention returns the days request logs are kept: 0, which keeps them
// forever, when unset, an error for a stored value that is not 0 or a positive
// whole number.
func (s *Store) LogRetention() (int, error) {
	n, err := s.SettingInt(SettingLogRetention)
	if err == nil && n < 0 {
		return 0, fmt.Errorf("setting %s holds %d, not a whole number of 0 or more", SettingLogRetention, n)
	}
	return n, err
}

// RateLimitReserve returns the reserve percent: DefaultRateLimitReserve when
// unset, an error for a stored value that is not a whole number from 0 to 99
// (100 or more would lock an account on every reply).
func (s *Store) RateLimitReserve() (int, error) {
	v, err := s.GetSetting(SettingRateLimitReserve, "")
	if err != nil {
		return 0, err
	}
	if v == "" {
		return DefaultRateLimitReserve, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 99 {
		return 0, fmt.Errorf("setting %s holds %q, not a whole number from 0 to 99", SettingRateLimitReserve, v)
	}
	return n, nil
}

// GetSetting returns the value for key, or def when the key is absent.
func (s *Store) GetSetting(key, def string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	if err != nil {
		return def, err
	}
	return v, nil
}

// SettingInt returns an integer setting, 0 when it is unset. A read error and a
// stored value that is not a number are errors, because a silent 0 changes
// behavior (0 is "no cap").
func (s *Store) SettingInt(key string) (int, error) {
	v, err := s.GetSetting(key, "")
	if err != nil || v == "" {
		return 0, err
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("setting %s holds %q, not a number: %w", key, v, err)
	}
	return n, nil
}

// SetSetting upserts a setting.
func (s *Store) SetSetting(key, value string) error {
	return s.SaveSettings([][2]string{{key, value}})
}

// SaveSettings upserts key/value pairs, all or none.
func (s *Store) SaveSettings(pairs [][2]string, audit ...AuditEntry) error {
	return s.audited(audit, func(tx *sql.Tx) error {
		for _, kv := range pairs {
			_, err := tx.Exec(
				`INSERT INTO settings(key, value) VALUES(?, ?)
				 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
				kv[0], kv[1])
			if err != nil {
				return fmt.Errorf("save setting %s: %w", kv[0], err)
			}
		}
		return nil
	})
}

// GetSettingBool returns a boolean setting.
func (s *Store) GetSettingBool(key string, def bool) bool {
	v, err := s.GetSetting(key, "")
	if err != nil || v == "" {
		return def
	}
	return v == "true" || v == "1"
}

// AllSettings returns every stored setting.
func (s *Store) AllSettings() (_ map[string]string, err error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer closeJoin(rows, &err)
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}
