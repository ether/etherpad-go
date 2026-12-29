package mcp_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ether/etherpad-go/lib/accounts"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/ether/etherpad-go/lib/test/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMCPDecks(t *testing.T) {
	testDb := testutils.NewTestDBHandler(t)
	testDb.AddTests(testutils.TestRunConfig{Name: "decks", Test: testMCPDecks})
	testDb.StartTestDBHandler()
}

func testMCPDecks(t *testing.T, ds testutils.TestDataStore) {
	e := newEnv(t, ds)
	manager := ds.PadMessageHandler.SlidesManager()
	svc := e.account(accounts.KindService, accounts.RoleEditor, "")
	cs := e.connect(e.token(svc, []string{accounts.ScopePadRead, accounts.ScopePadWrite, accounts.ScopePadCreate, accounts.ScopeChatWrite}, ""))

	type m = map[string]any
	slide := func(out m) string { return out["slide"].(m)["markdown"].(string) }
	order := func() string {
		var ids []string
		for _, s := range mustCall(t, cs, "read_deck", m{"pad": "talk"})["slides"].([]any) {
			ids = append(ids, s.(m)["id"].(string))
		}
		return strings.Join(ids, " ")
	}
	// Someone types in the browser.
	person := func(slideID, element string, text func(old string) (at, del int, s string)) {
		t.Helper()
		doc, err := manager.Copy("talk")
		require.NoError(t, err)
		s, _ := doc.Deck().SlideByID(slideID)
		old := s.Notes.Text
		if element != "" {
			el, _ := s.ElementByID(element)
			old = el.Text.Text
		}
		at, del, ins := text(old)
		cs, err := changeset.MakeSplice(old, at, del, ins, nil, nil)
		require.NoError(t, err)
		author := "a.person"
		_, _, _, err = manager.SubmitOnce("talk", slides.Op{Type: slides.OpText, BaseRev: doc.Head(), Slide: slideID, Element: element, Changeset: cs}, &author, 1)
		require.NoError(t, err)
	}
	front := func(s string) func(string) (int, int, string) {
		return func(string) (int, int, string) { return 0, 0, s }
	}

	// A mistake makes no pad.
	_, errText := call(t, cs, "create_deck", m{"pad": "talk", "slides": []m{{"layout": "poster"}}})
	assert.Contains(t, errText, `unknown layout "poster"`)
	_, errText = call(t, cs, "create_deck", m{"pad": "talk", "slides": []m{{"layout": "section", "body": "x"}}})
	assert.Contains(t, errText, "has no body")
	exists, err := ds.PadManager.DoesPadExist("talk")
	require.NoError(t, err)
	assert.False(t, *exists)

	out := mustCall(t, cs, "create_deck", m{"pad": "talk", "title": "Q3", "slides": []m{
		{"layout": "title", "title": "Quarterly report", "body": "2026"},
		{"title": "Numbers", "body": "- up\n- **down**", "notes": "slowly"},
	}})
	assert.Contains(t, out["deck"], "title: Q3\n")
	assert.Equal(t, "s1 s2", order())
	read := mustCall(t, cs, "read_deck", m{"pad": "talk"})
	assert.Equal(t, out, read, "the answer is what is stored")
	two := mustCall(t, cs, "read_deck", m{"pad": "talk", "slide": "s2"})["slides"].([]any)
	require.Len(t, two, 1)
	assert.Contains(t, two[0].(m)["markdown"], "<!-- body -->\n- up\n- **down**\n\n<!-- notes -->\nslowly\n")
	_, errText = call(t, cs, "create_deck", m{"pad": "talk"})
	assert.Contains(t, errText, "already exists")
	assert.Contains(t, mustCall(t, cs, "create_deck", m{"pad": "short", "title": "Just this"})["slides"].([]any)[0].(m)["markdown"], "# Just this\n")

	// What a person typed since the revision is kept.
	rev := out["revision"]
	person("s2", "body", front("Sales\n"))
	person("s1", "", front("a note"))
	out = mustCall(t, cs, "update_slide", m{"pad": "talk", "revision": rev, "slide": "s2", "title": "Our numbers", "body": "- up\n- **down**\n- even"})
	assert.Contains(t, slide(out), "# Our numbers\n")
	assert.Contains(t, slide(out), "Sales\n- up\n- **down**\n- even\n")
	assert.Equal(t, []any{"s1"}, out["changedMeanwhile"])
	doc, err := manager.Copy("talk")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out["revision"].(string), strconv.Itoa(doc.Head())+"-"))

	// A deleted slide that a person changed meanwhile stays.
	rev = out["revision"]
	person("s1", "title", front("The "))
	out = mustCall(t, cs, "delete_slide", m{"pad": "talk", "revision": rev, "slide": "s1"})
	assert.Contains(t, out["notes"].([]any)[0], "it is not deleted")
	assert.Equal(t, "s1 s2", order())

	out = mustCall(t, cs, "add_slide", m{"pad": "talk", "revision": out["revision"], "layout": "section", "title": "Part # 2", "after": "s1"})
	id := out["slide"].(m)["id"].(string)
	assert.Equal(t, "s3", id)
	out = mustCall(t, cs, "add_slide", m{"pad": "talk", "revision": out["revision"], "title": "End"})
	assert.Equal(t, "s1 s3 s2 s4", order())
	out = mustCall(t, cs, "move_slide", m{"pad": "talk", "revision": out["revision"], "slide": "s2", "after": ""})
	assert.Equal(t, "s2 s1 s3 s4", order())
	out = mustCall(t, cs, "delete_slide", m{"pad": "talk", "revision": out["revision"], "slide": "s4"})
	assert.Equal(t, "s2 s1 s3", order())

	out = mustCall(t, cs, "set_element", m{"pad": "talk", "revision": out["revision"], "slide": "s3", "element": "title", "x": 10, "color": "#ff8800"})
	assert.Contains(t, slide(out), "x: 10, ")
	assert.Contains(t, slide(out), `color: "#ff8800"`)
	out = mustCall(t, cs, "update_slide", m{"pad": "talk", "revision": out["revision"], "slide": "s3", "texts": m{"title": "Changed"}, "notes": "", "hidden": true, "background": "#000000"})
	assert.Contains(t, slide(out), "hidden: true\n")
	assert.Contains(t, slide(out), "# Changed\n")

	head := out["revision"]
	for tool, args := range map[string]m{
		"update_slide": {"slide": "nope", "title": "x"},
		"set_element":  {"slide": "s3", "element": "title", "align": "up"},
		"move_slide":   {"slide": "s3", "after": "s3"},
		"add_slide":    {"after": "nope"},
	} {
		args["pad"], args["revision"] = "talk", head
		_, errText = call(t, cs, tool, args)
		assert.NotEmpty(t, errText, tool)
	}
	_, errText = call(t, cs, "update_slide", m{"pad": "talk", "revision": "9999-x", "slide": "s3", "title": "x"})
	assert.Contains(t, errText, "no revision")
	doc, err = manager.Copy("talk")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(head.(string), strconv.Itoa(doc.Head())+"-"), "a refused change changes nothing")

	// The words have the token's author.
	a, err := e.acc.Holder(svc)
	require.NoError(t, err)
	ops, err := manager.StoredOps("talk", doc.Head(), doc.Head())
	require.NoError(t, err)
	assert.Equal(t, a.AuthorID, ops[0].Author)
	found := false
	for _, at := range doc.Deck().Pool.NumToAttrib {
		found = found || at.Key == "author" && at.Value == a.AuthorID
	}
	assert.True(t, found)

	// Pads and decks have their own tools; the chat is for both.
	e.makePad("notes", "text\n")
	_, errText = call(t, cs, "read_deck", m{"pad": "notes"})
	assert.Contains(t, errText, "no presentation")
	_, errText = call(t, cs, "set_text", m{"pad": "talk", "text": "x"})
	assert.Contains(t, errText, "use read_deck")
	mustCall(t, cs, "send_chat", m{"pad": "talk", "text": "done"})
	assert.Len(t, mustCall(t, cs, "read_chat", m{"pad": "talk"})["messages"], 1)

	// A deck made anew under the id is not the one that was read.
	old := mustCall(t, cs, "read_deck", m{"pad": "short"})["revision"]
	require.NoError(t, ds.PadMessageHandler.DeletePad("short"))
	time.Sleep(3 * time.Millisecond)
	fresh := mustCall(t, cs, "create_deck", m{"pad": "short", "title": "Another"})["revision"]
	assert.Equal(t, strings.SplitN(old.(string), "-", 2)[0], strings.SplitN(fresh.(string), "-", 2)[0])
	_, errText = call(t, cs, "update_slide", m{"pad": "short", "revision": old, "slide": "s1", "title": "x"})
	assert.Contains(t, errText, "read it again")

	// The token's scopes count.
	reader := e.connect(e.token(svc, []string{accounts.ScopePadRead}, "talk"))
	mustCall(t, reader, "read_deck", m{"pad": "talk"})
	for tool, args := range map[string]m{
		"create_deck":  {"pad": "talk2"},
		"update_slide": {"pad": "talk", "revision": head, "slide": "s3", "title": "x"},
		"delete_slide": {"pad": "talk", "revision": head, "slide": "s3"},
		"read_deck":    {"pad": "short"},
	} {
		_, errText = call(t, reader, tool, args)
		assert.Contains(t, errText, "forbidden", tool)
	}
}
