package kb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ImagesSchema holds the images pasted into notes and room messages. They
// live in the database with everything else, so the backup keeps them.
const ImagesSchema = `
CREATE TABLE IF NOT EXISTS images (
	id         TEXT PRIMARY KEY,  -- hash of the bytes plus the extension, so a second paste is the same image
	type       TEXT NOT NULL,     -- image/png, image/jpeg, image/gif or image/webp
	data       BLOB NOT NULL,
	created_at TEXT NOT NULL
);
`

// MaxImage is the largest image agent-hub keeps.
const MaxImage = 10 << 20

// ImagePath is where the web app and agents fetch an image by id.
const ImagePath = "/api/images/"

var (
	ErrImageInUse = errors.New("image is still in use")
	ErrNoImage    = errors.New("image not found")
	ErrBadImage   = errors.New("not a usable image")
	// Only raster types: an SVG can carry script.
	imageTypes = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp"}
)

// Image is one stored image.
type Image struct {
	ID   string
	Type string
	Data []byte
}

// SaveImage keeps an image and returns its id. The type comes from the
// bytes, not from what the sender claims.
func (s *Store) SaveImage(ctx context.Context, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%w: it is empty", ErrBadImage)
	}
	if len(data) > MaxImage {
		return "", fmt.Errorf("%w: it is %d MB; the limit is %d MB", ErrBadImage, len(data)>>20, MaxImage>>20)
	}
	typ := http.DetectContentType(data)
	ext, ok := imageTypes[typ]
	if !ok {
		return "", fmt.Errorf("%w: only PNG, JPEG, GIF and WebP images can be pasted, not %s", ErrBadImage, typ)
	}
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:16]) + "." + ext
	// A repeated paste into an unsent draft needs a fresh grace period too.
	_, err := s.db.ExecContext(ctx, `INSERT INTO images (id, type, data, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET created_at = excluded.created_at`,
		id, typ, data, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return "", err
	}
	return id, nil
}

// Manual deletion and cleanup protect links in stored Markdown, including
// archived rooms, pending drafts, and the library's past versions. Filter
// once so a cleanup pass only rescans bodies containing an image URL.
const imageRefs = `WITH refs(body) AS MATERIALIZED (
    SELECT body FROM notes WHERE instr(body, ?1)
    UNION ALL SELECT body FROM room_messages WHERE instr(body, ?1)
    UNION ALL SELECT task FROM rooms WHERE instr(task, ?1)
    UNION ALL SELECT body FROM room_summaries WHERE instr(body, ?1)
    UNION ALL SELECT purpose FROM room_templates WHERE instr(purpose, ?1)
    UNION ALL SELECT task FROM room_templates WHERE instr(task, ?1)
    UNION ALL SELECT note FROM room_tasks WHERE instr(note, ?1)
    UNION ALL SELECT body FROM captures WHERE instr(body, ?1)
    UNION ALL SELECT body FROM memories WHERE instr(body, ?1)
    UNION ALL SELECT body FROM library WHERE instr(body, ?1)
    UNION ALL SELECT body FROM library_versions WHERE instr(body, ?1)
    UNION ALL SELECT body FROM library_proposals WHERE instr(body, ?1)
    UNION ALL SELECT edits FROM library_proposals WHERE instr(edits, ?1)
    UNION ALL SELECT content FROM library_files WHERE instr(content, ?1)
)`
const imageUsed = `EXISTS (SELECT 1 FROM refs WHERE instr(body, ?1 || images.id))`

func (s *Store) ImageUsed(ctx context.Context, id string) (bool, error) {
	var used bool
	err := s.db.QueryRowContext(ctx, imageRefs+` SELECT `+imageUsed+` FROM images WHERE id = ?2`, ImagePath, id).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNoImage
	}
	return used, err
}

// DeleteImage checks again in the DELETE itself. A link added after the
// usage check must protect the file even if the user already confirmed.
func (s *Store) DeleteImage(ctx context.Context, id string) error {
	var deleted string
	err := s.db.QueryRowContext(ctx, imageRefs+` DELETE FROM images WHERE id = ?2 AND NOT `+imageUsed+` RETURNING id`, ImagePath, id).Scan(&deleted)
	if errors.Is(err, sql.ErrNoRows) {
		var exists bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM images WHERE id = ?)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNoImage
		}
		return ErrImageInUse
	}
	return err
}

// PruneImages gives drafts a day after the last paste.
func (s *Store) PruneImages(ctx context.Context) (int64, error) {
	cutoff := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, imageRefs+` DELETE FROM images WHERE created_at < ?2 AND NOT `+imageUsed, ImagePath, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Image reads one image. ref is its id, or a link to it as notes and
// messages carry it (/api/images/<id> or a full URL).
func (s *Store) Image(ctx context.Context, ref string) (*Image, error) {
	id := ImageID(ref)
	img := Image{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT type, data FROM images WHERE id = ?`, id).Scan(&img.Type, &img.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNoImage, id)
	}
	if err != nil {
		return nil, err
	}
	return &img, nil
}

// ImageID is the id in an image link, or ref itself when it is an id.
func ImageID(ref string) string {
	ref = strings.TrimSpace(ref)
	if i := strings.Index(ref, ImagePath); i >= 0 {
		ref = ref[i+len(ImagePath):]
	}
	if i := strings.IndexAny(ref, "?#)"); i >= 0 {
		ref = ref[:i]
	}
	return ref
}
