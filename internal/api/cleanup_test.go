package api

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/kb"
	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/storage"
)

func TestMonthlyCheck(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), kb.Schema, projects.Schema, rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := kb.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := kb.MigrateLinks(db); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: kb.New(db, nil), Projects: projects.New(db, nil), Rooms: rooms.New(db, nil)}
	if _, err := a.Projects.SaveProject(ctx, projects.Project{Name: "Example", Folders: []string{root}}, true, "manager"); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"Makefile": "ok:\n", "package.json": `{"scripts":{"build":"vite"}}`, "run.sh": "# --good\nexit 1"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	note, err := a.Store.Save(ctx, "example-guide", "Guide", "`src/missing.go` `make ok` `make gone` `npm run build` `npm run old` `./run.sh --good --bad=hidden`\n```sh\n./gone\n```\n`../bad/a.go` `outside/a.go` `https://example.com/a.go` `./run.sh`", nil, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.Save(ctx, "other", "Other", "`src/missing.go`", nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.Local)
	check := func(at time.Time, want ...string) {
		t.Helper()
		if err := a.checkNotes(ctx, at); err != nil {
			t.Fatal(err)
		}
		got, err := a.cleanup(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) == 0 && len(got.Notes) == 0 {
			return
		}
		if len(got.Notes) != 1 || got.Notes[0].Slug != note.Slug || !slices.Equal(got.Notes[0].Missing, want) {
			t.Fatalf("notes %+v want %v", got.Notes, want)
		}
	}
	// On upgrade a scan from the old checker must not keep reporting
	// placeholder references until the next month.
	if err := a.Projects.SaveFindings(ctx, now.Format("2006-01"), []projects.NoteFinding{{Slug: note.Slug, Version: note.Version, Missing: []string{"ROOT/old.go"}}}); err != nil {
		t.Fatal(err)
	}
	check(now, "src/missing.go", "make gone", "npm run old", "./run.sh --bad", "./gone")
	if _, err := a.Store.Save(ctx, note.Slug, note.Title, "`./another.sh`", nil, nil, note.Version); err != nil {
		t.Fatal(err)
	}
	check(now.AddDate(0, 0, 1))
	check(now.AddDate(0, 1, 0), "./another.sh")
}

func TestScopedReferences(t *testing.T) {
	root := t.TempDir()
	boards := []projects.Project{{Slug: "app", Folders: []string{root}}, {Slug: "ui", Folders: []string{root}}}
	n := &kb.Note{Title: "App UI", Body: "`src/old.go` `" + root + "/gone.sh`"}
	if got := missingReferences(n, boards); !slices.Equal(got, []string{"src/old.go", "./gone.sh"}) {
		t.Fatal(got)
	}
	boards[1].Folders = []string{t.TempDir()}
	if got := missingReferences(n, boards); !slices.Equal(got, []string{"./gone.sh"}) {
		t.Fatal(got)
	}
}

func TestPlaceholderReferences(t *testing.T) {
	boards := []projects.Project{{Slug: "app", Folders: []string{t.TempDir()}}}
	paths := []string{
		"agent-hub-backups/hub-YYYY-MM-DD.db.gz", "ROOT/agent-hub.log",
		"ROOT/bin/agent-hub.new", "DATA/vault.key", "./HOME/bin/run",
		"src/BASE_DIR/app.go", "logs/backup-YYYYMMDD.gz", "logs/MM-DD.log",
		"scripts/<tool>.sh", "scripts/{tool}.sh", "$VAR/foo.go", "src/.../app.go",
		"src/README.md", "logs/hub-2026-12-18.db.gz", "./scripts/run.sh",
	}
	note := &kb.Note{Title: "App", Body: "`" + strings.Join(paths, "` `") + "`"}
	if got := missingReferences(note, boards); !slices.Equal(got, paths[len(paths)-3:]) {
		t.Fatalf("reported %q", got)
	}
}
