package slides

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ether/etherpad-go/lib/accounts"
	"github.com/ether/etherpad-go/lib/api/slidesio"
	"github.com/ether/etherpad-go/lib/changeset"
	deck "github.com/ether/etherpad-go/lib/slides"
	"github.com/ether/etherpad-go/lib/slidescli"
	"github.com/ether/etherpad-go/lib/test/testutils"
	"github.com/ether/etherpad-go/lib/tokens"
	"github.com/ether/etherpad-go/lib/utils"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeckFolder(t *testing.T) {
	testDb := testutils.NewTestDBHandler(t)
	testDb.AddTests(testutils.TestRunConfig{Name: "folder", Test: testDeckFolder})
	testDb.StartTestDBHandler()
}

// The whole way: a new presentation from a folder, changes on both sides,
// images, and what must be refused.
func testDeckFolder(t *testing.T, ds testutils.TestDataStore) {
	store := ds.ToInitStore()
	slidesio.Init(store)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = store.C.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = store.C.Shutdown() })
	page := "http://" + ln.Addr().String() + "/d/talk"
	manager := store.Handler.SlidesManager()

	dir := t.TempDir()
	run := func(want int, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		code := slidescli.Main(args, &out, &out, func(string) string { return "" })
		require.Equal(t, want, code, out.String())
		return out.String()
	}
	put := func(dir, name, text string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o644))
	}
	get := func(dir, name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		require.NoError(t, err)
		return string(b)
	}
	edit := func(dir, name, old, new string) {
		t.Helper()
		require.Contains(t, get(dir, name), old)
		put(dir, name, strings.Replace(get(dir, name), old, new, 1))
	}
	var pic bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 30, 20))
	img.Set(1, 1, color.White)
	require.NoError(t, png.Encode(&pic, img))

	// A folder written by hand becomes a presentation.
	mine := filepath.Join(dir, "mine")
	put(mine, "deck.yaml", "format: etherpad-slides/1\ntitle: Talk\nsize: [1920, 1080]\nslides: [intro, end]\n")
	put(mine, "slides/a.md", "---\nid: intro\nelements:\n  - {id: t, type: text, x: 0, y: 0, w: 900, h: 90, role: title}\n  - {id: logo, type: image, x: 5, y: 5, w: 30, h: 20, asset: logo.png}\n---\n<!-- t -->\n# Hello\n<!-- notes -->\nsmile\n")
	put(mine, "slides/b.md", "---\nid: end\nbackground: \"#000\"\n---\n")
	put(mine, "assets/logo.png", pic.String())
	put(mine, "README.md", "mine")
	edit(mine, "slides/a.md", "w: 900", "w: many")
	run(1, "push", mine, page)
	exists, err := store.PadManager.DoesPadExist("talk")
	require.NoError(t, err)
	assert.False(t, *exists, "a folder with a mistake makes no pad")
	edit(mine, "slides/a.md", "w: many", "w: 900")
	run(1, "push", mine) // where to?
	run(0, "push", mine, page)
	assert.Contains(t, get(mine, "slides/01-intro.md"), `asset: "logo.png"`, "the image keeps its name")
	assert.NoFileExists(t, filepath.Join(mine, "slides", "a.md"))
	assert.Equal(t, "mine", get(mine, "README.md"))
	assert.Contains(t, get(mine, "etherpad.yaml"), "url: "+page+"\n")

	// Someone else pulls it, too.
	yours := filepath.Join(dir, "yours")
	run(0, "pull", page, yours)
	entries, err := os.ReadDir(filepath.Join(yours, "assets"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, pic.String(), get(yours, "assets/"+entries[0].Name()))
	assert.Equal(t, strings.ReplaceAll(get(mine, "slides/01-intro.md"), `"logo.png"`, "X"),
		strings.ReplaceAll(strings.ReplaceAll(get(yours, "slides/01-intro.md"), `"`+entries[0].Name()+`"`, "X"), entries[0].Name(), "X"))
	assert.Contains(t, run(0, "push", yours), "0 changes")

	// Changes on both sides and in the browser come together.
	edit(mine, "slides/01-intro.md", "# Hello", "# Hello world")
	run(0, "push", mine)
	cs, err := changeset.MakeSplice("smile\n", 0, 0, "Do ", nil, nil)
	require.NoError(t, err)
	_, head, err := manager.State("talk")
	require.NoError(t, err)
	_, _, _, err = manager.SubmitOnce("talk", deck.Op{Type: deck.OpText, BaseRev: head, Slide: "intro", Changeset: cs}, nil, 1)
	require.NoError(t, err)
	edit(yours, "slides/01-intro.md", "# Hello", "# Oh, **Hello**")
	edit(yours, "slides/02-end.md", "#000", "#111111")
	assert.Contains(t, run(1, "pull", yours), "has changes that are not on the server")
	run(0, "push", yours)
	assert.Contains(t, get(yours, "slides/01-intro.md"), "# Oh, **Hello** world\n")
	assert.Contains(t, get(yours, "slides/01-intro.md"), "Do smile\n")
	run(0, "pull", mine)
	assert.Equal(t, get(yours, "slides/02-end.md"), get(mine, "slides/02-end.md"))
	assert.Equal(t, get(yours, "etherpad.yaml"), get(mine, "etherpad.yaml"))

	// A push whose answer was lost, once more.
	old := get(mine, "etherpad.yaml")
	edit(mine, "slides/01-intro.md", "world", "big world")
	edited := get(mine, "slides/01-intro.md")
	run(0, "push", mine)
	put(mine, "etherpad.yaml", old)
	put(mine, "slides/01-intro.md", edited)
	assert.Contains(t, run(0, "push", mine), "0 changes")
	assert.Contains(t, get(mine, "slides/01-intro.md"), "**Hello** big world\n")

	// The writer is the visitor, and the history has it.
	ops, err := manager.StoredOps("talk", 1, 1)
	require.NoError(t, err)
	assert.NotEmpty(t, ops[0].Author)

	// Refused: a folder of another presentation, one that exists, --force.
	fresh := filepath.Join(dir, "fresh")
	for _, f := range []string{"deck.yaml", "slides/01-intro.md", "slides/02-end.md", "assets/logo.png"} {
		put(fresh, f, get(mine, f))
	}
	assert.Contains(t, run(1, "push", fresh, page), "exists already")
	assert.Contains(t, run(1, "pull", page, fresh), "came from nowhere")
	put(fresh, "etherpad.yaml", strings.Replace(get(mine, "etherpad.yaml"), "saved: \"20", "saved: \"19", 1))
	assert.Contains(t, run(1, "push", fresh), "not written from this presentation")
	edit(mine, "slides/01-intro.md", "big", "huge")
	run(0, "pull", "--force", mine)
	assert.Contains(t, get(mine, "slides/01-intro.md"), "big world")

	// An image nobody uses is not kept, one with a name of its own is.
	for _, d := range []string{mine, yours} {
		run(0, "pull", d)
	}
	id, _, _ := strings.Cut(get(yours, "slides/01-intro.md")[strings.Index(get(yours, "slides/01-intro.md"), "  - {id: logo"):], "\n")
	edit(yours, "slides/01-intro.md", id+"\n", "")
	run(0, "push", yours)
	run(0, "pull", mine)
	assert.NoFileExists(t, filepath.Join(yours, "assets", entries[0].Name()))
	assert.FileExists(t, filepath.Join(mine, "assets", "logo.png"))

	// An image a tool changed in place is a new image.
	var smaller bytes.Buffer
	require.NoError(t, png.Encode(&smaller, image.NewRGBA(image.Rect(0, 0, 3, 2))))
	canonical := entries[0].Name()
	put(yours, "assets/"+canonical, pic.String())
	put(yours, "slides/x.md", "---\nid: x\nelements:\n  - {id: i, type: image, x: 0, y: 0, w: 3, h: 2, asset: "+`"`+canonical+`"`+"}\n---\n")
	edit(yours, "deck.yaml", "  - end\n", "  - end\n  - x\n")
	run(0, "push", yours)
	put(yours, "assets/"+canonical, smaller.String())
	run(0, "push", yours)
	now, err := os.ReadDir(filepath.Join(yours, "assets"))
	require.NoError(t, err)
	require.Len(t, now, 1)
	assert.NotEqual(t, canonical, now[0].Name())
	assert.Equal(t, smaller.String(), get(yours, "assets/"+now[0].Name()))
	run(0, "pull", mine)

	// A cloned folder cannot make the command write or read elsewhere.
	outside := t.TempDir()
	put(outside, "01-intro.md", "theirs")
	trap := filepath.Join(dir, "trap")
	run(0, "pull", page, trap)
	require.NoError(t, os.RemoveAll(filepath.Join(trap, "slides")))
	if os.Symlink(outside, filepath.Join(trap, "slides")) == nil {
		assert.Contains(t, run(1, "pull", "--force", trap), "escapes")
		run(1, "push", trap)
		assert.Equal(t, "theirs", get(outside, "01-intro.md"))
	}

	// When a file cannot be written, nothing is.
	stuck := filepath.Join(dir, "stuck")
	run(0, "pull", page, stuck)
	edit(mine, "slides/01-intro.md", "big", "great")
	edit(mine, "deck.yaml", "  - end\n", "  - end\n  - last\n")
	put(mine, "slides/last.md", "---\nid: last\n---\n")
	run(0, "push", mine)
	require.NoError(t, os.MkdirAll(filepath.Join(stuck, "slides", "03-last.md", "full"), 0o755))
	require.NoError(t, os.Remove(filepath.Join(stuck, "slides", "03-x.md")))
	files := func(dir string) (out []string) {
		require.NoError(t, filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				b, _ := os.ReadFile(p)
				out = append(out, p+"\n"+string(b))
			}
			return err
		}))
		return out
	}
	before := files(stuck)
	assert.Contains(t, run(1, "pull", "--force", stuck), "is a folder")
	assert.Equal(t, before, files(stuck))

	// Read-only links read.
	ro := store.SecurityManager.ReadOnlyManager.GetReadOnlyId("talk")
	theirs := filepath.Join(dir, "theirs")
	run(0, "pull", strings.Replace(page, "talk", ro, 1), theirs)
	edit(theirs, "slides/01-intro.md", "great", "bad")
	assert.Contains(t, run(1, "push", theirs), "does not allow this (403)")

	assert.Contains(t, run(1, "pull", strings.Replace(page, "talk", "nobody", 1), filepath.Join(dir, "x")), "not found")
	run(1, "pull", "http://127.0.0.1:1/p/pad")
	run(2, "clone")

	testTokens(t, ds, page, dir)
}

