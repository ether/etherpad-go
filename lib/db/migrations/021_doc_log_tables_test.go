package migrations

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

// A database with sheets in the old tables keeps them under the new names,
// with the cascade from the pad still in place.
func TestMigration021KeepsTheData(t *testing.T) {
	db, err := sql.Open("sqlite", "file:m021?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	for _, m := range GetMigrations() {
		if m.Version >= 21 {
			continue
		}
		if err := m.Up(db, DialectSQLite); err != nil {
			t.Fatalf("migration %d: %v", m.Version, err)
		}
	}
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO pad (id) VALUES ('s1')`)
	mustExec(`INSERT INTO sheet (id, head, snapshot) VALUES ('s1', 1, '{"a":1}')`)
	mustExec(`INSERT INTO sheet_op (id, rev, op) VALUES ('s1', 1, '{"type":"x"}')`)

	if err := migration021DocLogTables().Up(db, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	var snap, op string
	if err := db.QueryRow(`SELECT snapshot FROM doc_snapshot WHERE id = 's1'`).Scan(&snap); err != nil || snap != `{"a":1}` {
		t.Fatalf("doc_snapshot: %q %v", snap, err)
	}
	if err := db.QueryRow(`SELECT op FROM doc_op WHERE id = 's1' AND rev = 1`).Scan(&op); err != nil || op != `{"type":"x"}` {
		t.Fatalf("doc_op: %q %v", op, err)
	}
	if _, err := db.Exec(`SELECT 1 FROM sheet`); err == nil {
		t.Fatal("old table still there")
	}
	// Deleting the pad still removes its document.
	mustExec(`DELETE FROM pad WHERE id = 's1'`)
	var n int
	if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM doc_snapshot) + (SELECT COUNT(*) FROM doc_op)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("cascade: %d rows left, %v", n, err)
	}
}

// Interrupted after the first rename (no version recorded), or after both:
// running the migration again finishes the job instead of failing.
func TestMigration021CanRunAgain(t *testing.T) {
	db, err := sql.Open("sqlite", "file:m021b?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, m := range GetMigrations() {
		if m.Version < 21 {
			if err := m.Up(db, DialectSQLite); err != nil {
				t.Fatalf("migration %d: %v", m.Version, err)
			}
		}
	}
	if _, err := db.Exec(`ALTER TABLE sheet RENAME TO doc_snapshot`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := migration021DocLogTables().Up(db, DialectSQLite); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	for _, table := range []string{"doc_snapshot", "doc_op"} {
		ok, err := tableExists(db, DialectSQLite, table)
		if err != nil || !ok {
			t.Fatalf("%s missing: %v", table, err)
		}
	}
	for _, table := range []string{"sheet", "sheet_op"} {
		if ok, _ := tableExists(db, DialectSQLite, table); ok {
			t.Fatalf("%s still there", table)
		}
	}
}
