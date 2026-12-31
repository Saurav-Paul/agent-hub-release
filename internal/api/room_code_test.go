package api

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestRoomCode(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	app := filepath.Join(home, "app")
	other := filepath.Join(home, "other")
	for _, dir := range []string{app, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(app, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, h, _ := roomServer(t)
	r, err := s.Create(t.Context(), "manager", "Review", "Plan", app)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/rooms/" + r.ID
	q := func(folder, file string) string {
		return "?folder=" + url.QueryEscape(folder) + "&path=" + url.QueryEscape(file)
	}
	for _, test := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", path + "/folders", "", 200},
		{"GET", path + "/code/tree" + q(app, ""), "", 200},
		{"GET", path + "/code/file" + q(app, "a.txt"), "", 200},
		{"GET", path + "/code/changes" + q(app, ""), "", 200},
		{"GET", path + "/code/file" + q(app, "../other/x"), "", 400},
		{"GET", path + "/code/file" + q(app, "missing.txt"), "", 404},
		{"GET", path + "/code/tree" + q(other, ""), "", 400},
		{"GET", path + "/code/tree" + q("/etc", ""), "", 400},
		{"POST", path + "/folders", `{"path":"/etc"}`, 400},
		{"POST", path + "/folders", `{"path":"` + other + `"}`, 200},
		{"GET", path + "/code/tree" + q(other, ""), "", 200},
		{"DELETE", path + "/folders?path=" + url.QueryEscape(other), "", 200},
		{"DELETE", path + "/folders?path=" + url.QueryEscape(other), "", 404},
		{"GET", "/api/rooms/missing/folders", "", 404},
	} {
		if code, out := do(t, h, test.method, test.path, test.body); code != test.want {
			t.Fatalf("%s %s: %d, %v", test.method, test.path, code, out)
		}
	}
	if code, out := do(t, h, "GET", path+"/code/file"+q(app, "a.txt"), ""); code != 200 || out["content"] != "hello\n" {
		t.Fatalf("file: %d %v", code, out)
	}
}
