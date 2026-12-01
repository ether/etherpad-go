package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/ether/etherpad-go/lib/models/db"
)

func (d MysqlDB) SaveDocSnapshot(padId string, head int, snapshot string) error {
	q, args, err := mysql.Insert("doc_snapshot").
		Columns("id", "head", "snapshot").
		Values(padId, head, snapshot).
		Suffix("ON DUPLICATE KEY UPDATE head = VALUES(head), snapshot = VALUES(snapshot)").
		ToSql()
	if err != nil {
		return err
	}
	_, err = d.sqlDB.Exec(q, args...)
	return err
}

func (d MysqlDB) GetDocSnapshot(padId string) (*db.DocSnapshotDB, error) {
	q, args, err := mysql.Select("id", "head", "snapshot", "created_at", "updated_at").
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

func (d MysqlDB) DoesDocExist(padId string) (*bool, error) {
	q, args, err := mysql.Select("1").From("doc_snapshot").Where(sq.Eq{"id": padId}).Limit(1).ToSql()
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

func (d MysqlDB) RemoveDoc(padId string) error {
	q, args, err := mysql.Delete("doc_snapshot").Where(sq.Eq{"id": padId}).ToSql()
	if err != nil {
		return err
	}
	_, err = d.sqlDB.Exec(q, args...)
	return err
}

func (d MysqlDB) SaveDocOp(padId string, rev int, op string, authorId *string, timestamp int64) error {
	q, args, err := mysql.Insert("doc_op").
		Columns("id", "rev", "op", "author_id", "timestamp").
		Values(padId, rev, op, authorId, timestamp).
		ToSql()
	if err != nil {
		return err
	}
	if _, err = d.sqlDB.Exec(q, args...); isDuplicateKey(err) {
		return ErrConflict
	}
	return err
}

func (d MysqlDB) GetDocVersion(padId string) (*DocVersion, error) {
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

func (d MysqlDB) ResetDoc(padId string, snapshot string) error {
	return resetDocTx(d.sqlDB, padId, snapshot,
		`INSERT INTO doc_snapshot (id, head, snapshot, epoch) VALUES (?, 0, ?, 1)
		 ON DUPLICATE KEY UPDATE head = 0, snapshot = VALUES(snapshot), epoch = epoch + 1`)
}

// resetDocTx removes a document's ops and runs upsert (id, snapshot) in one
// transaction.
func resetDocTx(conn *sql.DB, padId, snapshot, upsert string) error {
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM doc_op WHERE id = ?`, padId); err != nil {
		return err
	}
	if _, err := tx.Exec(upsert, padId, snapshot); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO doc_op (id, rev, op, author_id, timestamp) VALUES (?, 0, ?, NULL, ?)`,
		padId, snapshot, time.Now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

func (d MysqlDB) RemoveDocOps(padId string) error {
	q, args, err := mysql.Delete("doc_op").Where(sq.Eq{"id": padId}).ToSql()
	if err != nil {
		return err
	}
	_, err = d.sqlDB.Exec(q, args...)
	return err
}

func (d MysqlDB) GetDocOps(padId string, startRev int, endRev int) (*[]db.DocOpDB, error) {
	q, args, err := mysql.Select("id", "rev", "op", "author_id", "timestamp").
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

func (d MysqlDB) GetDocOpInfo(padId string, startRev int, endRev int) (*[]db.DocOpDB, error) {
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
