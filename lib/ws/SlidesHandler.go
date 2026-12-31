package ws

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/cluster"
	"github.com/ether/etherpad-go/lib/models/ws"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/ether/etherpad-go/lib/slidesdoc"
	"github.com/ether/etherpad-go/lib/utils"
)

// DocumentTypeSlides is the document type of a presentation.
const DocumentTypeSlides = "slides"

// slidesState tracks what this instance's clients of each deck were sent,
// like sheetState.
type slidesState struct {
	mu   sync.Mutex
	sent map[string]sheetProgress
}

// SlidesManager exposes the deck manager to HTTP handlers (export, import),
// so they work on the same live state as the websocket clients.
func (p *PadMessageHandler) SlidesManager() *slidesdoc.Manager {
	return p.slidesManager
}

// slidesSession reports whether the client joined padId as a deck
// (HandleSlidesClientReady). Slides messages from any other session - a text
// pad's, a sheet's - are ignored, so they can never create or change deck
// state under that pad's id.
func (p *PadMessageHandler) slidesSession(client *Client, padId string) bool {
	v, ok := p.slidesSessions.Load(client.SessionId)
	return ok && v.(string) == padId
}

func (p *PadMessageHandler) sendCollab(client Client, data any) {
	encoded, err := json.Marshal([]any{"message", map[string]any{"type": "COLLABROOM", "data": data}})
	if err != nil {
		return
	}
	client.SafeSend(encoded)
}

// flushSlides sends this instance's clients of a deck what they have not
// been sent yet: the ops stored since the last flush, in revision order,
// whichever instance stored them, or a reload if the deck was replaced.
// sender, if set, gets ACCEPT_SLIDES_OP for acceptRev in place of that op;
// the session except gets nothing (it is joining and gets its state
// separately). The caller holds the pad's local write lock.
func (p *PadMessageHandler) flushSlides(padId string, except string, sender *Client, acceptRev int) {
	epoch, head, err := p.slidesManager.State(padId)
	if err != nil {
		p.Logger.Warn("deck state unavailable: ", err)
		return
	}
	p.slides.mu.Lock()
	defer p.slides.mu.Unlock()
	if p.slides.sent == nil {
		p.slides.sent = map[string]sheetProgress{}
	}
	st, known := p.slides.sent[padId]
	if !known {
		st = sheetProgress{epoch: epoch, rev: head}
		if sender != nil {
			st.rev = acceptRev - 1
		}
	}
	sockets := p.GetRoomSockets(padId)
	switch {
	case st.epoch != epoch || head < st.rev:
		for _, s := range sockets {
			if s.SessionId != except {
				p.sendCollab(s, map[string]any{"type": "SLIDES_RELOAD"})
			}
		}
	case head > st.rev:
		ops, err := p.slidesManager.StoredOps(padId, st.rev+1, head)
		if err != nil {
			p.Logger.Warn("deck ops unavailable: ", err)
			return
		}
		for _, op := range ops {
			encoded, ok := p.newSlidesOpMessage(op.Op, op.Rev, op.Author)
			if !ok {
				continue
			}
			for _, socket := range sockets {
				switch {
				case socket.SessionId == except:
				case sender != nil && socket.SessionId == sender.SessionId && op.Rev == acceptRev:
					p.sendSlidesOpResult(sender, ws.SlidesOpResultData{Type: "ACCEPT_SLIDES_OP", NewRev: acceptRev, Cid: op.Op.Cid})
				default:
					socket.SafeSend(encoded)
				}
			}
		}
	}
	p.slides.sent[padId] = sheetProgress{epoch: epoch, rev: head}
}

// BroadcastSlides sends everyone in a deck the ops that were stored outside
// the websocket (a pushed folder). The caller holds the pad's write lock.
func (p *PadMessageHandler) BroadcastSlides(padId string, rev int) {
	p.flushSlides(padId, "", nil, 0)
	p.publish(cluster.Event{Kind: cluster.KindRevision, Pad: padId, Rev: rev})
}

// EnqueueSlidesOp applies a SLIDES_OP under the pad's write lock, so each
// deck keeps one total order of apply and broadcast.
func (p *PadMessageHandler) EnqueueSlidesOp(client *Client, msg ws.SlidesOpIncoming) {
	session := p.SessionStore.getSession(client.SessionId)
	if session == nil || session.PadId == "" {
		p.Logger.Warn("SLIDES_OP before session ready")
		return
	}
	unlock, err := p.padManager.LockPad(session.PadId)
	if err != nil {
		// Not applied: the client gets no acknowledgement and resends.
		p.Logger.Warnw("slides op not applied: pad unavailable", "pad", session.PadId, "error", err)
		return
	}
	defer unlock()
	p.handleSlidesOp(client, msg)
}

