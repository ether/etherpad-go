package db

import (
	"testing"

	db2 "github.com/ether/etherpad-go/lib/models/db"
	"github.com/ether/etherpad-go/lib/test/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSlidesAssets(t *testing.T) {
	testDb := testutils.NewTestDBHandler(t)
	testDb.AddTests(testutils.TestRunConfig{Name: "assets", Test: testSlidesAssets})
	testDb.StartTestDBHandler()
}

func testSlidesAssets(t *testing.T, ds testutils.TestDataStore) {
	for _, id := range []string{"deckA", "deckB"} {
		_, err := ds.PadManager.GetTypedPad(id, "slides", nil)
		require.NoError(t, err)
	}
	data := []byte{0, 1, 0xff, 0xfe, 0, '\'', 0x80} // no text in any charset
	a := db2.SlidesAssetDB{Hash: "h1", Mime: "image/png", Data: data}
	require.NoError(t, ds.DS.SaveSlidesAsset("deckA", a))
	require.NoError(t, ds.DS.SaveSlidesAsset("deckA", a), "once more is fine")
	require.NoError(t, ds.DS.SaveSlidesAsset("deckA", db2.SlidesAssetDB{Hash: "h2", Mime: "image/gif", Data: []byte("abc")}))
	require.Error(t, ds.DS.SaveSlidesAsset("nobody", a), "images belong to a pad")

	got, err := ds.DS.GetSlidesAsset("deckA", "h1")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, a, *got)
	size, err := ds.DS.SlidesAssetsSize("deckA")
	require.NoError(t, err)
	assert.Equal(t, int64(len(data)+3), size)

	for _, c := range []struct {
		pad, hash string
		want      string
	}{{"deckA", "h1", "image/png"}, {"deckA", "h3", ""}, {"deckB", "h1", ""}} {
		mime, err := ds.DS.SlidesAssetMime(c.pad, c.hash)
		require.NoError(t, err)
		assert.Equal(t, c.want, mime, c.pad+" "+c.hash)
	}

	// Another pad does not have it.
	got, err = ds.DS.GetSlidesAsset("deckB", "h1")
	require.NoError(t, err)
	assert.Nil(t, got)
	size, err = ds.DS.SlidesAssetsSize("deckB")
	require.NoError(t, err)
	assert.Zero(t, size)

	require.NoError(t, ds.DS.RemovePad("deckA"))
	got, err = ds.DS.GetSlidesAsset("deckA", "h1")
	require.NoError(t, err)
	assert.Nil(t, got, "they go with the pad")
}
