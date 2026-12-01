package migrations

import (
	"database/sql"
	"fmt"
)

// migration021DocLogTables renames the sheet tables to neutral names: they
// hold any op-log document - sheets and presentations - as a snapshot
// (doc_snapshot) plus the log of its ops (doc_op), keyed by pad id. Columns,
// keys and cascades stay as they are.
//
// It can run again after an interruption: each table is only renamed while
// it still has its old name (on Postgres and SQLite the renames also run in
// one transaction).
func migration021DocLogTables() Migration {
	return Migration{
		Version:     21,
		Description: "Rename sheet/sheet_op to doc_snapshot/doc_op",
		Up: func(db *sql.DB, dialect Dialect) error {
			renames := [][2]string{{"sheet", "doc_snapshot"}, {"sheet_op", "doc_op"}}
			if dialect == DialectMySQL {
				// RENAME TABLE is atomic, and foreign keys move with the
				// tables; rename what still has its old name.
				var parts string
				for _, r := range renames {
					old, err := tableExists(db, dialect, r[0])
					if err != nil {
						return err
					}
					if old {
						if parts != "" {
							parts += ", "
						}
						parts += fmt.Sprintf("`%s` TO `%s`", r[0], r[1])
					}
				}
				if parts == "" {
					return nil
				}
				_, err := db.Exec("RENAME TABLE " + parts)
				return err
			}

			tx, err := db.Begin()
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback() }()
			for _, r := range renames {
				old, err := tableExists(tx, dialect, r[0])
				if err != nil {
					return err
				}
				if !old {
					continue
				}
				if _, err := tx.Exec(fmt.Sprintf(`ALTER TABLE %s RENAME TO %s`, r[0], r[1])); err != nil {
					return err
				}
				if dialect == DialectPostgres {
					if _, err := tx.Exec(fmt.Sprintf(`ALTER INDEX IF EXISTS %s_pkey RENAME TO %s_pkey`, r[0], r[1])); err != nil {
						return err
					}
				}
			}
			return tx.Commit()
		},
	}
}

type querier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// tableExists reports whether table exists in the current database/schema.
func tableExists(q querier, dialect Dialect, table string) (bool, error) {
	var query string
	switch dialect {
	case DialectMySQL:
		query = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?`
	case DialectPostgres:
		query = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1`
	default:
		query = `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`
	}
	var n int
	if err := q.QueryRow(query, table).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}
