package migrations

import "database/sql"

// migration021DocLogTables renames the sheet tables to neutral names: they
// hold any op-log document - sheets and presentations - as a snapshot
// (doc_snapshot) plus the log of its ops (doc_op), keyed by pad id. Columns,
// keys and cascades stay as they are.
func migration021DocLogTables() Migration {
	return Migration{
		Version:     21,
		Description: "Rename sheet/sheet_op to doc_snapshot/doc_op",
		Up: func(db *sql.DB, dialect Dialect) error {
			var stmts []string
			switch dialect {
			case DialectMySQL:
				// One statement, so the tables are never seen half renamed;
				// foreign keys move with the tables.
				stmts = []string{"RENAME TABLE `sheet` TO `doc_snapshot`, `sheet_op` TO `doc_op`"}
			case DialectPostgres:
				stmts = []string{
					`ALTER TABLE sheet RENAME TO doc_snapshot`,
					`ALTER TABLE sheet_op RENAME TO doc_op`,
					`ALTER INDEX IF EXISTS sheet_pkey RENAME TO doc_snapshot_pkey`,
					`ALTER INDEX IF EXISTS sheet_op_pkey RENAME TO doc_op_pkey`,
				}
			default: // SQLite rewrites references to renamed tables itself.
				stmts = []string{
					`ALTER TABLE sheet RENAME TO doc_snapshot`,
					`ALTER TABLE sheet_op RENAME TO doc_op`,
				}
			}
			for _, q := range stmts {
				if _, err := db.Exec(q); err != nil {
					return err
				}
			}
			return nil
		},
	}
}
