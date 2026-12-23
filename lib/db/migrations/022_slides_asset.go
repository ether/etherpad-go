package migrations

import "database/sql"

// migration022SlidesAsset adds the images of presentations. They belong to
// one pad and go with it; within it each is stored once, by its SHA-256.
func migration022SlidesAsset() Migration {
	return Migration{
		Version:     22,
		Description: "Images of presentations",
		Up: func(db *sql.DB, dialect Dialect) error {
			id, hash, data, suffix := "TEXT", "TEXT", "BLOB", ""
			switch dialect {
			case DialectMySQL:
				// The collation of pad.id, which the foreign key needs.
				id, hash, data, suffix = "VARCHAR(255)", "VARCHAR(64)", "LONGBLOB", " CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
			case DialectPostgres:
				data = "BYTEA"
			}
			_, err := db.Exec(`CREATE TABLE IF NOT EXISTS slides_asset (
				id ` + id + ` NOT NULL,
				hash ` + hash + ` NOT NULL,
				mime VARCHAR(64) NOT NULL,
				size BIGINT NOT NULL,
				data ` + data + ` NOT NULL,
				created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
				PRIMARY KEY (id, hash),
				FOREIGN KEY (id) REFERENCES pad(id) ON DELETE CASCADE
			)` + suffix)
			return err
		},
	}
}