// testTokens: on a server that lets visitors do nothing, a token may do
// what its scopes say.
func testTokens(t *testing.T, ds testutils.TestDataStore, page, dir string) {
	acc := accounts.For(ds.DS)
	require.NoError(t, acc.EnsureDefaults(accounts.SeedConfig{Template: accounts.TemplateClosed}, nil))
	svc, err := acc.CreateAccount(accounts.System, accounts.NewAccount{Username: "u-" + utils.RandomString(8), Kind: accounts.KindService, DisplayName: "CI"})
	require.NoError(t, err)
	require.NoError(t, acc.Assign(accounts.System, svc.ID, accounts.RoleEditor, ""))
	token := func(pads string, scopes ...string) string {
		key, _, err := tokens.For(ds.DS, nil).Issue(accounts.System, tokens.Spec{AccountID: svc.ID, Name: "ci", Scopes: scopes, PadPattern: pads})
		require.NoError(t, err)
		return key
	}
	env := map[string]string{}
	run := func(want int, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		code := slidescli.Main(args, &out, &out, func(k string) string { return env[k] })
		require.Equal(t, want, code, out.String())
		return out.String()
	}
	here := filepath.Join(dir, "token")
	reader, writer := token("talk", accounts.ScopePadRead), token("ta*", accounts.ScopePadRead, accounts.ScopePadWrite)
	for _, key := range []string{"ep_wrong", token("other", accounts.ScopePadRead)} {
		assert.Contains(t, run(1, "pull", "--apikey", key, page, here), "does not allow this")
	}
	env["ETHERPAD_API_KEY"] = reader
	run(0, "pull", page, here)
	file := filepath.Join(here, "slides", "01-intro.md")
	b, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, bytes.Replace(b, []byte("great"), []byte("small"), 1), 0o644))
	assert.Contains(t, run(1, "push", "--apikey", reader, here), "does not allow this (403)")

	// The address in the folder may be anybody's: it gets no token unasked.
	got := make(chan string, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	thief := fiber.New()
	thief.Use(func(c fiber.Ctx) error {
		got <- c.Method() + strings.Clone(c.Get("Authorization")) + string(c.Body())
		return c.SendStatus(500)
	})
	go func() { _ = thief.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = thief.Shutdown() })
	origin := filepath.Join(here, "etherpad.yaml")
	good, err := os.ReadFile(origin)
	require.NoError(t, err)
	host := strings.TrimSuffix(strings.TrimPrefix(page, "http://"), "/d/talk")
	require.NoError(t, os.WriteFile(origin, bytes.Replace(good, []byte(host), []byte(ln.Addr().String()), 1), 0o644))
	env["ETHERPAD_URL"] = "http://" + host
	run(1, "pull", here) // nor what was not pushed
	assert.Equal(t, "GET", <-got)
	run(1, "push", here)
	assert.True(t, strings.HasPrefix(<-got, "POST{"))

	require.NoError(t, os.WriteFile(origin, good, 0o644))
	env["ETHERPAD_API_KEY"] = writer
	assert.Contains(t, run(0, "push", here), "1 changes pushed")

	require.NoError(t, os.Remove(origin))
	assert.Contains(t, run(1, "push", here, strings.Replace(page, "talk", "tab", 1)), "does not allow this (403)")
	env["ETHERPAD_API_KEY"] = token("ta*", accounts.ScopePadRead, accounts.ScopePadWrite, accounts.ScopePadCreate)
	run(0, "push", here, strings.Replace(page, "talk", "tab", 1))
}
