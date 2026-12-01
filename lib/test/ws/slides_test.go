package ws

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/models/ws"
	"github.com/ether/etherpad-go/lib/pad"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/ether/etherpad-go/lib/test/testutils"
	libws "github.com/ether/etherpad-go/lib/ws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Presentations over the websocket: joining, ops and their acknowledgement,
// concurrent typing in one box across two instances, reconnecting, and what
// is refused.
func TestSlides(t *testing.T) {
	testDb := testutils.NewTestDBHandler(t)
	testDb.AddTests(testutils.TestRunConfig{Name: "slides on two instances", Test: testSlidesCluster})
	testDb.AddTests(testutils.TestRunConfig{Name: "slides reconnect", Test: testSlidesReconnect})
	testDb.AddTests(testutils.TestRunConfig{Name: "slides refusals", Test: testSlidesRefusals})
	testDb.StartTestDBHandler()
}

type slidesFrame struct {
	Type string // SLIDES_VARS, or the COLLABROOM data type
	Rev  int
	Head int
	Cid  string
}

func slidesFrames(client *libws.Client) []slidesFrame {
	var out []slidesFrame
	for _, raw := range drainClientMessages(client) {
		var arr []json.RawMessage
		if json.Unmarshal([]byte(raw), &arr) != nil || len(arr) != 2 {
			continue
		}
		var msg struct {
			Type string `json:"type"`
			Data struct {
				Type   string `json:"type"`
				NewRev int    `json:"newRev"`
				Head   int    `json:"head"`
				Cid    string `json:"cid"`
				Op     struct {
					Cid string `json:"cid"`
				} `json:"op"`
			} `json:"data"`
		}
		if json.Unmarshal(arr[1], &msg) != nil {
			continue
		}
		if msg.Type != "COLLABROOM" {
			out = append(out, slidesFrame{Type: msg.Type})
			continue
		}
		switch msg.Data.Type {
		case "USER_NEWINFO", "SLIDES_PRESENCE":
			out = append(out, slidesFrame{Type: msg.Data.Type})
		default:
			cid := msg.Data.Cid
			if cid == "" {
				cid = msg.Data.Op.Cid
			}
			out = append(out, slidesFrame{Type: msg.Data.Type, Rev: msg.Data.NewRev, Head: msg.Data.Head, Cid: cid})
		}
	}
	return out
}

func slidesOpMsg(t *testing.T, op slides.Op) ws.SlidesOpIncoming {
	t.Helper()
	b, err := json.Marshal(op)
	require.NoError(t, err)
	var m ws.SlidesOpIncoming
	m.Event, m.Data.Component, m.Data.Type = "message", "slides", "COLLABROOM"
	m.Data.Data.Type, m.Data.Data.Op, m.Data.Data.BaseRev = "SLIDES_OP", b, op.BaseRev
	return m
}

// typeInTitle is a text op typing ins at pos into the title of the first
// slide whose text is text.
func typeInTitle(t *testing.T, cid, text string, pos int, ins string, base int, pool slides.PoolEntries, attribs string) slides.Op {
	t.Helper()
	var a *string
	if attribs != "" {
		a = &attribs
	}
	cs, err := changeset.MakeSplice(text, pos, 0, ins, a, nil)
	require.NoError(t, err)
	return slides.Op{Type: slides.OpText, Cid: cid, BaseRev: base, Slide: "s1", Element: "title", Changeset: cs, Pool: pool}
}

func joinSlides(t *testing.T, ds testutils.TestDataStore, h *libws.PadMessageHandler, hub *libws.Hub, padID, sessionID string, clientRev *int) (*libws.Client, []slidesFrame) {
	t.Helper()
	client := createTestClient(hub, sessionID, padID, libws.NewActualMockWebSocketconn())
	client.Send = make(chan []byte, 1024)
	t.Cleanup(func() { removeClient(hub, client) })
	h.SessionStore.InitSessionForTest(sessionID)
	data := ws.ClientReadyData{Component: "slides", Type: "CLIENT_READY", PadID: padID, Token: "t.slides" + sessionID}
	if clientRev != nil {
		yes, epoch := true, 0
		data.Reconnect, data.ClientRev, data.DeckEpoch = &yes, clientRev, &epoch
	}
	h.HandleMessage(ws.ClientReady{Event: "message", Data: data}, client, ds.Settings, ds.Logger)
	return client, slidesFrames(client)
}

// awaitSlides collects op frames (not presence) until there are n.
func awaitSlides(t *testing.T, client *libws.Client, got *[]slidesFrame, n int) {
	t.Helper()
	require.Eventually(t, func() bool {
		for _, f := range slidesFrames(client) {
			if f.Type != "USER_NEWINFO" && f.Type != "SLIDES_PRESENCE" {
				*got = append(*got, f)
			}
		}
		return len(*got) >= n
	}, 10*time.Second, 20*time.Millisecond, "have %v", *got)
}

func titleOf(t *testing.T, h *libws.PadMessageHandler, padID string) string {
	t.Helper()
	d, _, err := h.SlidesManager().Snapshot(padID)
	require.NoError(t, err)
	e, _ := d.Slides[0].ElementByID("title")
	require.NotNil(t, e)
	return e.Text.Text
}