func (p *PadMessageHandler) handleSlidesOp(client *Client, msg ws.SlidesOpIncoming) {
	session := p.SessionStore.getSession(client.SessionId)
	if session == nil || session.PadId == "" || !p.slidesSession(client, session.PadId) {
		return
	}
	if session.ReadOnly {
		p.Logger.Warn("write attempt on read-only deck")
		return
	}
	var op slides.Op
	if err := json.Unmarshal(msg.Data.Data.Op, &op); err != nil {
		p.Logger.Warn("bad slides op: ", err)
		p.sendSlidesOpResult(client, ws.SlidesOpResultData{Type: "REJECT_SLIDES_OP", Error: "malformed op"})
		return
	}
	op.BaseRev = msg.Data.Data.BaseRev
	reject := func(err error) {
		p.Logger.Warn("refused slides op: ", err)
		p.sendSlidesOpResult(client, ws.SlidesOpResultData{Type: "REJECT_SLIDES_OP", Cid: op.Cid, Error: err.Error()})
	}
	if err := op.Validate(); err != nil {
		reject(err) // no retry can help
		return
	}
	if err := checkAuthors(op, session.Author); err != nil {
		reject(err)
		return
	}

	author := session.Author
	_, newRev, duplicate, err := p.slidesManager.SubmitOnce(session.PadId, op, &author, time.Now().UnixMilli())
	if errors.Is(err, slidesdoc.ErrStore) {
		// Not stored: the client resends after its timeout.
		p.Logger.Warn("slides submit failed: ", err)
		return
	}
	if err != nil {
		// The op does not fit the deck (a text of the wrong length, a
		// bad attribute): resending it can not help.
		reject(err)
		return
	}
	if duplicate {
		p.sendSlidesOpResult(client, ws.SlidesOpResultData{Type: "ACCEPT_SLIDES_OP", NewRev: newRev, Cid: op.Cid})
		return
	}
	p.flushSlides(session.PadId, "", client, newRev)
	p.publish(cluster.Event{Kind: cluster.KindRevision, Pad: session.PadId, Rev: newRev})
}

var attribNumRe = regexp.MustCompile(`\*([0-9a-z]+)`)

// checkAuthors refuses text attributed to someone else, as pads do: every
// author attribute an op writes - on inserted or re-attributed runs of a
// changeset, in the texts of a new slide or element - must name the sender
// or nobody ("", clearing authorship).
func checkAuthors(op slides.Op, author string) error {
	if op.Noop {
		return nil
	}
	check := func(attribs string) error {
		for _, m := range attribNumRe.FindAllStringSubmatch(attribs, -1) {
			n, err := utils.ParseNum(m[1])
			if err != nil {
				return fmt.Errorf("attribute %q invalid", m[1])
			}
			if pair, ok := op.Pool[n]; ok && len(pair) == 2 && pair[0] == "author" && pair[1] != author && pair[1] != "" {
				return fmt.Errorf("text attributed to another author")
			}
		}
		return nil
	}
	switch op.Type {
	case slides.OpText:
		unpacked, err := changeset.Unpack(op.Changeset)
		if err != nil {
			return fmt.Errorf("changeset: %w", err)
		}
		ops, err := changeset.DeserializeOps(unpacked.Ops)
		if err != nil {
			return fmt.Errorf("changeset: %w", err)
		}
		for _, o := range *ops {
			if o.OpCode == "+" || o.OpCode == "=" {
				if err := check(o.Attribs); err != nil {
					return err
				}
			}
		}
	case slides.OpAddSlide:
		if op.SlideData != nil {
			if err := check(op.SlideData.Notes.Attribs); err != nil {
				return err
			}
			for _, e := range op.SlideData.Elements {
				if e != nil && e.Text != nil {
					if err := check(e.Text.Attribs); err != nil {
						return err
					}
				}
			}
		}
	case slides.OpAddElement:
		if op.ElementData != nil && op.ElementData.Text != nil {
			return check(op.ElementData.Text.Attribs)
		}
	}
	return nil
}

func (p *PadMessageHandler) sendSlidesOpResult(client *Client, data ws.SlidesOpResultData) {
	encoded, err := json.Marshal([]any{"message", ws.SlidesOpResult{Type: "COLLABROOM", Data: data}})
	if err != nil {
		return
	}
	client.SafeSend(encoded)
}

func (p *PadMessageHandler) newSlidesOpMessage(op slides.Op, rev int, author string) ([]byte, bool) {
	opBytes, err := json.Marshal(op)
	if err != nil {
		p.Logger.Warn("marshal slides op: ", err)
		return nil, false
	}
	encoded, err := json.Marshal([]any{"message", ws.NewSlidesOp{Type: "COLLABROOM", Data: ws.NewSlidesOpData{
		Type: "NEW_SLIDES_OP", Op: opBytes, NewRev: rev, Author: author}}})
	if err != nil {
		return nil, false
	}
	return encoded, true
}

