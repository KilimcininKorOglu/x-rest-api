package store

import "testing"

// TestAuditKeepsTheNewestRows checks the trail holds at most the newest 10,000
// rows, so it cannot fill the disk.
func TestAuditKeepsTheNewestRows(t *testing.T) {
	s := openTemp(t)
	execAll(t, s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 10000)
		INSERT INTO audit_log(admin, remote_ip, action, target, old_value, new_value)
		SELECT 'example_admin', '192.0.2.10', 'old', i, '', '' FROM n`)
	if err := s.RecordAudit(AuditEntry{Action: "new"}, AuditEntry{Action: "newest"}); err != nil {
		t.Fatalf("RecordAudit: %v", err)
	}
	n, err := s.CountAudit()
	if err != nil || n != 10000 {
		t.Errorf("rows = %d, %v; want 10000", n, err)
	}
	newest, err := s.ListAudit(1, 0)
	if err != nil || len(newest) != 1 || newest[0].Action != "newest" {
		t.Errorf("newest row = %+v, %v", newest, err)
	}
	oldest, err := s.ListAudit(1, 9999)
	if err != nil || len(oldest) != 1 || oldest[0].Target != "3" {
		t.Errorf("oldest row = %+v, %v; want the third one", oldest, err)
	}
}
