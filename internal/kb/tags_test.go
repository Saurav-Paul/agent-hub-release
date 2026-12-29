package kb

import (
	"context"
	"testing"
)

func TestUpdateWithoutTagsKeepsThem(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	n, err := s.Save(ctx, "paid-tenant-reminded", "Paid tenant still reminded", "first", []string{"case", "rental"}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	n, err = s.Save(ctx, n.Slug, n.Title, "seen again", nil, nil, n.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Tags) != 2 || n.Tags[0] != "case" {
		t.Fatalf("tags dropped: %v", n.Tags)
	}
	n, err = s.Save(ctx, n.Slug, n.Title, "cleared", []string{}, nil, n.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Tags) != 0 {
		t.Fatalf("an empty list should clear tags: %v", n.Tags)
	}
}