func testSlidesCluster(t *testing.T, ds testutils.TestDataStore) {
	busA, busB := newBusPair()
	hubB := libws.NewHub()
	go hubB.Run()
	sessB := libws.NewSessionStore()
	handlerA := ds.PadMessageHandler
	handlerB := libws.NewPadMessageHandler(ds.DS, ds.Hooks, pad.NewManager(ds.DS, ds.Hooks), &sessB, hubB, ds.Logger, testutils.GetTestAssets(), ds.Settings)
	handlerA.SetCluster(busA)
	handlerB.SetCluster(busB)
	t.Cleanup(func() { handlerA.StopCluster(); handlerB.StopCluster() })

	const padID = "clusterDeck"
	onA, frames := joinSlides(t, ds, handlerA, ds.Hub, padID, "deckA", nil)
	require.NotEmpty(t, frames)
	require.Equal(t, "SLIDES_VARS", frames[0].Type)
	onB, frames := joinSlides(t, ds, handlerB, hubB, padID, "deckB", nil)
	require.Equal(t, "SLIDES_VARS", frames[0].Type)
	slidesFrames(onA)

	authorA := ds.PadMessageHandler.SessionStore.GetSessionForTest("deckA").Author
	authorB := sessB.GetSessionForTest("deckB").Author

	// Both type into the empty title at once, each from revision 0, with
	// their own pool numbering for the author attribute.
	handlerA.EnqueueSlidesOp(onA, slidesOpMsg(t, typeInTitle(t, "a:1", "\n", 0, "Hello", 0, slides.PoolEntries{0: {"author", authorA}}, "*0")))
	handlerB.EnqueueSlidesOp(onB, slidesOpMsg(t, typeInTitle(t, "b:1", "\n", 0, "World", 0, slides.PoolEntries{3: {"author", authorB}}, "*3")))
	var atA, atB []slidesFrame
	awaitSlides(t, onA, &atA, 2)
	awaitSlides(t, onB, &atB, 2)
	time.Sleep(200 * time.Millisecond) // nothing may come twice
	awaitSlides(t, onA, &atA, 2)
	awaitSlides(t, onB, &atB, 2)
	require.Len(t, atA, 2)
	require.Len(t, atB, 2)
	// Each gets the other's op and its own acknowledgement, in revision order.
	for _, got := range [][]slidesFrame{atA, atB} {
		assert.Equal(t, 1, got[0].Rev)
		assert.Equal(t, 2, got[1].Rev)
	}

	ta, tb := titleOf(t, handlerA, padID), titleOf(t, handlerB, padID)
	assert.Equal(t, ta, tb)
	assert.Contains(t, ta, "Hello")
	assert.Contains(t, ta, "World")
	d, _, err := handlerB.SlidesManager().Snapshot(padID)
	require.NoError(t, err)
	assert.Equal(t, 2, d.Pool.NextNum, "both authors are in the deck's pool")

	// A structural op crosses too.
	x := 42.0
	handlerB.EnqueueSlidesOp(onB, slidesOpMsg(t, slides.Op{Type: slides.OpSetElement, Cid: "b:2", BaseRev: 2,
		Slide: "s1", Element: "title", Props: &slides.ElementPatch{X: &x}}))
	atA = nil
	awaitSlides(t, onA, &atA, 1)
	assert.Equal(t, slidesFrame{Type: "NEW_SLIDES_OP", Rev: 3, Cid: "b:2"}, atA[0])

	// Where B's user is reaches A's user.
	var presence ws.SlidesPresenceIncoming
	presence.Data.Data.Slide = "s1"
	presence.Data.Data.Selected = []string{"title"}
	handlerB.HandleSlidesPresence(onB, presence)
	require.Eventually(t, func() bool {
		for _, f := range slidesFrames(onA) {
			if f.Type == "SLIDES_PRESENCE" {
				return true
			}
		}
		return false
	}, 5*time.Second, 20*time.Millisecond)
}

