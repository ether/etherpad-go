// Package slidesdoc keeps the live presentation documents: it orders each
// deck's ops, stores them and brings cached decks up to the stored state.
//
// It works like lib/sheetdoc and uses the same storage: a deck is a pad of
// document type "slides", and its snapshot and op log live in doc_snapshot
// and doc_op, keyed by the pad id (a pad is only ever one document type).
package slidesdoc

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ether/etherpad-go/lib/db"
	"github.com/ether/etherpad-go/lib/slides"
)

type entry struct {
	mu    sync.Mutex
	doc   *slides.Document
	epoch int
}

// Manager owns the in-memory decks and serializes the ops of each.
//
// Several instances may share the database. The stored ops are the
// authoritative history; a cached deck is a copy brought up to the stored
// state before every use. A deck is only ever changed by ops (an import
// too), never replaced, so the op log is never cut while another instance
// writes to it. An op counts once it is stored: if its revision is
// taken, another instance was first, and the op is rebased onto the newer
// state and stored again.
type Manager struct {
	store db.DataStore
	mu    sync.Mutex
	docs  map[string]*entry
}

func NewManager(store db.DataStore) *Manager {
	return &Manager{store: store, docs: map[string]*entry{}}
}

// StoredOp is a stored op with its revision and author.
type StoredOp struct {
	Rev    int
	Op     slides.Op
	Author string
}

const maxSubmitRetries = 5

// ErrStore wraps failures of the database, as opposed to an op that does not
// fit the deck: the op may be fine, and resending it can succeed.
var ErrStore = errors.New("deck store")

func storeErr(err error) error {
	if err == nil || errors.Is(err, ErrStore) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrStore, err)
}

func (m *Manager) entry(padId string) *entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.docs[padId]
	if !ok {
		e = &entry{}
		m.docs[padId] = e
	}
	return e
}

// withDoc runs fn on the deck at the stored state, holding its lock. A deck
// that was never stored starts as a new deck.
func (m *Manager) withDoc(padId string, fn func(e *entry) error) error {
	e := m.entry(padId)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := m.sync(padId, e); err != nil {
		e.doc = nil
		return storeErr(err)
	}
	return fn(e)
}

// sync brings e up to the stored state. The caller holds e.mu.
func (m *Manager) sync(padId string, e *entry) error {
	v, err := m.store.GetDocVersion(padId)
	if err != nil {
		return err
	}
	if e.doc != nil && v.Exists && v.Epoch == e.epoch {
		head := e.doc.Head()
		switch latest := v.Latest(); {
		case latest == head:
			return nil
		case latest > head:
			if err := m.applyStored(padId, e.doc, head+1, latest); err == nil {
				return nil
			}
		}
	}
	e.doc = nil

	if !v.Exists {
		snap, err := json.Marshal(slides.NewDeck())
		if err != nil {
			return err
		}
		if err := m.store.SaveDocSnapshot(padId, 0, string(snap)); err != nil {
			return err
		}
		// The base the history starts from; another instance creating the
		// deck at the same moment stores the same one.
		_ = m.store.SaveDocOp(padId, 0, string(snap), nil, time.Now().UnixMilli())
		if v, err = m.store.GetDocVersion(padId); err != nil {
			return err
		}
	}
	doc, err := m.loadStored(padId, v)
	if err != nil {
		return err
	}
	e.doc, e.epoch = doc, v.Epoch
	return nil
}

// loadStored builds the document from the stored snapshot and ops.
func (m *Manager) loadStored(padId string, v *db.DocVersion) (*slides.Document, error) {
	sd, err := m.store.GetDocSnapshot(padId)
	if err != nil {
		return nil, err
	}
	var deck slides.Deck
	if err := json.Unmarshal([]byte(sd.Snapshot), &deck); err != nil {
		return nil, fmt.Errorf("deck %s: snapshot: %w", padId, err)
	}
	log, err := m.storedOps(padId, 1, sd.Head)
	if err != nil {
		return nil, err
	}
	if len(log) != sd.Head {
		return nil, fmt.Errorf("deck %s: snapshot at %d but %d ops stored", padId, sd.Head, len(log))
	}
	ops := make([]slides.Op, len(log))
	for i, o := range log {
		ops[i] = o.Op
	}
	doc := slides.NewDocumentAt(&deck, ops)
	if latest := max(v.Latest(), doc.Head()); latest > doc.Head() {
		if err := m.applyStored(padId, doc, doc.Head()+1, latest); err != nil {
			return nil, err
		}
	}
	return doc, nil
}

