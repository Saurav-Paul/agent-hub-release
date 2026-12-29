package storage_test

import (
	"agent-hub/internal/activity"
	"agent-hub/internal/kb"
	"agent-hub/internal/rooms"
	"agent-hub/internal/storage"
	"path/filepath"
	"testing"
)

func TestUsageBreakdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := storage.Open(path, activity.Schema, kb.Schema, rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO activity(at,kind,input) VALUES ('now','call','example');
 INSERT INTO rooms(id,title,task,budget,created_by,created_at,updated_at) VALUES ('id','title','task',100,'manager','now','now');
 INSERT INTO notes(slug,title,body,created_at,updated_at) VALUES ('n','test','note body','now','now')`); err != nil {
		t.Fatal(err)
	}
	u, err := storage.Usage(t.Context(), path)
	if err != nil || u.Activity <= 0 || u.Rooms <= 0 || u.Notes <= 0 || u.Total != u.Other+u.Notes+u.Rooms+u.Activity {
		t.Fatal(u, err)
	}
	t.Logf("estimated %t", u.Estimated)
}
