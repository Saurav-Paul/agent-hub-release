package api

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/kb"
	"agent-hub/internal/library"
	"agent-hub/internal/memory"
	"agent-hub/internal/rooms"
	"agent-hub/internal/sessions"
	"agent-hub/internal/storage"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPastedImageIsKeptAndServed(t *testing.T) {
	h, _ := newServer(t)
	data := pngBytes(t)
	body := `{"data":"` + base64.StdEncoding.EncodeToString(data) + `"}`
	code, out := do(t, h, "POST", "/api/images", body)
	url, _ := out["url"].(string)
	if code != 200 || !strings.HasPrefix(url, "/api/images/") || !strings.HasSuffix(url, ".png") {
		t.Fatalf("upload: %d %v", code, out)
	}
	// The same image pasted again is the same link.
	if _, again := do(t, h, "POST", "/api/images", body); again["url"] != url {
		t.Fatalf("second paste %v, first %s", again["url"], url)
	}

	req := httptest.NewRequest("GET", url, nil)
	req.Host = addr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	got, _ := io.ReadAll(rec.Body)
	if rec.Code != 200 || !bytes.Equal(got, data) || rec.Header().Get("Content-Type") != "image/png" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("get: %d %s %v", rec.Code, rec.Header().Get("Content-Type"), rec.Header())
	}
	if code, _ := do(t, h, "GET", "/api/images/0000.png", ""); code != 404 {
		t.Fatalf("missing image: %d", code)
	}
}

func TestOnlyRasterImagesCanBePasted(t *testing.T) {
	h, _ := newServer(t)
	for name, data := range map[string]string{
		"svg":   `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"html":  `<html><script>alert(1)</script></html>`,
		"empty": ``,
	} {
		body := `{"data":"` + base64.StdEncoding.EncodeToString([]byte(data)) + `"}`
		if code, out := do(t, h, "POST", "/api/images", body); code != 400 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	// Another web page cannot upload: writes must be JSON.
	if code, _ := do(t, h, "POST", "/api/images", "x", "Content-Type", "text/plain"); code != 415 {
		t.Fatalf("form upload: %d", code)
	}
}

func TestDeleteImageRechecksLinks(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), kb.Schema, kb.ImagesSchema, rooms.Schema, sessions.Schema, memory.Schema, library.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := kb.Migrate(db); err != nil {
		t.Fatal(err)
	}
	store := kb.New(db, nil)
	mux := http.NewServeMux()
	(&API{Store: store}).registerImages(mux)
	h := fromHere(Guard(addr, mux))
	ctx := t.Context()
	id, err := store.SaveImage(ctx, pngBytes(t))
	if err != nil {
		t.Fatal(err)
	}
	url := kb.ImagePath + id
	if code, out := do(t, h, "GET", url+"/usage", ""); code != 200 || out["used"] != false {
		t.Fatalf("orphan: %d %v", code, out)
	}
	// A reference appears between showing the button and confirming.
	if _, err := store.Save(ctx, "saved", "Saved", "![pic]("+url+")", nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	if code, out := do(t, h, "DELETE", url, ""); code != 409 {
		t.Fatalf("in use: %d %v", code, out)
	}
	if code, out := do(t, h, "GET", url+"/usage", ""); code != 200 || out["used"] != true {
		t.Fatalf("linked: %d %v", code, out)
	}
	if _, err := store.Save(ctx, "saved", "Saved", "unlinked", nil, nil, 1); err != nil {
		t.Fatal(err)
	}
	if code, out := do(t, h, "DELETE", url, ""); code != 204 {
		t.Fatalf("unused: %d %v", code, out)
	}
	for _, method := range []string{"GET", "DELETE"} {
		if code, _ := do(t, h, method, url, ""); code != 404 {
			t.Errorf("%s image: %d", method, code)
		}
	}
	if code, _ := do(t, h, "GET", url+"/usage", ""); code != 404 {
		t.Errorf("usage after delete: %d", code)
	}
}