func (m *Manager) storedOps(padId string, from, to int) ([]StoredOp, error) {
	from = max(from, 1) // rev 0 is the base snapshot, not an op
	if to < from {
		return nil, nil
	}
	opsDB, err := m.store.GetDocOps(padId, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]StoredOp, 0, len(*opsDB))
	for _, o := range *opsDB {
		var op slides.Op
		if err := json.Unmarshal([]byte(o.Op), &op); err != nil {
			return nil, fmt.Errorf("deck %s op %d: %w", padId, o.Rev, err)
		}
		so := StoredOp{Rev: o.Rev, Op: op}
		if o.AuthorId != nil {
			so.Author = *o.AuthorId
		}
		out = append(out, so)
	}
	return out, nil
}

// applyStored applies the stored ops from..to. They are rebased already, so
// each applies at the head it was stored for.
func (m *Manager) applyStored(padId string, doc *slides.Document, from, to int) error {
	ops, err := m.storedOps(padId, from, to)
	if err != nil {
		return err
	}
	if len(ops) != to-from+1 {
		return fmt.Errorf("deck %s: expected ops %d..%d, got %d", padId, from, to, len(ops))
	}
	for _, o := range ops {
		if o.Rev != doc.Head()+1 {
			return fmt.Errorf("deck %s: op %d missing", padId, doc.Head()+1)
		}
		op := o.Op
		op.BaseRev = doc.Head()
		if _, err := doc.Submit(op); err != nil {
			return fmt.Errorf("deck %s: applying stored op %d: %w", padId, o.Rev, err)
		}
	}
	return nil
}

// SubmitOnce rebases, applies and stores one op. An op whose cid is logged
// after its base revision already (resent after a reconnect) is not applied
// again; duplicate reports that, and rebased and rev are the stored op.
func (m *Manager) SubmitOnce(padId string, op slides.Op, authorId *string, tsMillis int64) (rebased slides.Op, rev int, duplicate bool, err error) {
	for attempt := 0; ; attempt++ {
		rebased, rev, duplicate, err = m.submitOnce(padId, op, authorId, tsMillis)
		if errors.Is(err, db.ErrConflict) && attempt < maxSubmitRetries {
			continue // another instance stored this revision first
		}
		return rebased, rev, duplicate, err
	}
}

func (m *Manager) submitOnce(padId string, op slides.Op, authorId *string, tsMillis int64) (rebased slides.Op, rev int, duplicate bool, err error) {
	err = m.withDoc(padId, func(e *entry) error {
		newRev, dup, err := e.doc.SubmitOnce(op)
		if err != nil {
			// A refused op leaves the document as it was (Document
			// restores the pool; Apply checks before it changes).
			return err
		}
		if dup {
			rebased, rev, duplicate = e.doc.Log()[newRev-1], newRev, true
			return nil
		}
		applied := e.doc.Log()[newRev-1]
		opBytes, err := json.Marshal(applied)
		if err == nil {
			// Storing the op is the commit point.
			err = m.store.SaveDocOp(padId, newRev, string(opBytes), authorId, tsMillis)
		}
		if err != nil {
			// The cached deck holds an op that is not stored: forget it,
			// the next access loads the stored state.
			e.doc = nil
			return storeErr(err)
		}
		m.saveSnapshot(padId, e)
		rebased, rev = applied, newRev
		return nil
	})
	return rebased, rev, duplicate, err
}

// saveSnapshot stores the deck. The snapshot is a cache of the ops; if
// writing it fails, the next load applies the ops after it.
func (m *Manager) saveSnapshot(padId string, e *entry) {
	if b, err := json.Marshal(e.doc.Deck()); err == nil {
		_ = m.store.SaveDocSnapshot(padId, e.doc.Head(), string(b))
	}
}

// Snapshot returns a copy of the current deck and its head (the state a
// joining client starts from).
func (m *Manager) Snapshot(padId string) (deck *slides.Deck, head int, err error) {
	err = m.withDoc(padId, func(e *entry) error {
		deck, head = e.doc.Deck().Clone(), e.doc.Head()
		return nil
	})
	return deck, head, err
}

