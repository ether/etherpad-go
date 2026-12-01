package db

import "time"

// DocSnapshotDB is the stored snapshot of an op-log document (a sheet or a
// deck), keyed by pad id. Snapshot is the document as JSON (a
// sheet.WorkbookSnapshot, a slides.Deck).
type DocSnapshotDB struct {
	ID        string
	Head      int
	Snapshot  string
	CreatedAt time.Time
	UpdatedAt *time.Time
}

// DocOpDB is one stored op of an op-log document.
type DocOpDB struct {
	PadId     string
	Rev       int
	Op        string
	AuthorId  *string
	Timestamp int64
}
