package api

import "testing"

func TestParseTicket(t *testing.T) {
	md := "# [PRO-10287] OY: alembic env.py misses 10 ORM modules\n\n- **Project:** PRO\n- **Status:** done\n- **Priority:** low\n- **Assignee:** claude\n- **Labels:** oy\n- **Branch:** feature/pro-10287-x\n- **Created:** 2026-12-18 00:58 | **Updated:** 2026-12-18 01:42 (UTC)\n\n## Description\n\n# [PRO-1] not the heading\n- **Status:** wrong\n"
	got := parseTicket(md)
	want := Ticket{Key: "PRO-10287", Title: "OY: alembic env.py misses 10 ORM modules", Status: "done", Priority: "low", Assignee: "claude", Branch: "feature/pro-10287-x"}
	if got != want {
		t.Fatalf("markdown: %+v", got)
	}
	if j := parseTicket(`{"key":"PRO-2","title":"T","status":"todo"}`); j.Key != "PRO-2" || j.Status != "todo" {
		t.Fatalf("json: %+v", j)
	}
	if e := parseTicket("# [PRO-4] T\n- **Assignee:** \n- **Branch:** test\n"); e.Assignee != "" || e.Branch != "test" {
		t.Fatalf("an empty field took the next line: %+v", e)
	}
	if e := parseTicket("Missing issue\n## Description\n# [PRO-123] Not an issue"); e.Key != "" {
		t.Fatalf("a heading in the description read as a ticket: %+v", e)
	}
	if e := parseTicket("Issue not found: PRO-3"); e.Key != "" {
		t.Fatalf("an error read as a ticket: %+v", e)
	}
}
