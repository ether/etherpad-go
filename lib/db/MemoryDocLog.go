package db

import (
	"errors"
	"time"

	"github.com/ether/etherpad-go/lib/models/db"
)

func (m *MemoryDataStore) SaveDocSnapshot(padId string, head int, snapshot string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	created := now
	if existing, ok := m.docSnapshots[padId]; ok {
		created = existing.CreatedAt
	}
	m.docSnapshots[padId] = db.DocSnapshotDB{ID: padId, Head: head, Snapshot: snapshot, CreatedAt: created, UpdatedAt: &now}
	return nil
}

func (m *MemoryDataStore) GetDocSnapshot(padId string) (*db.DocSnapshotDB, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.docSnapshots[padId]
	if !ok {
		return nil, errors.New(DocDoesNotExistError)
	}
	return &s, nil
}

func (m *MemoryDataStore) DoesDocExist(padId string) (*bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.docSnapshots[padId]
	return &ok, nil
}

func (m *MemoryDataStore) RemoveDoc(padId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.docSnapshots, padId)
	delete(m.docOps, padId)
	delete(m.docEpoch, padId)
	return nil
}

func (m *MemoryDataStore) GetDocVersion(padId string) (*DocVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.docSnapshots[padId]
	if !ok {
		return &DocVersion{}, nil
	}
	v := &DocVersion{Exists: true, Head: s.Head, Epoch: m.docEpoch[padId]}
	for rev := range m.docOps[padId] {
		v.OpHead = max(v.OpHead, rev)
	}
	return v, nil
}

func (m *MemoryDataStore) ResetDoc(padId string, snapshot string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	created := now
	if existing, ok := m.docSnapshots[padId]; ok {
		created = existing.CreatedAt
	}
	m.docOps[padId] = map[int]db.DocOpDB{0: {PadId: padId, Rev: 0, Op: snapshot, Timestamp: now.UnixMilli()}}
	m.docSnapshots[padId] = db.DocSnapshotDB{ID: padId, Head: 0, Snapshot: snapshot, CreatedAt: created, UpdatedAt: &now}
	if m.docEpoch == nil {
		m.docEpoch = map[string]int{}
	}
	m.docEpoch[padId]++
	return nil
}

func (m *MemoryDataStore) SaveDocOp(padId string, rev int, op string, authorId *string, timestamp int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.docOps[padId] == nil {
		m.docOps[padId] = make(map[int]db.DocOpDB)
	}
	if _, exists := m.docOps[padId][rev]; exists {
		return ErrConflict // write-once
	}
	m.docOps[padId][rev] = db.DocOpDB{PadId: padId, Rev: rev, Op: op, AuthorId: copyStringPtr(authorId), Timestamp: timestamp}
	return nil
}

func (m *MemoryDataStore) RemoveDocOps(padId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.docOps, padId)
	return nil
}

func (m *MemoryDataStore) GetDocOps(padId string, startRev int, endRev int) (*[]db.DocOpDB, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]db.DocOpDB, 0)
	for r := startRev; r <= endRev; r++ {
		if op, ok := m.docOps[padId][r]; ok {
			out = append(out, op)
		}
	}
	return &out, nil
}

func (m *MemoryDataStore) GetDocOpInfo(padId string, startRev int, endRev int) (*[]db.DocOpDB, error) {
	ops, err := m.GetDocOps(padId, startRev, endRev)
	if err != nil {
		return nil, err
	}
	for i := range *ops {
		(*ops)[i].Op = ""
	}
	return ops, nil
}