func testSlidesReconnect(t *testing.T, ds testutils.TestDataStore) {
	h := ds.PadMessageHandler
	const padID = "reconnectDeck"
	first, frames := joinSlides(t, ds, h, ds.Hub, padID, "rd1", nil)
	require.Equal(t, "SLIDES_VARS", frames[0].Type)

	op := typeInTitle(t, "c:1", "\n", 0, "x", 0, nil, "")
	h.EnqueueSlidesOp(first, slidesOpMsg(t, op))
	var got []slidesFrame
	awaitSlides(t, first, &got, 1)
	assert.Equal(t, []slidesFrame{{Type: "ACCEPT_SLIDES_OP", Rev: 1, Cid: "c:1"}}, got)
	removeClient(ds.Hub, first)

	rev0 := 0
	second, frames := joinSlides(t, ds, h, ds.Hub, padID, "rd2", &rev0)
	assert.Equal(t, []slidesFrame{{Type: "NEW_SLIDES_OP", Rev: 1, Cid: "c:1"}, {Type: "SLIDES_CAUGHT_UP", Head: 1}}, frames)

	// Resent after the reconnect: acknowledged, not applied twice.
	h.EnqueueSlidesOp(second, slidesOpMsg(t, op))
	got = nil
	awaitSlides(t, second, &got, 1)
	assert.Equal(t, []slidesFrame{{Type: "ACCEPT_SLIDES_OP", Rev: 1, Cid: "c:1"}}, got)
	assert.Equal(t, "x\n", titleOf(t, h, padID))

	// Ahead of the server: starts over.
	rev9 := 9
	_, frames = joinSlides(t, ds, h, ds.Hub, padID, "rd3", &rev9)
	assert.Equal(t, "SLIDES_VARS", frames[0].Type)

	// Without the deck's epoch (or with another one) the client can not
	// prove it holds this deck: it starts over too.
	for i, epoch := range []*int{nil, ptrInt(7)} {
		client := createTestClient(ds.Hub, fmt.Sprintf("rdepoch%d", i), padID, libws.NewActualMockWebSocketconn())
		client.Send = make(chan []byte, 1024)
		t.Cleanup(func() { removeClient(ds.Hub, client) })
		h.SessionStore.InitSessionForTest(client.SessionId)
		yes, rev := true, 1
		h.HandleMessage(ws.ClientReady{Event: "message", Data: ws.ClientReadyData{Component: "slides", Type: "CLIENT_READY",
			PadID: padID, Token: "t." + client.SessionId, Reconnect: &yes, ClientRev: &rev, DeckEpoch: epoch}}, client, ds.Settings, ds.Logger)
		raw := drainClientMessages(client)
		require.NotEmpty(t, raw)
		assert.Contains(t, raw[0], `"SLIDES_VARS"`, raw)
	}
}

func ptrInt(v int) *int { return &v }

func testSlidesRefusals(t *testing.T, ds testutils.TestDataStore) {
	h := ds.PadMessageHandler
	const padID = "refusalDeck"
	client, _ := joinSlides(t, ds, h, ds.Hub, padID, "rf1", nil)
	refused := func(op slides.Op) {
		t.Helper()
		h.EnqueueSlidesOp(client, slidesOpMsg(t, op))
		var got []slidesFrame
		awaitSlides(t, client, &got, 1)
		assert.Equal(t, "REJECT_SLIDES_OP", got[0].Type, "%+v", op)
		assert.Equal(t, op.Cid, got[0].Cid)
	}
	// Typed in someone else's name ...
	refused(typeInTitle(t, "r:1", "\n", 0, "x", 0, slides.PoolEntries{0: {"author", "a.someoneElse"}}, "*0"))
	// ... or a new box with text in someone else's name ...
	box := &slides.Element{Id: "box", Type: slides.TypeText, W: 10, H: 10, Text: &apool.AText{Text: "x\n", Attribs: "*0+1|1+1"}}
	refused(slides.Op{Type: slides.OpAddElement, Cid: "r:1b", Slide: "s1", Element: "box", ElementData: box,
		Pool: slides.PoolEntries{0: {"author", "a.someoneElse"}}})
	// ... or existing text re-attributed to someone else.
	refused(slides.Op{Type: slides.OpText, Cid: "r:1c", Slide: "s1", Element: "title", Changeset: "Z:1>0*0=1$",
		Pool: slides.PoolEntries{0: {"author", "a.someoneElse"}}})
	// Does not fit the text.
	refused(typeInTitle(t, "r:2", "abc\n", 0, "x", 0, nil, ""))
	// Not an editor attribute.
	refused(typeInTitle(t, "r:3", "\n", 0, "x", 0, slides.PoolEntries{0: {"style", "x"}}, "*0"))
	// Invalid as sent.
	bad := "red;background:url(x)"
	refused(slides.Op{Type: slides.OpSetElement, Cid: "r:4", Slide: "s1", Element: "title", Props: &slides.ElementPatch{Fill: &bad}})
	assert.Equal(t, "\n", titleOf(t, h, padID))

	// A read-only session can not write.
	h.SessionStore.SetReadOnlyForTest("rf1", true)
	h.EnqueueSlidesOp(client, slidesOpMsg(t, typeInTitle(t, "r:5", "\n", 0, "x", 0, nil, "")))
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, "\n", titleOf(t, h, padID))

	// A text pad's id is never opened as a deck.
	_, err := ds.PadManager.GetPad("textPadNotDeck", nil, nil)
	require.NoError(t, err)
	textClient, frames := joinSlides(t, ds, h, ds.Hub, "textPadNotDeck", "rf2", nil)
	require.NotEmpty(t, frames)
	assert.Equal(t, "SLIDES_WRONG_TYPE", frames[0].Type)
	// Slides ops from that session are ignored: no deck state appears
	// under the text pad's id.
	h.EnqueueSlidesOp(textClient, slidesOpMsg(t, typeInTitle(t, "r:6", "\n", 0, "x", 0, nil, "")))
	time.Sleep(100 * time.Millisecond)
	exists, err := ds.DS.DoesSheetExist("textPadNotDeck")
	require.NoError(t, err)
	assert.False(t, *exists)
	assert.Empty(t, slidesFrames(textClient))
}
