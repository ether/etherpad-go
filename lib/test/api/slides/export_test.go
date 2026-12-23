package slides

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/ether/etherpad-go/lib/api/slidesio"
	"github.com/ether/etherpad-go/lib/test/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeckExport(t *testing.T) {
	testDb := testutils.NewTestDBHandler(t)
	testDb.AddTests(testutils.TestRunConfig{Name: "export", Test: testDeckExport})
	testDb.StartTestDBHandler()
}

func testDeckExport(t *testing.T, ds testutils.TestDataStore) {
	store := ds.ToInitStore()
	slidesio.Init(store)
	_, err := ds.PadManager.GetTypedPad("talk", "slides", nil)
	require.NoError(t, err)
	text := "just text"
	_, err = ds.PadManager.GetPad("notes", &text, nil)
	require.NoError(t, err)
	readOnly := store.SecurityManager.ReadOnlyManager.GetReadOnlyId("talk")

	get := func(id string) (int, string, []byte) {
		res, err := store.C.Test(httptest.NewRequest("GET", "/d/"+id+"/export.pptx", nil))
		require.NoError(t, err)
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return res.StatusCode, res.Header.Get("Content-Disposition"), body
	}

	status, name, body := get("talk")
	assert.Equal(t, 200, status)
	assert.Equal(t, `attachment; filename="talk.pptx"`, name)
	assert.Equal(t, "PK", string(body[:2]))

	status, name, _ = get(readOnly)
	assert.Equal(t, 200, status)
	assert.NotContains(t, name, "talk", "a read-only link does not give the pad away")

	status, _, _ = get("r.0123456789abcdef0123456789abcdef")
	assert.Equal(t, 403, status, "a read-only link to nothing")

	status, _, _ = get("notes")
	assert.Equal(t, 404, status, "a text pad is no presentation")
	p, err := ds.PadManager.GetPad("notes", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "text", string(p.DocumentType))

	status, _, _ = get("nobody")
	assert.Equal(t, 404, status)
	exists, err := ds.PadManager.DoesPadExist("nobody")
	require.NoError(t, err)
	assert.False(t, *exists, "reading creates nothing")
}