// State returns the stored epoch and head.
func (m *Manager) State(padId string) (epoch, head int, err error) {
	err = m.withDoc(padId, func(e *entry) error {
		epoch, head = e.epoch, e.doc.Head()
		return nil
	})
	return epoch, head, err
}

// StoredOps returns the stored ops from..to with their authors.
func (m *Manager) StoredOps(padId string, from, to int) ([]StoredOp, error) {
	ops, err := m.storedOps(padId, from, to)
	if err != nil {
		return nil, err
	}
	if len(ops) != max(0, to-from+1) {
		return nil, fmt.Errorf("deck %s: expected ops %d..%d, got %d", padId, from, to, len(ops))
	}
	return ops, nil
}

// OpsSince returns the ops applied after sinceRev (for a reconnect).
func (m *Manager) OpsSince(padId string, sinceRev int) (out []slides.Op, err error) {
	err = m.withDoc(padId, func(e *entry) error {
		log := e.doc.Log()
		sinceRev = min(max(sinceRev, 0), len(log))
		out = append([]slides.Op(nil), log[sinceRev:]...)
		return nil
	})
	return out, err
}

// Copy returns a copy of the document that can be tried out: ops submitted
// to it are not stored.
func (m *Manager) Copy(padId string) (doc *slides.Document, err error) {
	err = m.withDoc(padId, func(e *entry) error {
		doc = slides.NewDocumentAt(e.doc.Deck().Clone(), e.doc.Log())
		return nil
	})
	return doc, err
}

// ErrNoRevision: the deck never had the revision asked for.
var ErrNoRevision = errors.New("deck has no such revision")

// At returns the deck as it was at a revision, and when that was saved. The
// two together name a state: a deck that was deleted and made anew has the
// same revisions, but saved at other times.
func (m *Manager) At(padId string, rev int) (deck *slides.Deck, savedMillis int64, err error) {
	var log []slides.Op
	err = m.withDoc(padId, func(e *entry) error {
		if rev < 0 || rev > e.doc.Head() {
			return ErrNoRevision
		}
		if rev == e.doc.Head() {
			deck = e.doc.Deck().Clone()
		}
		log = e.doc.Log()[:rev:rev] // stored ops never change
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	if savedMillis, err = m.savedAt(padId, rev); err != nil || deck != nil {
		return deck, savedMillis, err
	}
	// Replaying takes a while, and nobody waits for it.
	base, err := m.store.GetDocOps(padId, 0, 0)
	if err != nil {
		return nil, 0, storeErr(err)
	}
	if len(*base) != 1 {
		return nil, 0, ErrNoRevision
	}
	deck = &slides.Deck{}
	if err := json.Unmarshal([]byte((*base)[0].Op), deck); err != nil {
		return nil, 0, fmt.Errorf("deck %s: base: %w", padId, err)
	}
	for _, op := range log {
		// As logged: rebased, for exactly this state.
		if err := deck.Apply(op); err != nil {
			return nil, 0, fmt.Errorf("deck %s: replaying: %w", padId, err)
		}
	}
	return deck, savedMillis, nil
}

func (m *Manager) savedAt(padId string, rev int) (int64, error) {
	ops, err := m.store.GetDocOps(padId, rev, rev)
	if err != nil {
		return 0, storeErr(err)
	}
	if len(*ops) != 1 {
		return 0, ErrNoRevision
	}
	return (*ops)[0].Timestamp, nil
}

// Revision is one stored change.
type Revision struct {
	Rev       int    `json:"rev"`
	Timestamp int64  `json:"timestamp"`
	Author    string `json:"author,omitempty"`
}

// History lists the stored changes up to the head, oldest first. Revision 0
// is what they start from.
func (m *Manager) History(padId string) (revs []Revision, head int, err error) {
	if _, head, err = m.State(padId); err != nil {
		return nil, 0, err
	}
	rows, err := m.store.GetDocOpInfo(padId, 1, head)
	if err != nil {
		return nil, 0, storeErr(err)
	}
	revs = make([]Revision, 0, len(*rows))
	for _, r := range *rows {
		rev := Revision{Rev: r.Rev, Timestamp: r.Timestamp}
		if r.AuthorId != nil {
			rev.Author = *r.AuthorId
		}
		revs = append(revs, rev)
	}
	return revs, head, nil
}