// HandleSlidesPresence relays where a client is to the others. Not stored,
// not ordered; identity is stamped from the session, and a read-only client
// never shows as editing.
func (p *PadMessageHandler) HandleSlidesPresence(client *Client, msg ws.SlidesPresenceIncoming) {
	session := p.SessionStore.getSession(client.SessionId)
	if session == nil || session.PadId == "" || !p.slidesSession(client, session.PadId) {
		return
	}
	in := msg.Data.Data
	if len(in.Selected) > 50 {
		in.Selected = in.Selected[:50]
	}
	editing := in.Editing
	if session.ReadOnly {
		editing = ""
	}
	out := ws.SlidesPresenceData{Type: "SLIDES_PRESENCE", UserId: session.Author, Slide: in.Slide,
		Selected: in.Selected, Editing: editing}
	if a, err := p.authorManager.GetAuthor(session.Author); err == nil && a != nil {
		if a.Name != nil {
			out.Name = *a.Name
		}
		out.Color = a.ColorId
	}
	encoded, err := json.Marshal([]any{"message", ws.SlidesPresence{Type: "COLLABROOM", Data: out}})
	if err != nil {
		return
	}
	p.broadcastToRoom(session.PadId, encoded, client.SessionId)
}

// HandleSlidesClientReady opens the pad as a deck, then sends the whole deck
// (fresh connect) or the missed ops (reconnect), and announces the client to
// the others.
func (p *PadMessageHandler) HandleSlidesClientReady(ready ws.ClientReady, client *Client, session *ws.Session) {
	unlock, err := p.padManager.LockPad(session.PadId)
	if err != nil {
		p.dropUnavailable(client, session.PadId, err)
		return
	}
	defer unlock()
	pd, err := p.padManager.GetTypedPad(session.PadId, DocumentTypeSlides, &session.Author)
	if err != nil {
		p.Logger.Warn("error opening deck: ", err)
		return
	}
	if pd.DocumentType != DocumentTypeSlides {
		// The id belongs to a text pad or a sheet: never show it as a deck
		// (and never write deck ops into it).
		p.sendCollab(*client, map[string]any{"type": "SLIDES_WRONG_TYPE", "documentType": pd.DocumentType})
		return
	}
	p.slidesSessions.Store(client.SessionId, session.PadId)
	p.flushSlides(session.PadId, client.SessionId, nil, 0)

	epoch, head, err := p.slidesManager.State(session.PadId)
	if err != nil {
		p.Logger.Warn("deck state unavailable: ", err)
		return
	}
	// Missed ops are replayed only onto the deck the client holds: same
	// epoch, a revision the server has.
	clientRev := -1
	if d := ready.Data; d.Reconnect != nil && *d.Reconnect && d.ClientRev != nil && d.DeckEpoch != nil && *d.DeckEpoch == epoch {
		clientRev = *d.ClientRev
	}
	if clientRev < 0 || clientRev > head {
		p.sendSlidesVars(client, session)
	} else {
		ops, err := p.slidesManager.OpsSince(session.PadId, clientRev)
		if err != nil {
			p.Logger.Warn("deck ops unavailable: ", err)
			return
		}
		for i, op := range ops {
			if encoded, ok := p.newSlidesOpMessage(op, clientRev+i+1, ""); ok {
				client.SafeSend(encoded)
			}
		}
		// The name may have changed in another window meanwhile.
		name, color := p.nameAndColor(session.Author)
		p.sendCollab(*client, map[string]any{"type": "SLIDES_CAUGHT_UP", "head": clientRev + len(ops),
			"userName": name, "userColor": color})
	}
	p.announceSheetPresence(client, session)
}

func (p *PadMessageHandler) nameAndColor(authorId string) (name, color string) {
	if a, err := p.authorManager.GetAuthor(authorId); err == nil && a != nil {
		if a.Name != nil {
			name = *a.Name
		}
		color = a.ColorId
	}
	return name, color
}

func (p *PadMessageHandler) sendSlidesVars(client *Client, session *ws.Session) {
	deck, head, err := p.slidesManager.Snapshot(session.PadId)
	if err != nil {
		p.Logger.Warn("deck snapshot failed: ", err)
		return
	}
	epoch, _, err := p.slidesManager.State(session.PadId)
	if err != nil {
		return
	}
	deckBytes, err := json.Marshal(deck)
	if err != nil {
		return
	}
	name, color := p.nameAndColor(session.Author)
	chatHead := -1
	if opened, err := p.padManager.GetPad(session.PadId, nil, nil); err == nil {
		chatHead = opened.ChatHead
	}
	encoded, err := json.Marshal([]any{"message", ws.SlidesVars{Type: "SLIDES_VARS", Data: ws.SlidesVarsData{
		Deck: deckBytes, Head: head, Epoch: epoch, UserId: session.Author, UserName: name, UserColor: color, ReadOnly: session.ReadOnly,
		ChatHead: chatHead, ShowChat: p.showChat}}})
	if err != nil {
		return
	}
	client.SafeSend(encoded)
}
