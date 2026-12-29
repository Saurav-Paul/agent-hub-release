package kb

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"agent-hub/internal/storage"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "kb.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	return New(db, nil)
}

func TestLinksIgnoreCode(t *testing.T) {
	got := Links("See [[launchd-path]] and [[Bare PATH|the PATH note]].\n`[[not-this]]`\n```\n[[nor-this]]\n```\n[[launchd-path]] again")
	if want := []string{"launchd-path", "bare-path"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestBacklinksRelatedAndGraph(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	save := func(slug, title, body string, tags ...string) {
		t.Helper()
		if _, err := s.Save(ctx, slug, title, body, tags, nil, 0); err != nil {
			t.Fatal(err)
		}
	}
	save("launchd-path", "launchd services get a bare PATH", "Set PATH in the plist.", "macos", "launchd")
	save("bootout", "launchctl bootout is asynchronous", "Wait after bootout. See [[launchd-path]] and [[Launchd services get a bare PATH]] and [[not-written]].", "macos", "launchd")
	save("svg", "Render an SVG on macOS", "Use a browser.", "macos")
	save("unrelated", "Sourdough starter", "Flour and water.")

	l, err := s.Links(ctx, "launchd-path", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Backlinks) != 1 || l.Backlinks[0].Slug != "bootout" || l.Backlinks[0].Context == "" {
		t.Fatalf("backlinks %+v", l.Backlinks)
	}
	for _, r := range l.Related {
		if r.Slug == "bootout" || r.Slug == "launchd-path" || r.Slug == "unrelated" {
			t.Fatalf("related includes %s: %+v", r.Slug, l.Related)
		}
	}

	out, _ := s.Links(ctx, "bootout", 0)
	if len(out.Outgoing) != 2 || out.Outgoing[0].Slug != "launchd-path" || !out.Outgoing[1].Missing {
		t.Fatalf("outgoing %+v", out.Outgoing) // the title link resolves to the same note
	}

	g, err := s.Graph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 4 || len(g.Edges) != 1 || g.Edges[0] != (GraphEdge{"bootout", "launchd-path"}) || len(g.Missing) != 1 {
		t.Fatalf("graph %+v", g)
	}

	// Writing the missing note makes the link live.
	save("not-written", "Not written", "Now it is.")
	if g, _ = s.Graph(ctx); len(g.Edges) != 2 || len(g.Missing) != 0 {
		t.Fatalf("after writing: %+v", g)
	}
	// Deleting a note drops its outgoing links.
	n, _ := s.Get(ctx, "bootout")
	if err := s.Delete(ctx, "bootout", n.Version); err != nil {
		t.Fatal(err)
	}
	if g, _ = s.Graph(ctx); len(g.Edges) != 0 {
		t.Fatalf("after delete: %+v", g.Edges)
	}
}
