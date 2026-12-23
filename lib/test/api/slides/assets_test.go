package slides

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ether/etherpad-go/lib/api/slidesio"
	"github.com/ether/etherpad-go/lib/test/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeckAssets(t *testing.T) {
	testDb := testutils.NewTestDBHandler(t)
	testDb.AddTests(testutils.TestRunConfig{Name: "assets", Test: testDeckAssets})
	testDb.StartTestDBHandler()
}

func testDeckAssets(t *testing.T, ds testutils.TestDataStore) {
	store := ds.ToInitStore()
	slidesio.Init(store)
	for _, id := range []string{"talk", "other"} {
		_, err := ds.PadManager.GetTypedPad(id, "slides", nil)
		require.NoError(t, err)
	}
	text := "just text"
	_, err := ds.PadManager.GetPad("notes", &text, nil)
	require.NoError(t, err)
	readOnly := store.SecurityManager.ReadOnlyManager.GetReadOnlyId("talk")

	do := func(method, path string, body []byte, header ...string) (*http.Response, []byte) {
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "image/png")
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		res, err := store.C.Test(req)
		require.NoError(t, err)
		b, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return res, b
	}
	var pic bytes.Buffer
	require.NoError(t, png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 30, 20))))

	res, body := do("POST", "/d/talk/assets", pic.Bytes())
	require.Equal(t, 200, res.StatusCode, string(body))
	var answer struct {
		Hash          string
		Width, Height int
	}
	require.NoError(t, json.Unmarshal(body, &answer))
	assert.Len(t, answer.Hash, 64)
	assert.Equal(t, []int{30, 20}, []int{answer.Width, answer.Height})

	for _, id := range []string{"talk", readOnly} {
		res, body = do("GET", "/d/"+id+"/assets/"+answer.Hash, nil)
		require.Equal(t, 200, res.StatusCode)
		assert.Equal(t, pic.Bytes(), body)
		assert.Equal(t, "image/png", res.Header.Get("Content-Type"))
		assert.Equal(t, "nosniff", res.Header.Get("X-Content-Type-Options"))
		assert.Contains(t, res.Header.Get("Content-Security-Policy"), "sandbox")
		assert.Contains(t, res.Header.Get("Cache-Control"), "private")
	}

	for name, c := range map[string]struct {
		path   string
		body   []byte
		header []string
		want   int
	}{
		"a page in an image's clothes": {"/d/talk/assets", []byte("<svg onload=alert(1)>"), nil, 415},
		"too large":                    {"/d/talk/assets", make([]byte, 4_000_001), nil, 413},
		"through a read-only link":     {"/d/" + readOnly + "/assets", pic.Bytes(), nil, 403},
		"from another site":            {"/d/talk/assets", pic.Bytes(), []string{"Sec-Fetch-Site", "cross-site"}, 403},
		"into a text pad":              {"/d/notes/assets", pic.Bytes(), nil, 404},
		"into nothing":                 {"/d/nobody/assets", pic.Bytes(), nil, 404},
	} {
		res, _ = do("POST", c.path, c.body, c.header...)
		assert.Equal(t, c.want, res.StatusCode, name)
	}
	res, _ = do("GET", "/d/other/assets/"+answer.Hash, nil)
	assert.Equal(t, 404, res.StatusCode, "an image is only shown in its own presentation")
}
