package slides

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/ether/etherpad-go/lib/api/slidesio"
	"github.com/ether/etherpad-go/lib/changeset"
	deck "github.com/ether/etherpad-go/lib/slides"
	"github.com/ether/etherpad-go/lib/test/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeckHistory(t *testing.T) {
	testDb := testutils.NewTestDBHandler(t)
	testDb.AddTests(testutils.TestRunConfig{Name: "history", Test: testDeckHistory})
	testDb.StartTestDBHandler()
}

func testDeckHistory(t *testing.T, ds testutils.TestDataStore) {
	store := ds.ToInitStore()
	slidesio.Init(store)
	_, err := store.PadManager.GetTypedPad("talk", "slides", nil)
	require.NoError(t, err)
	manager := store.Handler.SlidesManager()
	who := "a.someone"
	submit := func(op deck.Op) {
		t.Helper()
		_, op.BaseRev, err = manager.State("talk")
		require.NoError(t, err)
		_, _, _, err = manager.SubmitOnce("talk", op, &who, int64(1000*(op.BaseRev+1)))
		require.NoError(t, err)
	}
	call := func(method, path string, want int, into any) {
		t.Helper()
		res, err := store.C.Test(httptest.NewRequest(method, "/d/talk/history"+path, nil))
		require.NoError(t, err)
		body, _ := io.ReadAll(res.Body)
		require.Equal(t, want, res.StatusCode, string(body))
		if into != nil {
			require.NoError(t, json.Unmarshal(body, into))
		}
	}
	now := func() string {
		d, _, err := manager.Snapshot("talk")
		require.NoError(t, err)
		b, err := json.Marshal(d.Slides)
		require.NoError(t, err)
		return string(b)
	}

	cs, err := changeset.MakeSplice("\n", 0, 0, "One", nil, nil)
	require.NoError(t, err)
	submit(deck.Op{Type: deck.OpText, Slide: "s1", Element: "title", Changeset: cs})
	submit(deck.Op{Type: deck.OpAddSlide, Slide: "s2", Index: 1, SlideData: deck.NewSlide("s2", "title-content", 1920, 1080)})
	then := now()
	submit(deck.Op{Type: deck.OpDeleteSlide, Slide: "s2"})
	cs, err = changeset.MakeSplice("One\n", 0, 3, "Two", nil, nil)
	require.NoError(t, err)
	submit(deck.Op{Type: deck.OpText, Slide: "s1", Element: "title", Changeset: cs})
	later := now()

	var h struct {
		Head      int
		Revisions []struct {
			Rev       int
			Timestamp int64
			Author    string
		}
		Authors map[string]any
	}
	call("GET", "", 200, &h)
	assert.Equal(t, 4, h.Head)
	require.Len(t, h.Revisions, 4)
	assert.Equal(t, int64(2000), h.Revisions[1].Timestamp)
	assert.Equal(t, who, h.Revisions[1].Author)
	assert.Contains(t, h.Authors, who)

	var at struct {
		Rev  int
		Deck struct{ Slides json.RawMessage }
	}
	call("GET", "/2", 200, &at)
	assert.JSONEq(t, then, string(at.Deck.Slides))
	call("GET", "/0", 200, nil)
	call("GET", "/5", 404, nil)
	call("GET", "/x", 400, nil)

	var done struct{ Changes, Head int }
	call("POST", "/2/restore", 200, &done)
	assert.Equal(t, 2, done.Changes)
	d, head, err := manager.Snapshot("talk")
	require.NoError(t, err)
	assert.Equal(t, head, done.Head)
	require.Len(t, d.Slides, 2)
	title, _ := d.Slides[0].ElementByID("title")
	assert.Equal(t, "One\n", title.Text.Text)
	call("POST", "/2/restore", 200, &done)
	assert.Zero(t, done.Changes, "nothing left to do")

	// The version before the restore is still there.
	call("GET", "/4", 200, &at)
	assert.JSONEq(t, later, string(at.Deck.Slides))
	call("POST", "/4/restore", 200, &done)
	d, _, err = manager.Snapshot("talk")
	require.NoError(t, err)
	assert.Len(t, d.Slides, 1)

	call("POST", "/"+strconv.Itoa(99)+"/restore", 404, nil)
	ro := store.SecurityManager.ReadOnlyManager.GetReadOnlyId("talk")
	res, err := store.C.Test(httptest.NewRequest("POST", "/d/"+ro+"/history/2/restore", nil))
	require.NoError(t, err)
	assert.Equal(t, 403, res.StatusCode)
}
