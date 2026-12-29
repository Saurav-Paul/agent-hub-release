package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"modernc.org/sqlite"
)

// DatabaseUsage reports pages (including indexes) where dbstat is built in.
// Some SQLite builds omit it. In that case count the stored text bytes and
// label this as a lower bound, excluding indexes, row headers and free space.
type DatabaseUsage struct {
	Total     int64 `json:"total"`
	Activity  int64 `json:"activity"`
	Rooms     int64 `json:"rooms"`
	Notes     int64 `json:"notes"`
	Other     int64 `json:"other"`
	Estimated bool  `json:"estimated"`
}

func Usage(ctx context.Context, path string) (DatabaseUsage, error) {
	var u DatabaseUsage
	db, err := OpenReadOnly(path)
	if err != nil {
		return u, err
	}
	defer db.Close()
	err = db.QueryRowContext(ctx, "SELECT page_count * page_size FROM pragma_page_count,pragma_page_size").Scan(&u.Total)
	if err != nil {
		return u, err
	}
	err = db.QueryRowContext(ctx, `
 WITH sizes AS (
  SELECT tbl_name AS tab,sum(pgsize) AS bytes FROM dbstat d JOIN sqlite_schema s ON s.name=d.name GROUP BY tbl_name
 )
 SELECT coalesce(sum(bytes) FILTER(WHERE tab='activity'),0),
 coalesce(sum(bytes) FILTER(WHERE tab='rooms' OR tab GLOB 'room_*' OR tab='tool_approvals'),0),
 coalesce(sum(bytes) FILTER(WHERE tab='notes' OR tab GLOB 'notes_*' OR tab='note_links' OR tab='images'),0)
 FROM sizes`).Scan(&u.Activity, &u.Rooms, &u.Notes)
	if err != nil {
		// SQLite builds without dbstat can still measure the main stored
		// content. The remainder includes indexes, row overhead and free space.
		u.Estimated = true
		for _, part := range []struct {
			table, columns string
			dest           *int64
		}{
			{"activity", "octet_length(input)+octet_length(output)+octet_length(error)+octet_length(summary)+octet_length(at)+octet_length(kind)+octet_length(actor)+octet_length(session)+octet_length(tool)+octet_length(server)+octet_length(target)+octet_length(folder)", &u.Activity},
			{"room_messages", "octet_length(body)", &u.Rooms},
			{"room_turn_log", "octet_length(text)", &u.Rooms},
			{"rooms", "octet_length(title)+octet_length(task)", &u.Rooms},
			{"notes", "octet_length(title)+octet_length(body)+octet_length(tags)", &u.Notes},
			{"images", "octet_length(data)", &u.Notes},
		} {
			var present bool
			if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=?)", part.table).Scan(&present); err != nil {
				return u, err
			}
			if !present {
				continue
			}
			var n int64
			if err := db.QueryRowContext(ctx, "SELECT coalesce(sum("+part.columns+"),0) FROM "+part.table).Scan(&n); err != nil {
				return u, err
			}
			*part.dest += n
		}
	}
	u.Other = max(0, u.Total-u.Activity-u.Rooms-u.Notes)
	return u, nil
}

// Backup uses SQLite's online backup API (the same operation as .backup),
// so the copy includes WAL pages. Use a private, unique file and publish
// its final name only when the entire backup has finished.
func Backup(ctx context.Context, c *sql.Conn, path string) (string, error) {
	dir := filepath.Join(filepath.Dir(path), "backups")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "hub-"+time.Now().UTC().Format("20060102-150405")+"-*.partial")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if err = f.Close(); err != nil {
		return "", err
	}
	err = c.Raw(func(driver any) error {
		src, ok := driver.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("SQLite backup unavailable")
		}
		b, err := src.NewBackup(f.Name())
		if err != nil {
			return err
		}
		for more := true; more && err == nil; {
			if err = ctx.Err(); err != nil {
				break
			}
			more, err = b.Step(1024)
		}
		return errors.Join(err, b.Finish())
	})
	if err != nil {
		return "", fmt.Errorf("database backup failed: %w", err)
	}
	name := f.Name()[:len(f.Name())-len(".partial")] + ".db"
	if err = os.Rename(f.Name(), name); err != nil {
		return "", err
	}
	return name, nil
}

func Compact(ctx context.Context, db *sql.DB, path string) (string, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	file, err := Backup(ctx, conn, path)
	if err != nil {
		return "", err
	}
	_, err = conn.ExecContext(ctx, "VACUUM")
	return file, err
}
