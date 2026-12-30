package ws

import "encoding/json"

// The slides wire mirrors the sheet wire (sheetMessages.go) with SLIDES_*
// message types: SLIDES_OP / ACCEPT_SLIDES_OP / REJECT_SLIDES_OP /
// NEW_SLIDES_OP / SLIDES_CAUGHT_UP / SLIDES_RELOAD / SLIDES_PRESENCE, and
// SLIDES_VARS as the initial state.

// SlidesOpIncoming is the client->server SLIDES_OP message:
// {"event":"message","data":{"component":"slides","type":"COLLABROOM",
// "data":{"type":"SLIDES_OP","op":<slides.Op>,"baseRev":N}}}.
type SlidesOpIncoming struct {
	Event string `json:"event"`
	Data  struct {
		Component string `json:"component"`
		Type      string `json:"type"`
		Data      struct {
			Type    string          `json:"type"`
			Op      json.RawMessage `json:"op"`
			BaseRev int             `json:"baseRev"`
		} `json:"data"`
	} `json:"data"`
}

// SlidesVars is the initial state of a deck: ["message", SlidesVars].
type SlidesVars struct {
	Type string         `json:"type"` // "SLIDES_VARS"
	Data SlidesVarsData `json:"data"`
}

type SlidesVarsData struct {
	Deck json.RawMessage `json:"deck"` // a slides.Deck
	Head int             `json:"head"`
	// Epoch counts how often the deck was replaced; a reconnecting client
	// sends it back (ClientReadyData.DeckEpoch).
	Epoch     int    `json:"epoch"`
	UserId    string `json:"userId"`
	UserName  string `json:"userName"`
	UserColor string `json:"userColor"`
	ReadOnly  bool   `json:"readonly"`
	// ChatHead is the number of the newest chat message, -1 for none.
	ChatHead int  `json:"chatHead"`
	ShowChat bool `json:"showChat"`
}

// SlidesOpResult acknowledges (ACCEPT_SLIDES_OP, NewRev) or refuses
// (REJECT_SLIDES_OP, Error) the sender's op, named by its cid.
type SlidesOpResult struct {
	Type string             `json:"type"` // "COLLABROOM"
	Data SlidesOpResultData `json:"data"`
}

type SlidesOpResultData struct {
	Type   string `json:"type"`
	NewRev int    `json:"newRev,omitempty"`
	Cid    string `json:"cid,omitempty"`
	Error  string `json:"error,omitempty"`
}

// NewSlidesOp is an op stored by someone else (or missed while away).
type NewSlidesOp struct {
	Type string          `json:"type"` // "COLLABROOM"
	Data NewSlidesOpData `json:"data"`
}

type NewSlidesOpData struct {
	Type   string          `json:"type"` // "NEW_SLIDES_OP"
	Op     json.RawMessage `json:"op"`
	NewRev int             `json:"newRev"`
	Author string          `json:"author,omitempty"`
}

// SlidesPresenceIncoming says where a client is: the slide it shows, the
// elements it has selected, the element whose text it edits.
type SlidesPresenceIncoming struct {
	Event string `json:"event"`
	Data  struct {
		Component string `json:"component"`
		Type      string `json:"type"`
		Data      struct {
			Type     string   `json:"type"` // "SLIDES_PRESENCE"
			Slide    string   `json:"slide"`
			Selected []string `json:"selected"`
			Editing  string   `json:"editing"`
		} `json:"data"`
	} `json:"data"`
}

// SlidesPresence relays a client's presence, stamped with its identity.
type SlidesPresence struct {
	Type string             `json:"type"` // "COLLABROOM"
	Data SlidesPresenceData `json:"data"`
}

type SlidesPresenceData struct {
	Type     string   `json:"type"` // "SLIDES_PRESENCE"
	UserId   string   `json:"userId"`
	Name     string   `json:"name"`
	Color    string   `json:"color"`
	Slide    string   `json:"slide"`
	Selected []string `json:"selected"`
	Editing  string   `json:"editing,omitempty"`
}
