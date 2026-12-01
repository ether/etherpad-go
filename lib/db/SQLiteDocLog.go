package db

import (
	"database/sql"
	"errors"
	"fmt"

	sq "github.com/Masterminds/squirrel"
	"github.com/ether/etherpad-go/lib/models/db"
)

func (d SQLiteDB) SaveDocSnapshot(padId string, head int, snapshot string) error {
	q, args, err := sq.Insert("doc_snapshot").
		Columns("id", "head", "snapshot").
		Values(padId, head, snapshot).
		Suffix(`ON CONFLICT(id) DO UPDATE SET
			head = excluded.head,
			snapshot = excluded.snapshot,
			updated_at = CURRENT_TIMESTAMP`).
		ToSql()
	if err != nil {
		return err
	}
	_, err = d.sqlDB.Exec(q, args...)
	return err
}

func (d SQLiteDB) GetDocSnapshot(padId string) (*db.DocSnapshotDB, error) {
	q, args, err := sq.Select("id", "head", "snapshot", "created_at", "updated_at").
		From("doc_snapshot").Where(sq.Eq{"id": padId}).ToSql()
	if err != nil {
		return nil, err
	}
	var s db.DocSnapshotDB
	err = d.sqlDB.QueryRow(q, args...).Scan(&s.ID, &s.Head, &s.Snapshot, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New(DocDoesNotExistError)
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (d SQLiteDB) DoesDocExist(padId string) (*bool, error) {
	q, args, err := sq.Select("1").From("doc_snapshot").Where(sq.Eq{"id": padId}).Limit(1).ToSql()
	if err != nil {
		return nil, err
	}
	var x int
	err = d.sqlDB.QueryRow(q, args...).Scan(&x)
	if errors.Is(err, sql.ErrNoRows) {
		f := false
		return &f, nil
	}
	if err != nil {
		return nil, err
	}
	tr := true
	return &tr, nil
}

func (d SQLiteDB) RemoveDoc(padId string) error {
	q, args, err := sq.Delete("doc_snapshot").Where(sq.Eq{"id": padId}).ToSql()
	if err != nil {
		return err
	}
	_, err = d.sqlDB.Exec(q, args...)
	return err
}

func (d SQLiteDB) SaveDocOp(padId string, rev int, op string, authorId *string, timestamp int64) error {
	q, args, err := sq.Insert("doc_op").
		Columns("id", "rev", "op", "author_id", "timestamp").
		Values(padId, rev, op, authorId, timestamp).
		Suffix("ON CONFLICT(id, rev) DO NOTHING").
		ToSql()
	if err != nil {
		return err
	}
	return execExpectingInsert(d.sqlDB, q, args...)
}

func (d SQLiteDB) GetDocVersion(padId string) (*DocVersion, error) {
	v := &DocVersion{Exists: true}
	err := d.sqlDB.QueryRow(
		`SELECT head, epoch, COALESCE((SELECT MAX(rev) FROM doc_op WHERE id = ?), 0) FROM doc_snapshot WHERE id = ?`,
		padId, padId).Scan(&v.Head, &v.Epoch, &v.OpHead)
	if errors.Is(err, sql.ErrNoRows) {
		return &DocVersion{}, nil
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (d SQLiteDB) ResetDoc(padId string, snapshot string) error {
	return resetDocTx(d.sqlDB, padId, snapshot,
		`INSERT INTO doc_snapshot (id, head, snapshot, epoch) VALUES (?, 0, ?, 1)
		 ON CONFLICT(id) DO UPDATE SET head = 0, snapshot = excluded.snapshot, epoch = epoch + 1`)
}

func (d SQLiteDB) RemoveDocOps(padId string) error {
	q, args, err := sq.Delete("doc_op").Where(sq.Eq{"id": padId}).ToSql()
	if err != nil {
		return err
	}
	_, err = d.sqlDB.Exec(q, args...)
	return err
}

func (d SQLiteDB) GetDocOps(padId string, startRev int, endRev int) (*[]db.DocOpDB, error) {
	q, args, err := sq.Select("id", "rev", "op", "author_id", "timestamp").
		From("doc_op").
		Where(sq.Eq{"id": padId}).
		Where(sq.GtOrEq{"rev": startRev}).
		Where(sq.LtOrEq{"rev": endRev}).
		OrderBy("rev ASC").
		ToSql()
	if err != nil {
		return nil, err
	}
	rows, err := d.sqlDB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]db.DocOpDB, 0)
	for rows.Next() {
		var o db.DocOpDB
		if err := rows.Scan(&o.PadId, &o.Rev, &o.Op, &o.AuthorId, &o.Timestamp); err != nil {
			return nil, fmt.Errorf("scan doc_op: %w", err)
		}
		out = append(out, o)
	}
	return &out, rows.Err()
}

func (d SQLiteDB) GetDocOpInfo(padId string, startRev int, endRev int) (*[]db.DocOpDB, error) {
	rows, err := d.sqlDB.Query(
		`SELECT id, rev, author_id, timestamp FROM doc_op WHERE id = ? AND rev >= ? AND rev <= ? ORDER BY rev ASC`,
		padId, startRev, endRev)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]db.DocOpDB, 0)
	for rows.Next() {
		var o db.DocOpDB
		if err := rows.Scan(&o.PadId, &o.Rev, &o.AuthorId, &o.Timestamp); err != nil {
			return nil, fmt.Errorf("scan doc_op: %w", err)
		}
		out = append(out, o)
	}
	return &out, rows.Err()
}
