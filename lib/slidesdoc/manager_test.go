package slidesdoc

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/db"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func typeOp(t *testing.T, text string, pos int, ins string, base int) slides.Op {
	t.Helper()
	cs, err := changeset.MakeSplice(text, pos, 0, ins, nil, nil)
	require.NoError(t, err)
	return slides.Op{Type: slides.OpText, BaseRev: base, Slide: "s1", Element: "title", Changeset: cs}
}

func titleText(t *testing.T, m *Manager, pad string) string {
	t.Helper()
	d, _, err := m.Snapshot(pad)
	require.NoError(t, err)
	e, _ := d.Slides[0].ElementByID("title")
	return e.Text.Text
}

func TestNewDeckAndSubmit(t *testing.T) {
	store := db.NewMemoryDataStore()
	m := NewManager(store)
	d, head, err := m.Snapshot("p")
	require.NoError(t, err)
	assert.Equal(t, 0, head)
	require.Len(t, d.Slides, 1)

	author := "a.1"
	_, rev, dup, err := m.SubmitOnce("p", typeOp(t, "\n", 0, "Hi", 0), &author, 1)
	require.NoError(t, err)
	assert.False(t, dup)
	assert.Equal(t, 1, rev)
	assert.Equal(t, "Hi\n", titleText(t, m, "p"))

	ops, err := m.StoredOps("p", 1, 1)
	require.NoError(t, err)
	assert.Equal(t, "a.1", ops[0].Author)

	// A fresh manager (a restart) loads the stored deck.
	m2 := NewManager(store)
	assert.Equal(t, "Hi\n", titleText(t, m2, "p"))
	_, head, err = m2.Snapshot("p")
	require.NoError(t, err)
	assert.Equal(t, 1, head)

	// A refused op changes nothing.
	_, _, _, err = m.SubmitOnce("p", typeOp(t, "wrong length\n", 0, "x", 1), &author, 2)
	assert.Error(t, err)
	assert.Equal(t, "Hi\n", titleText(t, m, "p"))
}

func TestResentOpIsStoredOnce(t *testing.T) {
	m := NewManager(db.NewMemoryDataStore())
	op := typeOp(t, "\n", 0, "A", 0)
	op.Cid = "c1"
	_, rev, _, err := m.SubmitOnce("p", op, nil, 1)
	require.NoError(t, err)
	_, again, dup, err := m.SubmitOnce("p", op, nil, 2)
	require.NoError(t, err)
	assert.True(t, dup)
	assert.Equal(t, rev, again)
	assert.Equal(t, "A\n", titleText(t, m, "p"))
}

// Two instances share the database and take ops for the same deck at the
// same time: every op is stored once, nothing typed is lost, and both end
// with the same deck.
func TestTwoInstancesOneDeck(t *testing.T) {
	store := db.NewMemoryDataStore()
	a, b := NewManager(store), NewManager(store)
	_, _, err := a.Snapshot("p") // create
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i, m := range []*Manager{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				// Always composed against revision 0: maximally stale.
				ch := string(rune('a' + i*20 + k))
				op := typeOp(t, "\n", 0, ch, 0)
				op.Cid = ch
				// Under this much contention an op can lose the race more
				// often than SubmitOnce retries; the client then resends it
				// (same cid), as it does without an acknowledgement.
				for {
					_, _, _, err := m.SubmitOnce("p", op, nil, int64(k))
					if !errors.Is(err, db.ErrConflict) {
						assert.NoError(t, err)
						break
					}
				}
			}
		}()
	}
	wg.Wait()

	ta, tb := titleText(t, a, "p"), titleText(t, b, "p")
	assert.Equal(t, ta, tb)
	assert.Equal(t, 41, len([]rune(ta)), ta)
	for i := 0; i < 40; i++ {
		assert.Contains(t, ta, string(rune('a'+i)))
	}
	_, head, err := a.State("p")
	require.NoError(t, err)
	assert.Equal(t, 40, head)
	// A third instance loading from scratch agrees.
	assert.Equal(t, ta, titleText(t, NewManager(store), "p"))
}

func TestCatchUpAndOpsSince(t *testing.T) {
	store := db.NewMemoryDataStore()
	a, b := NewManager(store), NewManager(store)
	text := "\n"
	for i := 0; i < 3; i++ {
		_, rev, _, err := a.SubmitOnce("p", typeOp(t, text, 0, fmt.Sprint(i), i), nil, 1)
		require.NoError(t, err)
		require.Equal(t, i+1, rev)
		text = fmt.Sprint(i) + text
	}
	// b catches up from the stored ops.
	ops, err := b.OpsSince("p", 1)
	require.NoError(t, err)
	assert.Len(t, ops, 2)
	assert.Equal(t, "210\n", titleText(t, b, "p"))
}

func TestSetDeckStartsANewEpoch(t *testing.T) {
	store := db.NewMemoryDataStore()
	a, b := NewManager(store), NewManager(store)
	_, _, _, err := a.SubmitOnce("p", typeOp(t, "\n", 0, "old", 0), nil, 1)
	require.NoError(t, err)
	assert.Equal(t, "old\n", titleText(t, b, "p"))

	d := slides.NewDeck()
	d.Title = "imported"
	require.NoError(t, a.SetDeck("p", d))
	got, head, err := b.Snapshot("p")
	require.NoError(t, err)
	assert.Equal(t, 0, head)
	assert.Equal(t, "imported", got.Title)
	assert.Equal(t, "\n", titleText(t, b, "p"))
}
