package db

import (
	"context"
	"database/sql"
	"errors"

	"github.com/ether/etherpad-go/lib/models/db"
	"github.com/jackc/pgx/v5"
)

// SlidesAssetMethods persist the images of presentations. They belong to a
// pad and are removed with it.
type SlidesAssetMethods interface {
	// SaveSlidesAsset stores an image; one the pad has already is left as
	// it is (the hash names its bytes).
	SaveSlidesAsset(padId string, asset db.SlidesAssetDB) error
	// GetSlidesAsset returns an image of the pad, nil if it has none by
	// that hash.
	GetSlidesAsset(padId, hash string) (*db.SlidesAssetDB, error)
	// SlidesAssetMime is the type of an image of the pad, "" if it has none
	// by that hash. The image itself is not read.
	SlidesAssetMime(padId, hash string) (string, error)
	// SlidesAssetsSize is how many bytes the pad's images take.
	SlidesAssetsSize(padId string) (int64, error)
}

func saveSlidesAsset(d *sql.DB, query, padId string, a db.SlidesAssetDB) error {
	_, err := d.Exec(query, padId, a.Hash, a.Mime, len(a.Data), a.Data)
	return err
}

func getSlidesAsset(d *sql.DB, padId, hash string) (*db.SlidesAssetDB, error) {
	a := db.SlidesAssetDB{Hash: hash}
	err := d.QueryRow(`SELECT mime, data FROM slides_asset WHERE id = ? AND hash = ?`, padId, hash).Scan(&a.Mime, &a.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func slidesAssetMime(d *sql.DB, padId, hash string) (mime string, err error) {
	err = d.QueryRow(`SELECT mime FROM slides_asset WHERE id = ? AND hash = ?`, padId, hash).Scan(&mime)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return mime, err
}

func slidesAssetsSize(d *sql.DB, padId string) (n int64, err error) {
	err = d.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM slides_asset WHERE id = ?`, padId).Scan(&n)
	return n, err
}

func (d SQLiteDB) SaveSlidesAsset(padId string, a db.SlidesAssetDB) error {
	return saveSlidesAsset(d.sqlDB, `INSERT INTO slides_asset (id, hash, mime, size, data) VALUES (?, ?, ?, ?, ?) ON CONFLICT (id, hash) DO NOTHING`, padId, a)
}

func (d SQLiteDB) GetSlidesAsset(padId, hash string) (*db.SlidesAssetDB, error) {
	return getSlidesAsset(d.sqlDB, padId, hash)
}

func (d SQLiteDB) SlidesAssetMime(padId, hash string) (string, error) {
	return slidesAssetMime(d.sqlDB, padId, hash)
}

func (d SQLiteDB) SlidesAssetsSize(padId string) (int64, error) {
	return slidesAssetsSize(d.sqlDB, padId)
}

func (d MysqlDB) SaveSlidesAsset(padId string, a db.SlidesAssetDB) error {
	// Not INSERT IGNORE, which would hide a missing pad.
	return saveSlidesAsset(d.sqlDB, `INSERT INTO slides_asset (id, hash, mime, size, data) VALUES (?, ?, ?, ?, ?) ON DUPLICATE KEY UPDATE hash = hash`, padId, a)
}

func (d MysqlDB) GetSlidesAsset(padId, hash string) (*db.SlidesAssetDB, error) {
	return getSlidesAsset(d.sqlDB, padId, hash)
}

func (d MysqlDB) SlidesAssetMime(padId, hash string) (string, error) {
	return slidesAssetMime(d.sqlDB, padId, hash)
}

func (d MysqlDB) SlidesAssetsSize(padId string) (int64, error) {
	return slidesAssetsSize(d.sqlDB, padId)
}

func (d PostgresDB) SaveSlidesAsset(padId string, a db.SlidesAssetDB) error {
	_, err := d.pool.Exec(context.Background(),
		`INSERT INTO slides_asset (id, hash, mime, size, data) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (id, hash) DO NOTHING`,
		padId, a.Hash, a.Mime, len(a.Data), a.Data)
	return err
}

func (d PostgresDB) GetSlidesAsset(padId, hash string) (*db.SlidesAssetDB, error) {
	a := db.SlidesAssetDB{Hash: hash}
	err := d.pool.QueryRow(context.Background(),
		`SELECT mime, data FROM slides_asset WHERE id = $1 AND hash = $2`, padId, hash).Scan(&a.Mime, &a.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (d PostgresDB) SlidesAssetMime(padId, hash string) (mime string, err error) {
	err = d.pool.QueryRow(context.Background(),
		`SELECT mime FROM slides_asset WHERE id = $1 AND hash = $2`, padId, hash).Scan(&mime)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return mime, err
}

func (d PostgresDB) SlidesAssetsSize(padId string) (n int64, err error) {
	err = d.pool.QueryRow(context.Background(),
		`SELECT COALESCE(SUM(size), 0)::BIGINT FROM slides_asset WHERE id = $1`, padId).Scan(&n)
	return n, err
}

func (m *MemoryDataStore) SaveSlidesAsset(padId string, a db.SlidesAssetDB) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.padStore[padId]; !ok {
		return errors.New(PadDoesNotExistError)
	}
	if m.slidesAssets[padId] == nil {
		m.slidesAssets[padId] = map[string]db.SlidesAssetDB{}
	}
	if _, ok := m.slidesAssets[padId][a.Hash]; !ok {
		m.slidesAssets[padId][a.Hash] = a
	}
	return nil
}

func (m *MemoryDataStore) GetSlidesAsset(padId, hash string) (*db.SlidesAssetDB, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.slidesAssets[padId][hash]
	if !ok {
		return nil, nil
	}
	return &a, nil
}

func (m *MemoryDataStore) SlidesAssetMime(padId, hash string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.slidesAssets[padId][hash].Mime, nil
}

func (m *MemoryDataStore) SlidesAssetsSize(padId string) (n int64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.slidesAssets[padId] {
		n += int64(len(a.Data))
	}
	return n, nil
}
