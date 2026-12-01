package db

import "testing"

func TestSQLiteSheetRoundTrip(t *testing.T) {
	store := newTestSQLiteStore(t) // helper from document_type_sqlite_test.go
	// FK requires the pad row to exist first.
	if err := store.CreatePad("p1", dbmodelPadDB("p1", "sheet")); err != nil {
		t.Fatalf("CreatePad: %v", err)
	}
	if err := store.SaveDocSnapshot("p1", 5, `{"sheets":[{"id":"s1"}]}`); err != nil {
		t.Fatalf("SaveDocSnapshot: %v", err)
	}
	got, err := store.GetDocSnapshot("p1")
	if err != nil {
		t.Fatalf("GetSheet: %v", err)
	}
	if got.Head != 5 || got.Snapshot != `{"sheets":[{"id":"s1"}]}` {
		t.Fatalf("unexpected: %+v", got)
	}
	// upsert
	if err := store.SaveDocSnapshot("p1", 6, "{}"); err != nil {
		t.Fatalf("SaveDocSnapshot upsert: %v", err)
	}
	got2, _ := store.GetDocSnapshot("p1")
	if got2.Head != 6 {
		t.Fatalf("upsert head not updated: %+v", got2)
	}

	for r := 1; r <= 3; r++ {
		if err := store.SaveDocOp("p1", r, `{"type":"setCell"}`, nil, int64(r*10)); err != nil {
			t.Fatalf("SaveDocOp: %v", err)
		}
	}
	ops, err := store.GetDocOps("p1", 1, 2)
	if err != nil {
		t.Fatalf("GetDocOps: %v", err)
	}
	if len(*ops) != 2 {
		t.Fatalf("expected 2 ops, got %d", len(*ops))
	}
}

func TestSQLiteSheetCascadeOnPadDelete(t *testing.T) {
	store := newTestSQLiteStore(t)
	if err := store.CreatePad("p2", dbmodelPadDB("p2", "sheet")); err != nil {
		t.Fatalf("CreatePad: %v", err)
	}
	_ = store.SaveDocSnapshot("p2", 1, "{}")
	if err := store.RemovePad("p2"); err != nil {
		t.Fatalf("RemovePad: %v", err)
	}
	ex, _ := store.DoesDocExist("p2")
	if ex == nil || *ex {
		t.Fatal("sheet should be cascade-deleted with its pad")
	}
}

func TestSQLiteResetSheetKeepsTheBase(t *testing.T) {
	store := newTestSQLiteStore(t)
	if err := store.CreatePad("p1", dbmodelPadDB("p1", "sheet")); err != nil {
		t.Fatalf("CreatePad: %v", err)
	}
	if err := store.SaveDocOp("p1", 1, `{"type":"setCell"}`, nil, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.ResetDoc("p1", `{"sheets":[{"id":"x"}]}`); err != nil {
		t.Fatalf("ResetDoc: %v", err)
	}
	ops, err := store.GetDocOps("p1", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(*ops) != 1 || (*ops)[0].Rev != 0 || (*ops)[0].Op != `{"sheets":[{"id":"x"}]}` || (*ops)[0].Timestamp == 0 {
		t.Fatalf("base not kept at rev 0: %+v", *ops)
	}
	v, err := store.GetDocVersion("p1")
	if err != nil {
		t.Fatal(err)
	}
	if v.Latest() != 0 || v.Epoch != 1 {
		t.Fatalf("version after reset: %+v", v)
	}
	// The next op is rev 1, and a second reset replaces the base.
	if err := store.SaveDocOp("p1", 1, `{"type":"setCell"}`, nil, 2); err != nil {
		t.Fatal(err)
	}
	if err := store.ResetDoc("p1", `{"sheets":[]}`); err != nil {
		t.Fatal(err)
	}
	ops, _ = store.GetDocOps("p1", 0, 10)
	if len(*ops) != 1 || (*ops)[0].Op != `{"sheets":[]}` {
		t.Fatalf("after second reset: %+v", *ops)
	}
	_ = store.SaveDocOp("p1", 1, `{"type":"setCell"}`, strPtr("a.1"), 7)
	info, err := store.GetDocOpInfo("p1", 1, 10)
	if err != nil || len(*info) != 1 || (*info)[0].Op != "" || (*info)[0].Timestamp != 7 || *(*info)[0].AuthorId != "a.1" {
		t.Fatalf("GetDocOpInfo = %+v, %v", info, err)
	}
}

func strPtr(s string) *string { return &s }
