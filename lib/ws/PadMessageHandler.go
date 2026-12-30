package ws

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ether/etherpad-go/lib/metrics"
	"github.com/ether/etherpad-go/lib/models/ws/admin"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/author"
	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/ether/etherpad-go/lib/cluster"
	db2 "github.com/ether/etherpad-go/lib/db"
	"github.com/ether/etherpad-go/lib/hooks"
	"github.com/ether/etherpad-go/lib/hooks/events"
	clientVarsModel "github.com/ether/etherpad-go/lib/models/clientVars"
	pad2 "github.com/ether/etherpad-go/lib/models/pad"
	"github.com/ether/etherpad-go/lib/models/webaccess"
	"github.com/ether/etherpad-go/lib/models/ws"
	"github.com/ether/etherpad-go/lib/pad"
	"github.com/ether/etherpad-go/lib/settings"
	"github.com/ether/etherpad-go/lib/settings/clientVars"
	"github.com/ether/etherpad-go/lib/sheetdoc"
	"github.com/ether/etherpad-go/lib/slidesdoc"
	"github.com/ether/etherpad-go/lib/utils"
	"github.com/ether/etherpad-go/lib/ws/constants"
	"go.uber.org/zap"
)

type AuthSession struct {
	PadID         string
	Token         string
	ReadOnlyPadId *string
	ReadOnly      bool
}

type SessionInfo struct {
	sessionId string
	padId     string
}

var colorRegEx *regexp.Regexp

func init() {
	colorRegEx = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
}

type Task struct {
	socket  *Client
	message ws.UserChange
}

// ChannelOperator processes USER_CHANGES.
//
// It used to start one goroutine per pad that was never stopped, so every pad
// ever edited leaked a goroutine and its channel. Now each task runs on the
// sending client's read loop while handleUserChanges holds the pad's write
// lock. That keeps commits of one client in order, serialises commits per pad
// (also against HTTP API writes, which take the same lock) and leaves nothing
// running once the pad is idle.
type ChannelOperator struct {
	handler *PadMessageHandler
}

func NewChannelOperator(p *PadMessageHandler) ChannelOperator {
	return ChannelOperator{handler: p}
}

// AddToQueue handles the task synchronously. The room argument is kept for
// compatibility; serialisation is keyed by the session's pad ID.
func (c *ChannelOperator) AddToQueue(_ string, t Task) {
	c.handler.handleUserChanges(t)
}

type PadMessageHandler struct {
	padManager      *pad.Manager
	readOnlyManager *pad.ReadOnlyManager
	authorManager   *author.Manager
	securityManager *pad.SecurityManager
	padChannels     ChannelOperator
	factory         clientVars.Factory
	SessionStore    *SessionStore
	hub             *Hub
	Logger          *zap.SugaredLogger
	hooks           *hooks.Hook
	sheetManager    *sheetdoc.Manager
	sheetChannels   SheetChannelOperator
	// sheets tracks what this instance's clients of each sheet were sent.
	sheets sheetState
	// sheetOps: session id -> the sheet op version its client understands.
	sheetOps sync.Map
	// slidesManager orders and stores the decks (document type "slides").
	slidesManager *slidesdoc.Manager
	slides        slidesState
	// showChat: the settings do not hide the chat (padOptions.showChat).
	showChat bool
	// slidesSessions: session id -> the deck it joined.
	slidesSessions sync.Map
	retention      *pad.Retention
	cluster        *clusterState
	// deletionTokens are the pads' deletion tokens.
	deletionTokens *pad.DeletionTokens
}

func NewPadMessageHandler(db db2.DataStore, hooks *hooks.Hook, padManager *pad.Manager, sessionStore *SessionStore, hub *Hub, logger *zap.SugaredLogger, uiAssets embed.FS, cfg *settings.Settings) *PadMessageHandler {
	var padMessageHandler = PadMessageHandler{
		padManager:      padManager,
		readOnlyManager: pad.NewReadOnlyManager(db),
		authorManager:   author.NewManager(db),
		securityManager: pad.NewSecurityManager(db, hooks, padManager, cfg),
		factory: clientVars.Factory{
			ReadOnlyManager: pad.NewReadOnlyManager(db),
			AuthorManager:   author.NewManager(db),
			UiAssets:        uiAssets,
		},
		SessionStore:   sessionStore,
		hub:            hub,
		Logger:         logger,
		hooks:          hooks,
		sheetManager:   sheetdoc.NewManager(db),
		slidesManager:  slidesdoc.NewManager(db),
		showChat:       cfg == nil || cfg.PadOptions.ShowChat,
		deletionTokens: pad.NewDeletionTokens(db),
	}
	padMessageHandler.padChannels = NewChannelOperator(&padMessageHandler)
	padMessageHandler.sheetChannels = NewSheetChannelOperator(&padMessageHandler)
	return &padMessageHandler
}

func (p *PadMessageHandler) SetRetention(retention *pad.Retention) {
	p.retention = retention
}

// sendDisconnectMessage tells the client to disconnect for the given reason
// (e.g. "badChangeset"), mirroring the original's
// socket.emit('message', {disconnect: reason}).
func sendDisconnectMessage(client *Client, reason string) {
	msg, _ := json.Marshal([]interface{}{"message", map[string]string{"disconnect": reason}})
	client.SafeSend(msg)
}

func (p *PadMessageHandler) handleUserChanges(task Task) {
	var wireApool = apool.NewAPool()
	var newAPool = apool.NewAPool()
	newAPool.NextNum = task.message.Data.Data.Apool.NextNum
	newAPool.NumToAttribRaw = task.message.Data.Data.Apool.NumToAttrib
	wireApool = *wireApool.FromJsonable(newAPool)
	var session = p.SessionStore.getSession(task.socket.SessionId)
	if session == nil {
		p.Logger.Infof("Session %s not found", task.socket.SessionId)
		return
	}
	// The pad this change is for is read once. Locking one pad and then
	// loading the session's pad again could write to another pad if the
	// session moved in between (upstream's crossPadWriteToctou spec).
	// A socket's messages are handled one after the other here, so that
	// cannot happen today; reading once keeps it impossible.
	padID := session.PadId
	if padID == "" {
		return
	}
	// The apply path only (to the stored revision), not the fan-out.
	stopApplyTimer := metrics.RecordChangesetApply()
	// Rebase + append + broadcast must not interleave with other writers.
	unlock, err := p.padManager.LockPad(padID)
	if err != nil {
		p.dropUnavailable(task.socket, padID, err)
		return
	}
	defer unlock()

	retrievedPad, err := p.padManager.GetPad(padID, nil, &session.Author)
	if err != nil {
		p.Logger.Warnf("Error retrieving pad %s: %v", padID, err)
		sendDisconnectMessage(task.socket, "badChangeset")
		return
	}
	checkedRep, err := changeset.CheckRep(task.message.Data.Data.Changeset)

	if err != nil {
		p.Logger.Warnf("Error checking rep of changeset %s: %v", task.message.Data.Data.Changeset, err)
		sendDisconnectMessage(task.socket, "badChangeset")
		return
	}

	unpackedChangeset, err := changeset.Unpack(*checkedRep)

	if err != nil {
		p.Logger.Warnf("Error unpacking changeset %s: %v", *checkedRep, err)
		sendDisconnectMessage(task.socket, "badChangeset")
		return
	}
	deserializedOps, errWhenDeserializing := changeset.DeserializeOps(unpackedChangeset.Ops)

	if errWhenDeserializing != nil {
		p.Logger.Warnf("Error deserializing ops of changeset %s: %v", *checkedRep, errWhenDeserializing)
		sendDisconnectMessage(task.socket, "badChangeset")
		return
	}

	for _, op := range *deserializedOps {
		// + can add text with attribs
		// = can change or add attribs
		// - can have attribs, but they are discarded and don't show up in the attribs -
		// but do show up in the pool.
		//
		// Exception for '=' ops (upstream #7430 / issue #2802): allow restoring
		// other authors' IDs on existing text so that undoing "clear authorship
		// colors" works. The foreign author must already be in the pad's pool —
		// this blocks fabricated-author injection via a '=' op.
		//
		// '+' and '-' ops are still rejected for foreign authors: '-' attribs
		// are discarded from the document but moveOpsToNewPool still adds them
		// to the pad's pool, which would bypass the '=' pool check above.
		fromString := changeset.FromString(op.Attribs, &wireApool)
		var opAuthorId = fromString.Get("author")

		if opAuthorId != nil && utf8.RuneCountInString(*opAuthorId) != 0 && *opAuthorId != session.Author {
			if op.OpCode == "=" {
				dontAdd := true
				known := retrievedPad.Pool.PutAttrib(apool.Attribute{
					Key:   "author",
					Value: *opAuthorId,
				}, &dontAdd) != -1
				if !known {
					p.Logger.Warnf("Author %s tried to set unknown author %s on existing text", session.Author, *opAuthorId)
					sendDisconnectMessage(task.socket, "badChangeset")
					return
				}
			} else {
				p.Logger.Warnf("Author %s tried to submit changes as author %s (op %s)", session.Author, *opAuthorId, op.OpCode)
				sendDisconnectMessage(task.socket, "badChangeset")
				return
			}
		}
		// Upstream #7773: reject '+' ops that do not carry the author
		// attribute. The standard JS client always tags inserts with the
		// author; rejecting unattributed inserts keeps pad.AText.Text and
		// pad.AText.Attribs in lock-step. Without this check, an insert
		// op with empty attribs grows the text without contributing
		// matching markers — clients then fail setDocAText reconciliation
		// on the next load.
		if op.OpCode == "+" && (opAuthorId == nil || *opAuthorId == "") {
			p.Logger.Warnf("Author %s submitted an insert without an author attribute in changeset %s",
				session.Author, task.message.Data.Data.Changeset)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}
		// Upstream #7773: defense-in-depth — reject any wire-borne `*N`
		// that resolves to the reserved system author. SystemAuthorId is
		// server-internal (only used when SpliceText / SetText is called
		// with an empty authorId from HTTP API or plugin paths). No
		// legitimate socket.io session ever writes as the system author,
		// so a wire op that names it is either a confused client or an
		// attempt to launder writes through a reserved attribution slot.
		if opAuthorId != nil && *opAuthorId == pad2.SystemAuthorId {
			p.Logger.Warnf("Author %s attempted to submit changes as the reserved system author %s in changeset %s",
				session.Author, *opAuthorId, task.message.Data.Data.Changeset)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}
	}

	// Rebase the client's changeset onto the head and store it. If another
	// instance on the same database stored that revision first, catch up and
	// rebase again: the change is acknowledged only once it is stored.
	var rebasedChangeset string
	var r int
	var newRev *int
	for attempt := 0; ; attempt++ {
		// The client expects every revision before its ACCEPT_COMMIT. With
		// several instances on one database, revisions stored by another
		// instance have not reached it yet: send them first.
		p.updatePadClients(retrievedPad, task.socket)
		rebasedChangeset = changeset.MoveOpsToNewPool(task.message.Data.Data.Changeset, &wireApool, &retrievedPad.Pool)
		// Upstream #7773: snapshot the post-pool-mapping form so the
		// retransmission check below recognises our changeset against the
		// stored revision form. Comparing the raw client wire against `c`
		// would miss legitimate retransmissions whenever MoveOpsToNewPool
		// renumbered a `*N` reference (e.g. `*0` -> `*1` because the pad
		// pool already had something at slot 0).
		canonicalCs := rebasedChangeset

		r = task.message.Data.Data.BaseRev
		headRev := retrievedPad.Head

		p.Logger.Debugf("Processing USER_CHANGES: baseRev=%d, headRev=%d, changeset=%s", r, headRev, task.message.Data.Data.Changeset)

		// The client's changeset might not be based on the latest revision,
		// since other Clients are sending changes at the same time.
		// Update the changeset so that it can be applied to the latest revision.
		// Load the changesets to rebase over in one query, without texts.
		var behind map[int]db2.RevisionDelta
		if r < retrievedPad.Head {
			deltas, err := retrievedPad.RevisionDeltas(r+1, retrievedPad.Head)
			if err != nil || len(deltas) != retrievedPad.Head-r {
				p.Logger.Warnf("Error retrieving revisions %d..%d: %v", r+1, retrievedPad.Head, err)
				sendDisconnectMessage(task.socket, "badChangeset")
				return
			}
			behind = make(map[int]db2.RevisionDelta, len(deltas))
			for _, d := range deltas {
				behind[d.Rev] = d
			}
		}
		for r < retrievedPad.Head {
			r++
			revisionPad, ok := behind[r]
			if !ok {
				p.Logger.Warnf("Error retrieving revision %d", r)
				sendDisconnectMessage(task.socket, "badChangeset")
				return
			}

			// Stored revisions have their multi-line keeps and deletes split
			// at line boundaries (below), so a retried edit in the original
			// form must still match, or it would be applied twice.
			if revisionPad.AuthorId != nil && *revisionPad.AuthorId == session.Author && changeset.EqualIgnoringLineSplits(canonicalCs, revisionPad.Changeset) {
				// Assume this is a retransmission of an already applied changeset.
				unpackedChangeset, err = changeset.Unpack(canonicalCs)
				if err != nil {
					p.Logger.Warnf("Error unpacking changeset: %v", err)
					sendDisconnectMessage(task.socket, "badChangeset")
					return
				}
				rebasedChangeset = changeset.Identity(unpackedChangeset.OldLen)
			}
			// At this point, both "c" (from the pad) and "changeset" (from the
			// client) are relative to revision r - 1. The follow function
			// rebases "changeset" so that it is relative to revision r
			// and can be applied after "c".
			optRebasedChangeset, err := changeset.Follow(revisionPad.Changeset, rebasedChangeset, false, &retrievedPad.Pool)
			if err != nil {
				p.Logger.Warnf("Error rebasing changeset at rev %d: %v for %s", r, err, retrievedPad.Id)
				sendDisconnectMessage(task.socket, "badChangeset")
				return
			}
			rebasedChangeset = *optRebasedChangeset
		}

		p.Logger.Debugf("After rebasing: rebasedChangeset=%s", rebasedChangeset)

		prevText := retrievedPad.Text()
		oldLen, err := changeset.OldLen(rebasedChangeset)

		if err != nil {
			p.Logger.Warnf("Error retrieving old len from changeset: %v", err)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}

		if *oldLen != utf8.RuneCountInString(prevText) {
			p.Logger.Warnf("Can't apply changeset to pad text: oldLen=%d, prevTextLen=%d, baseRev=%d, headRev=%d",
				*oldLen, utf8.RuneCountInString(prevText), r, retrievedPad.Head)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}

		// Upstream #7773: defensive — reject any rebased changeset whose
		// application would leave the pad text not ending with '\n'.
		// Previously the server silently appended a separate correction
		// revision; that worked for the stored pad but the FIRST broadcast
		// (the malformed user revision) reached browsers BEFORE the
		// correction did, and the browser's line assembler asserts on a doc
		// that doesn't end with '\n', taking the session out. Refuse —
		// clients must always preserve the trailing-newline invariant.
		projectedText, projectErr := changeset.ApplyToText(rebasedChangeset, prevText)
		if projectErr != nil {
			p.Logger.Warnf("Error projecting changeset application: %v", projectErr)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}
		if projectedText == nil || !strings.HasSuffix(*projectedText, "\n") {
			var projLen int
			if projectedText != nil {
				projLen = utf8.RuneCountInString(*projectedText)
			}
			p.Logger.Warnf("Rejected USER_CHANGES whose application would leave the pad without a trailing '\\n' (length %d). Every USER_CHANGES must preserve the \"doc ends with \\n\" invariant.", projLen)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}

		// ApplyToText only counts newlines per op. A multi-line keep or
		// delete that ends mid-line is accepted by it but misapplied by the
		// browsers, which apply changesets line by line: everyone watching
		// would see other text than is stored (etherpad-lite #8495). Store
		// and send the line-split form.
		if split, splitErr := changeset.SplitOpsAtLineBoundaries(rebasedChangeset, prevText); splitErr == nil {
			rebasedChangeset = split
		} else {
			p.Logger.Warnf("Error splitting changeset at line boundaries: %v", splitErr)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}

		newRev, err = retrievedPad.AppendRevision(rebasedChangeset, &session.Author)
		if errors.Is(err, db2.ErrConflict) && attempt < 5 {
			p.Logger.Warnf("Revision of pad %s was stored by another instance; catching up", retrievedPad.Id)
			if rerr := retrievedPad.Refresh(); rerr != nil {
				p.Logger.Errorf("Error catching up pad %s: %v", retrievedPad.Id, rerr)
				sendDisconnectMessage(task.socket, "badChangeset")
				return
			}
			continue
		}
		if err != nil {
			p.Logger.Errorf("Error appending revision: %v", err)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}
		break
	}
	// The head revision will either stay the same or increase by 1 depending on whether the
	// changeset has a net effect.
	var rangeForRevs = make([]int, 2)
	rangeForRevs[0] = r
	rangeForRevs[1] = r + 1

	if !slices.Contains(rangeForRevs, *newRev) {
		p.Logger.Warnf("Head revision after appending changeset is unexpected. Expected: %v, Got: %d", rangeForRevs, *newRev)
		sendDisconnectMessage(task.socket, "badChangeset")
		return
	}
	finalRev := *newRev
	stopApplyTimer()

	// Mirror the original's _correctMarkersInPad: if the accepted revision
	// left line markers (e.g. list bullets) that are not at the start of a
	// line, append a correction revision that removes them. The correction
	// is broadcast via UpdatePadClients below; ACCEPT_COMMIT still carries
	// the user's own revision number.
	if correction := p.correctMarkersInPad(retrievedPad.AText, retrievedPad.Pool); correction != nil {
		if _, err := retrievedPad.AppendRevision(*correction, &session.Author); err != nil {
			p.Logger.Errorf("Error appending marker-correction revision: %v", err)
		}
	}

	// The client assumes that ACCEPT_COMMIT and NEW_CHANGES messages arrive in order. Make sure we
	// have already sent any previous ACCEPT_COMMIT and NEW_CHANGES messages.
	var arr = make([]interface{}, 2)
	arr[0] = "message"
	arr[1] = AcceptCommitMessage{
		Type: "COLLABROOM",
		Data: AcceptCommitData{
			Type:   "ACCEPT_COMMIT",
			NewRev: finalRev,
		},
	}
	var bytes, _ = json.Marshal(arr)
	task.socket.SafeSend(bytes)

	session.Revision = finalRev

	if finalRev != r {
		optTime, err := retrievedPad.GetRevisionDate(finalRev)
		if err != nil {
			p.Logger.Warnf("Error retrieving revision date: %v", err)
			sendDisconnectMessage(task.socket, "badChangeset")
			return
		}
		session.Time = *optTime
	}
	p.UpdatePadClients(retrievedPad)
}

func (p *PadMessageHandler) ComposePadChangesets(retrievedPad *pad2.Pad, startNum int, endNum int) (string, error) {
	headRev := retrievedPad.Head

	endNum = int(math.Min(float64(endNum), float64(headRev+1)))
	startNum = int(math.Max(float64(startNum), 0))

	changesetsNeeded := make([]int, 0)
	for i := startNum; i < endNum; i++ {
		changesetsNeeded = append(changesetsNeeded, i)
	}

	requiredChangesets, err := retrievedPad.GetRevisions(changesetsNeeded[0], changesetsNeeded[len(changesetsNeeded)-1])
	if err != nil {
		p.Logger.Warnf("Error retrieving required changesets: %v", err)
		return "", err
	}
	startChangeset := (*requiredChangesets)[startNum].Changeset
	padPool := retrievedPad.Pool
	for r := startNum + 1; r < endNum; r++ {
		cs := (*requiredChangesets)[r]
		optStartChangeset, err := changeset.Compose(startChangeset, cs.Changeset, &padPool)
		if err != nil {
			p.Logger.Warn("Error composing changesets", err)
			return "", err
		}
		startChangeset = *optStartChangeset
	}
	return startChangeset, nil
}

func (p *PadMessageHandler) HandleMessage(message any, client *Client, retrievedSettings *settings.Settings, logger *zap.SugaredLogger) {
	var isSessionInfo = p.SessionStore.hasSession(client.SessionId)

	if !isSessionInfo {
		p.Logger.Warnf("No session info for client session ID: %s", client.SessionId)
		return
	}

	castedMessage, ok := message.(ws.ClientReady)
	var thisSession = p.SessionStore.getSession(client.SessionId)

	if ok {
		// Upstream #7045 / #7755: resolve the integrator-set sessionID
		// preferring the value read from the socket.io handshake Cookie
		// header (which now allows the cookie to be HttpOnly). Fall back
		// to the deprecated CLIENT_READY message field for legacy
		// clients, and emit a one-time deprecation warning per socket.
		resolvedSessionID := client.IntegratorSessionID
		if resolvedSessionID == "" && castedMessage.Data.SessionID != "" {
			resolvedSessionID = castedMessage.Data.SessionID
			if !client.legacySessionIdWarned {
				p.Logger.Warn("client sent sessionID via CLIENT_READY message; integrators should " +
					"set the sessionID cookie as HttpOnly (upstream #7045). The in-message " +
					"field is deprecated and will be removed in a future release.")
				client.legacySessionIdWarned = true
			}
		}
		// A connection without a token gets a fresh one for this session only;
		// passing "" on would map every such connection to one shared author
		// (GHSA-746x-9w89-7xv6). It is stored in the session so later
		// messages of this connection resolve to the same author.
		// The HttpOnly cookie of the handshake is the author's token; the
		// token in the message is only used by older clients.
		resolvedToken := castedMessage.Data.Token
		if client.CookieToken != "" {
			resolvedToken = client.CookieToken
		}
		if resolvedToken == "" {
			resolvedToken = utils.GenerateAuthorToken()
		}
		// The new session is staged here and stored only once access to its
		// pad is granted (etherpad-lite #8458): a CLIENT_READY for a pad the
		// client may not open must not replace the session of the pad it
		// has joined, nor leave it pointing at the refused pad.
		staged := &ws.Session{Auth: &ws.SessionAuth{
			Token:               resolvedToken,
			PadId:               castedMessage.Data.PadID,
			SessionId:           client.SessionId,
			IntegratorSessionID: resolvedSessionID,
		}}
		exists, err := p.padManager.DoesPadExist(staged.Auth.PadId)

		if err != nil {
			p.Logger.Warnf("Error checking if pad exists: %v", err)
			return
		}

		if !*exists {
			var padId, err = p.padManager.SanitizePadId(castedMessage.Data.PadID)

			if err != nil {
				p.Logger.Warnf("Error sanitizing pad ID: %v", err)
				return
			}
			// The pad that opens (and whose access is checked) is the
			// sanitized one: "foo bar" opens "foo_bar", and with
			// lowerCasePadIds "Foo" opens "foo".
			staged.Auth.PadId = padId
		}

		padIds, err := p.readOnlyManager.GetIds(&staged.Auth.PadId)
		if err != nil {
			p.Logger.Warnf("Error retrieving read-only pad IDs: %v", err)
			return
		}
		staged.PadId, staged.ReadOnlyPadId, staged.ReadOnly = padIds.PadId, padIds.ReadOnlyPadId, padIds.ReadOnly
		thisSession = staged
	}

	var auth = thisSession.Auth

	if auth == nil {
		p.Logger.Warn("pre-CLIENT_READY message from IP " + retrievedSettings.LogIP(client.ClientIP))
		return
	}

	var user *webaccess.SocketClientRequest
	if client.WebAccessUser != nil {
		var okConv bool
		user, okConv = client.WebAccessUser.(*webaccess.SocketClientRequest)
		if !okConv {
			user = nil
		}
	}

	// Upstream #7045 / #7755: use the integrator-supplied sessionID (read
	// from the handshake cookie or, deprecated, the CLIENT_READY message
	// field) for group-session author lookup. auth.SessionId is the WS
	// connection ID — passing it here was historically a bug.
	var sessionCookie *string
	if auth.IntegratorSessionID != "" {
		sessionCookie = &auth.IntegratorSessionID
	}
	var grantedAccess, err = p.securityManager.CheckAccess(&auth.PadId, sessionCookie, &auth.Token, user)

	if err != nil {
		// The client shows its "permission denied" page for "deny", as with
		// etherpad-lite; the reason only goes to the log.
		var arr = make([]interface{}, 2)
		arr[0] = "message"
		arr[1] = AccessStatusMessage{
			AccessStatus: "deny",
		}
		var messageToSend, _ = json.Marshal(arr)

		client.SafeSend(messageToSend)
		p.Logger.Warn("Error checking access", err.Error())
		return
	}

	// CLIENT_READY: access is granted, the staged session becomes the
	// socket's session.
	if ok && !p.SessionStore.replaceSession(client.SessionId, thisSession) {
		p.Logger.Warn("Client disconnected")
		return
	}

	if thisSession.Author != "" && thisSession.Author != grantedAccess.AuthorId {
		var arr = make([]interface{}, 2)
		arr[0] = "message"
		arr[1] = UserDupMessage{
			Disconnect: "rejected",
		}
		var encoded, _ = json.Marshal(arr)
		client.SafeSend(encoded)
		return
	}

	// Other goroutines read the session; only write when it changes.
	if thisSession.Author != grantedAccess.AuthorId {
		thisSession.Author = grantedAccess.AuthorId
	}

	// A user who may only read this pad (authorize level "readOnly" or
	// settings.users[...].readOnly) gets a read-only session, as with a
	// read-only link (etherpad-lite: padIds.readonly || !userCanModify).
	if ok && !thisSession.ReadOnly && !pad.UserCanModify(&auth.PadId, user, *p.readOnlyManager, retrievedSettings) {
		p.SessionStore.setReadOnly(client.SessionId)
		thisSession = p.SessionStore.getSession(client.SessionId)
		if thisSession == nil {
			return
		}
	}

	var readonly = thisSession.ReadOnly
	var thisSessionNewRetrieved = p.SessionStore.getSession(client.SessionId)
	if thisSessionNewRetrieved == nil {
		p.Logger.Warn("Client disconnected")
		return
	}

	// handleMessage fires for every message type, including CLIENT_READY (whose
	// session bootstrap above has already run). Dropping a CLIENT_READY therefore
	// leaves the session half-initialised (auth/padId set, but no CLIENT_VARS
	// sent) — matching the general message-interceptor semantics of the original.
	hmCtx := &events.HandleMessageContext{
		Message:  message,
		Client:   client,
		PadId:    thisSessionNewRetrieved.PadId,
		AuthorId: thisSessionNewRetrieved.Author,
	}
	p.hooks.ExecuteHandleMessageHooks(hmCtx)
	if hmCtx.Dropped() {
		return
	}

	switch expectedType := message.(type) {
	case ws.ClientReady:
		{
			p.HandleClientReadyMessage(expectedType, client, thisSessionNewRetrieved, retrievedSettings, logger)
			return
		}
	case ws.ChangesetReq:
		{
			p.HandleChangesetRequest(client, expectedType)
		}
	case ws.ChatMessage:
		{
			chatMessage := ws.FromObject(expectedType.Data.Data.Message)
			var currMillis = time.Now().UnixMilli()
			chatMessage.Time = &currMillis
			chatMessage.AuthorId = &thisSession.Author
			p.SendChatMessageToPadClients(thisSession, chatMessage)
		}
	case ws.UserChange:
		{
			if readonly {
				secCtx := &events.HandleMessageSecurityContext{
					Message:  expectedType,
					PadId:    thisSessionNewRetrieved.PadId,
					AuthorId: thisSessionNewRetrieved.Author,
				}
				p.hooks.ExecuteHandleMessageSecurityHooks(secCtx)
				if !secCtx.WriteAccessGranted() {
					p.Logger.Warn("write attempt on read-only pad")
					return
				}
			}

			p.padChannels.AddToQueue(client.Room, Task{
				message: expectedType,
				socket:  client,
			})
		}
	case SavedRevision:
		{
			sess := p.SessionStore.getSession(client.SessionId)
			if sess == nil {
				p.Logger.Errorf("Session not found for saved revision")
				return
			}
			unlock, err := p.padManager.LockPad(sess.PadId)
			if err != nil {
				p.Logger.Errorf("Saved revision not stored: %v", err)
				return
			}
			defer unlock()
			foundPad, err := p.padManager.GetPad(sess.PadId, nil, nil)
			if err != nil {
				p.Logger.Errorf("Error retrieving pad for saved revision: %v", err)
				return
			}
			p.HandleSavedRevisionMessage(foundPad, sess.Author)
		}
	case ws.ClientMessage:
		{
			p.HandleClientMessage(expectedType, client, thisSession, retrievedSettings)
		}
	case ws.GetChatMessages:
		{
			if expectedType.Data.Data.Start < 0 {
				p.Logger.Warn("Invalid start for chat messages")
				return
			}

			if expectedType.Data.Data.End < 0 {
				p.Logger.Warn("Invalid end for chat messages")
				return
			}

			var count = expectedType.Data.Data.End - expectedType.Data.Data.Start
			if count < 0 || count > 100 {
				p.Logger.Warn("End must be greater than start for chat messages and no more than 100 messages can be requested at once")
				return
			}

			retrievedPad, err := p.padManager.GetPad(thisSession.PadId, nil, &thisSession.Author)
			if err != nil {
				p.Logger.Warn("Error retrieving pad for chat messages", err)
				return
			}
			chatMessages, err := retrievedPad.GetChatMessages(expectedType.Data.Data.Start, expectedType.Data.Data.End)
			if err != nil {
				p.Logger.Warn("Error retrieving chat messages", err)
				return
			}

			var convertedMessages = make([]ws.ChatMessageSendData, 0, len(*chatMessages))
			for _, msg := range *chatMessages {
				convertedMessages = append(convertedMessages, ws.ChatMessageSendData{
					Num:      &msg.Head,
					Time:     msg.Time,
					Text:     msg.Message,
					UserId:   msg.AuthorId,
					UserName: nil,
				})
				if msg.DisplayName != nil && *msg.DisplayName != "" {
					convertedMessages[len(convertedMessages)-1].UserName = msg.DisplayName
				}
			}

			var arr = make([]interface{}, 2)
			arr[0] = "message"
			arr[1] = ws.GetChatMessagesResponse{
				Type: "COLLABROOM",
				Data: struct {
					Type     string                   `json:"type"`
					Messages []ws.ChatMessageSendData `json:"messages"`
				}{Type: "CHAT_MESSAGES", Messages: convertedMessages},
			}
			var marshalled, _ = json.Marshal(arr)
			client.SafeSend(marshalled)
		}
	case UserInfoUpdate:
		{
			p.HandleUserInfoUpdate(expectedType, client)
		}
	case PadDelete:
		{
			p.HandlePadDelete(client, expectedType, retrievedSettings)
		}
	default:
		p.Logger.Warn("Unknown message type received")
	}
}

func (p *PadMessageHandler) HandleChangesetRequest(socket *Client, message ws.ChangesetReq) {
	if (message.Data.Data.Granularity <= 0) || (message.Data.Data.Start < 0) {
		p.Logger.Warn("Invalid changeset request parameters")
		return
	}
	start, err := utils.CheckValidRev(strconv.Itoa(int(message.Data.Data.Start)))
	if err != nil {
		p.Logger.Warn("Error checking valid rev for changeset request", err)
		return
	}
	if message.Data.Data.RequestID == nil {
		p.Logger.Warn("Invalid request ID for changeset request")
		return
	}

	startRev := *start

	end := startRev + (message.Data.Data.Granularity * 100)
	session := p.SessionStore.getSession(socket.SessionId)
	if session == nil {
		p.Logger.Warn("Session not found for changeset request")
		return
	}
	unlock, err := p.padManager.RLockPad(session.PadId)
	if err != nil {
		p.Logger.Warn("Changeset request not answered: ", err)
		return
	}
	defer unlock()

	retrievedPad, err := p.padManager.GetPad(session.PadId, nil, &session.Author)
	if err != nil {
		p.Logger.Warn("Error retrieving pad for changeset request", err)
		return
	}
	headRev := retrievedPad.Head
	if startRev > headRev {
		startRev = headRev
	}

	data, err := p.getChangesetInfo(*retrievedPad, startRev, end, message.Data.Data.Granularity)
	if err != nil {
		p.Logger.Warn("Error getting changeset info for changeset request", err)
		return
	}

	var arr = make([]interface{}, 2)
	arr[0] = "message"
	data.RequestId = message.Data.Data.RequestID

	messageToSend := ChangesetResponse{
		Type: "CHANGESET_REQ",
		Data: *data,
	}

	arr[1] = messageToSend
	encoded, err := json.Marshal(arr)
	if err != nil {
		p.Logger.Warn("Error marshalling changeset response", err)
		return
	}

	socket.SafeSend(encoded)
}

func (p *PadMessageHandler) composePadChangesets(retrievedPad *pad2.Pad, start int, end int) (string, error) {
	// fetch all changesets we need
	var headNum = retrievedPad.Head
	endNum := math.Min(float64(end), float64(headNum+1))
	startNum := math.Max(float64(start), 0)

	var changesets = make([]string, 0)
	for i := int(startNum); i < int(endNum); i++ {
		nthChangeset, err := retrievedPad.GetRevisionChangeset(i)
		if err != nil {
			return "", fmt.Errorf("error retrieving changeset for revision %d: %v", i, err)
		}
		changesets = append(changesets, *nthChangeset)
	}

	startChangeset := changesets[0]
	for i := 1; i < len(changesets); i++ {
		startChangesetVar, err := changeset.Compose(startChangeset, changesets[i], &retrievedPad.Pool)
		if err != nil {
			return "", fmt.Errorf("error composing changesets: %v", err)
		}
		startChangeset = *startChangesetVar
	}
	return startChangeset, nil
}

type LineChange struct {
	Alines    []string
	TextLines []string
}

func getPadLines(retrievedPad *pad2.Pad, revNum int) (*LineChange, error) {
	var atext *apool.AText

	if revNum >= 0 {
		atext = retrievedPad.GetInternalRevisionAText(revNum)
	} else {
		replacementAText := changeset.MakeAText("\n", nil)
		atext = &replacementAText
	}

	if atext == nil {
		return nil, fmt.Errorf("could not retrieve atext for revision %d", revNum)
	}

	alines, err := changeset.SplitAttributionLines(atext.Attribs, atext.Text)
	if err != nil {
		return nil, fmt.Errorf("error splitting attribution lines: %v", err)
	}

	return &LineChange{
		TextLines: changeset.SplitTextLines(atext.Text),
		Alines:    alines,
	}, nil
}

func (p *PadMessageHandler) getChangesetInfo(retrievedPad pad2.Pad, startNum int, endNum int, granularity int) (*ChangesetInfo, error) {
	headRevision := retrievedPad.Head

	if endNum > headRevision+1 {
		endNum = headRevision + 1
	}
	endFloat := math.Floor(float64(endNum)/float64(granularity)) * float64(granularity)
	if endFloat >= math.MaxInt64 || endFloat <= math.MinInt64 {
		fmt.Println("f64 is out of int64 range.")
		return nil, errors.New("endNum value out of range")
	}

	endNum = int(endFloat)

	type CompositeChangesetInfo struct {
		Start int
		End   int
	}

	compositesChangesetNeeded := make([]CompositeChangesetInfo, 0)
	revTimesNeeded := make([]int64, 0)

	for start := startNum; start < endNum; start += granularity {
		endVar := start + granularity

		compositesChangesetNeeded = append(compositesChangesetNeeded, CompositeChangesetInfo{
			Start: start,
			End:   endVar,
		})

		// t1
		if start == 0 {
			revTimesNeeded = append(revTimesNeeded, 0)
		} else {
			revTimesNeeded = append(revTimesNeeded, int64(start-1))
		}

		// t2
		revTimesNeeded = append(revTimesNeeded, int64(endVar-1))
	}

	composedChangesets := make(map[string]string)

	revisionDate := make(map[int64]int64)

	lines, err := getPadLines(&retrievedPad, startNum-1)
	if err != nil {
		p.Logger.Warn("Error getting pad lines", err)
		return nil, err
	}

	for _, composeNeeded := range compositesChangesetNeeded {
		changesetComposed, err := p.composePadChangesets(&retrievedPad, composeNeeded.Start, composeNeeded.End)
		if err != nil {
			p.Logger.Warn("Error composing pad changesets", err)
			return nil, err
		}
		composedChangesets[fmt.Sprintf("%d/%d", composeNeeded.Start, composeNeeded.End)] = changesetComposed
	}

	for _, revTimeNeeded := range revTimesNeeded {
		revTime, _ := retrievedPad.GetRevisionDate(int(revTimeNeeded))
		revisionDate[revTimeNeeded] = *revTime
	}

	timeDeltas := make([]int64, 0)
	forwardChangesets := make([]string, 0)
	backwardChangesets := make([]string, 0)
	createdApool := apool.NewAPool()

	for compositeStart := startNum; compositeStart < endNum; compositeStart += granularity {
		compositeEnd := compositeStart + granularity
		if compositeEnd > endNum || compositeEnd > headRevision+1 {
			break
		}
		forwards := composedChangesets[fmt.Sprintf("%d/%d", compositeStart, compositeEnd)]
		backwards, err := changeset.Inverse(forwards, lines.TextLines, lines.Alines, &retrievedPad.Pool)
		if err != nil {
			p.Logger.Warn("Error getting inverse changeset", err)
			return nil, err
		}

		// Snapshot pre-forward text so we can verify that `backwards` truly inverts
		// `forwards`. This surfaces the exact revision range responsible for the
		// client-side "line count mismatch when composing changesets A*B"
		// assertion, which fires when a server-generated '=' op is missing its
		// |N line count prefix.
		preForwardLines := make([]string, len(lines.TextLines))
		copy(preForwardLines, lines.TextLines)

		if err := changeset.MutateAttributionLines(forwards, &lines.Alines, &retrievedPad.Pool); err != nil {
			p.Logger.Warn("Error mutating attribution lines", err)
			return nil, err
		}
		if err := changeset.MutateTextLines(forwards, &lines.TextLines); err != nil {
			p.Logger.Warn("Error mutating text lines", err)
			return nil, err
		}

		forwards2 := changeset.MoveOpsToNewPool(forwards, &retrievedPad.Pool, &createdApool)
		backwards2 := changeset.MoveOpsToNewPool(*backwards, &retrievedPad.Pool, &createdApool)

		if err := changeset.ValidateWellFormed(forwards2); err != nil {
			p.Logger.Errorf("malformed forwards changeset for pad %s revs %d/%d: %v\n  forwards: %s",
				retrievedPad.Id, compositeStart, compositeEnd, err, forwards2)
		}
		if err := changeset.ValidateWellFormed(backwards2); err != nil {
			p.Logger.Errorf("malformed backwards changeset for pad %s revs %d/%d: %v\n  backwards: %s",
				retrievedPad.Id, compositeStart, compositeEnd, err, backwards2)
		}
		if err := changeset.ValidateRoundTrip(*backwards, lines.TextLines, preForwardLines); err != nil {
			p.Logger.Errorf("backwards changeset does not invert forwards for pad %s revs %d/%d: %v\n  forwards:  %s\n  backwards: %s",
				retrievedPad.Id, compositeStart, compositeEnd, err, forwards, *backwards)
		}

		var t1 int64
		var t2 int64
		if compositeStart == 0 {
			t1 = revisionDate[0]
		} else {
			t1 = revisionDate[int64(compositeStart-1)]
		}

		t2 = revisionDate[int64(compositeEnd-1)]

		timeDeltas = append(timeDeltas, t2-t1)
		forwardChangesets = append(forwardChangesets, forwards2)
		backwardChangesets = append(backwardChangesets, backwards2)
	}

	return &ChangesetInfo{
		ForwardsChangesets:  forwardChangesets,
		BackwardsChangesets: backwardChangesets,
		APool:               createdApool.ToJsonable(),
		ActualEndNum:        endNum,
		TimeDeltas:          timeDeltas,
		Start:               startNum,
		Granularity:         granularity,
	}, nil
}

func (p *PadMessageHandler) SendChatMessageToPadClients(session *ws.Session, chatMessage ws.ChatMessageData) {
	if err := p.AppendChat(session.PadId, chatMessage); err != nil {
		p.Logger.Warn("Chat message not stored: ", err)
	}
}

// ErrChatDropped: a chatNewMessage hook dropped the message.
var ErrChatDropped = errors.New("the message was dropped by a plugin")

// ErrNoPad: the pad of a chat message does not exist (any more).
var ErrNoPad = errors.New("the pad does not exist")

// AppendChat stores a chat message of padID and sends it to the pad's
// clients on every instance, as one written in the pad. It runs the
// chatNewMessage hooks and takes the pad's lock itself.
func (p *PadMessageHandler) AppendChat(padID string, chatMessage ws.ChatMessageData) error {
	session := &ws.Session{PadId: padID}
	var chatAuthorId string
	if chatMessage.AuthorId != nil {
		chatAuthorId = *chatMessage.AuthorId
	}
	text := chatMessage.Text
	cmCtx := &events.ChatNewMessageContext{
		Message:  chatMessage,
		Text:     &text,
		PadId:    session.PadId,
		AuthorId: chatAuthorId,
	}
	// The pad for the hooks, loaded only if it exists, under its read
	// lock: GetPad would create a pad that was deleted meanwhile.
	runlock, err := p.padManager.RLockPad(session.PadId)
	if err != nil {
		return err
	}
	exists, err := p.padManager.DoesPadExist(session.PadId)
	if err == nil && *exists {
		if hookPad, err := p.padManager.GetPad(session.PadId, nil, nil); err == nil {
			cmCtx.Pad = hookPad
		}
	}
	runlock()
	if err != nil {
		return err
	}
	if !*exists {
		return ErrNoPad
	}
	p.hooks.ExecuteChatNewMessageHooks(cmCtx)
	if cmCtx.Dropped() {
		return ErrChatDropped
	}
	// A hook may reassign ctx.Text; guard against a plugin setting it to nil
	// (the documented way to suppress is DropMessage()). Keep the original text.
	if cmCtx.Text != nil {
		chatMessage.Text = *cmCtx.Text
	} else {
		p.Logger.Warn("chatNewMessage hook set Text to nil; keeping original chat text")
	}

	unlock, err := p.padManager.LockPad(session.PadId)
	if err != nil {
		return err
	}
	defer unlock()
	// An erased author's session that was still connected must not tie new
	// chat to the author again. Checked under the pad lock, which erasing
	// the author's chat also takes per pad.
	if chatMessage.AuthorId != nil && p.authorManager.IsErased(*chatMessage.AuthorId) {
		p.disconnectAuthorLocal(*chatMessage.AuthorId)
		return errors.New("the author was erased")
	}
	// Never a chat message that brings a deleted pad back.
	if exists, err := p.padManager.DoesPadExist(session.PadId); err != nil {
		return err
	} else if !*exists {
		return ErrNoPad
	}
	retrievedPad, err := p.padManager.GetPad(session.PadId, nil, chatMessage.AuthorId)
	if err != nil {
		return fmt.Errorf("retrieving the pad: %w", err)
	}
	// pad.appendChatMessage() ignores the displayName property so we don't need to wait for
	// authorManager.getAuthorName() to resolve before saving the message to the database.
	stored, err := retrievedPad.AppendChatMessage(chatMessage.AuthorId, *chatMessage.Time, chatMessage.Text)
	if err != nil {
		return fmt.Errorf("appending the message: %w", err)
	}
	num := *stored
	authorName, err := p.authorManager.GetAuthorName(*chatMessage.AuthorId)
	if err != nil {
		p.Logger.Warn("Error retrieving author name for chat message", err)
	}
	if authorName != nil && *authorName != "" {
		chatMessage.DisplayName = authorName
	}
	var arr = make([]interface{}, 2)
	arr[0] = "message"
	arr[1] = ws.ChatBroadCastMessage{
		Type: "COLLABROOM",
		Data: struct {
			Type    string                  `json:"type"`
			Message ws.ChatMessageSendEvent `json:"message"`
		}{Type: "CHAT_MESSAGE", Message: ws.ChatMessageSendEvent{
			Num:      &num,
			Time:     chatMessage.Time,
			Text:     chatMessage.Text,
			UserId:   chatMessage.AuthorId,
			UserName: chatMessage.DisplayName,
		},
		},
	}

	var marshalledMessage, _ = json.Marshal(arr)
	p.broadcastToRoom(session.PadId, marshalledMessage, "")
	metrics.RecordSocketEmit("CHAT_MESSAGE")
	return nil
}

// BroadcastSystemChatToRoom sends a chat message to all clients in a pad room without saving to the database.
// The message map is sent as-is inside a CHAT_MESSAGE COLLABROOM event.
func (p *PadMessageHandler) BroadcastSystemChatToRoom(padId string, message map[string]any) {
	var arr = make([]interface{}, 2)
	arr[0] = "message"
	arr[1] = map[string]any{
		"type": "COLLABROOM",
		"data": map[string]any{
			"type":    "CHAT_MESSAGE",
			"message": message,
		},
	}
	var marshalled, _ = json.Marshal(arr)
	p.broadcastToRoom(padId, marshalled, "")
	metrics.RecordSocketEmit("CHAT_MESSAGE")
}

// setDeletionClientVars fills the pad-deletion fields of CLIENT_VARS like
// etherpad-lite. The creator gets a deletion token (once) unless they do not
// need one: when everyone may delete, or when their identity is durable (an
// authenticated user mapped to a stable author by a getAuthorId hook), since
// only then does being the creator survive a cleared cookie or another device.
func (p *PadMessageHandler) setDeletionClientVars(cv *clientVarsModel.ClientVars, retrievedPad *pad2.Pad, session *ws.Session, client *Client, cfg *settings.Settings) {
	isCreator := false
	if !session.ReadOnly {
		if creator, err := retrievedPad.GetRevisionAuthor(0); err == nil && creator != nil {
			isCreator = *creator == session.Author
		}
	}
	durable := false
	if user, ok := client.WebAccessUser.(*webaccess.SocketClientRequest); ok && user != nil && user.Username != nil && *user.Username != "" {
		durable = p.hooks.Has(hooks.GetAuthorIdString)
	}
	cv.CanDeleteWithoutToken = cfg.AllowPadDeletionByAllUsers || durable
	cv.CanDeletePad = !session.ReadOnly && (isCreator || cfg.AllowPadDeletionByAllUsers)
	cv.SuppressPadDeletionTokenModal = cfg.SuppressPadDeletionTokenModal
	cv.PadDeletionToken = nil
	if isCreator && !cv.CanDeleteWithoutToken {
		token, err := p.deletionTokens.CreateIfAbsent(retrievedPad.Id)
		if err != nil {
			p.Logger.Warnf("Creating the deletion token of pad %s: %v", retrievedPad.Id, err)
		}
		cv.PadDeletionToken = token
	}
}

// HandlePadDelete deletes the pad the session is on, like etherpad-lite's
// handlePadDelete: allowed for the creator, for anyone with the pad's
// deletion token, and, with allowPadDeletionByAllUsers, for anyone who can
// edit it. A supplied token must be valid; read-only sessions can only
// delete with a token.
func (p *PadMessageHandler) HandlePadDelete(client *Client, padDeleteMessage PadDelete, cfg *settings.Settings) {
	var session = p.SessionStore.getSession(client.SessionId)

	if session == nil || session.Author == "" || session.PadId == "" {
		p.Logger.Warn("Session not ready")
		return
	}
	// A read-only client knows its pad only by the read-only id.
	if session.ReadOnly && padDeleteMessage.Data.PadID == session.ReadOnlyPadId && session.ReadOnlyPadId != "" {
		padDeleteMessage.Data.PadID = session.PadId
	}
	if padDeleteMessage.Data.PadID != session.PadId {
		p.Logger.Warnf("Refusing to delete pad %s from a session on pad %s", padDeleteMessage.Data.PadID, session.PadId)
		return
	}

	unlock, err := p.padManager.LockPad(padDeleteMessage.Data.PadID)
	if err != nil {
		p.Logger.Warn("Pad not deleted: ", err)
		return
	}
	defer unlock()
	retrievedPad, err := p.padManager.DoesPadExist(padDeleteMessage.Data.PadID)
	if err != nil {
		return
	}
	if !*retrievedPad {
		p.Logger.Warn("Pad does not exist")
		return
	}
	retrievedPadObj, err := p.padManager.GetPad(padDeleteMessage.Data.PadID, nil, nil)
	if err != nil {
		p.Logger.Warn("Error retrieving pad")
		return
	}
	firstContributor, err := retrievedPadObj.GetRevisionAuthor(0)
	if err != nil {
		p.Logger.Warn("Error retrieving first contributor")
		return
	}
	isCreator := firstContributor != nil && *firstContributor == session.Author
	token := padDeleteMessage.Data.DeletionToken
	tokenSupplied := token != ""
	tokenOk := tokenSupplied && p.deletionTokens.IsValid(retrievedPadObj.Id, token)
	writable := !session.ReadOnly
	creatorOk := !tokenSupplied && isCreator && writable
	flagOk := !tokenSupplied && !isCreator && cfg != nil && cfg.AllowPadDeletionByAllUsers && writable

	if !creatorOk && !tokenOk && !flagOk {
		key := "pad.deletionToken.notCreator"
		if tokenSupplied {
			key = "pad.deletionToken.invalid"
		}
		sendShoutKey(client, key)
		return
	}

	err = p.DeletePad(retrievedPadObj.Id)
	if err != nil {
		p.Logger.Warn("Error deleting pad", err)
		return
	}
}

func (p *PadMessageHandler) DeletePad(padId string) error {
	retrievedPad, err := p.padManager.DoesPadExist(padId)
	if err != nil {
		return err
	}
	if !*retrievedPad {
		return errors.New(constants.ErrorPadDoesNotExist)
	}
	retrievedPadObj, err := p.padManager.GetPad(padId, nil, nil)
	if err != nil {
		// A pad that cannot be loaded (damaged, or an id that is no longer
		// valid) must still be deletable from the admin page; otherwise it
		// stays forever (etherpad-lite #7935). Its records are removed
		// directly.
		p.Logger.Warnf("Pad %s cannot be loaded (%v); removing its records", padId, err)
		p.KickSessionsFromPad(padId)
		if err := p.padManager.PurgePad(padId); err != nil {
			return err
		}
		p.publish(cluster.Event{Kind: cluster.KindDeleted, Pad: padId})
		return nil
	}
	if err := retrievedPadObj.Remove(); err != nil {
		return err
	}
	p.KickSessionsFromPad(retrievedPadObj.Id)
	p.publish(cluster.Event{Kind: cluster.KindDeleted, Pad: retrievedPadObj.Id})
	if err := retrievedPadObj.RemoveAllChats(); err != nil {
		return err
	}

	if err := retrievedPadObj.RemoveAllSavedRevisions(); err != nil {
		return err
	}
	if err := p.padManager.RemovePad(retrievedPadObj.Id); err != nil {
		return err
	}
	return nil
}

func (p *PadMessageHandler) HandleUserInfoUpdate(userInfo UserInfoUpdate, client *Client) {
	if userInfo.Data.UserInfo.ColorId == nil {
		return
	}

	var session = p.SessionStore.getSession(client.SessionId)

	if session == nil || session.Author == "" || session.PadId == "" {
		p.Logger.Warn("Session not ready")
		return
	}

	// Unauthenticated input that is stored and sent to everyone in the
	// pad: trimmed and capped (GHSA-w4w9-j4c3-hjf6). A blank name is none.
	if userInfo.Data.UserInfo.Name != nil {
		userInfo.Data.UserInfo.Name = author.SanitizeName(*userInfo.Data.UserInfo.Name)
	}
	var match, _ = regexp.MatchString("^#([A-Fa-f0-9]{6}|[A-Fa-f0-9]{3})$", *userInfo.Data.UserInfo.ColorId)
	if !match {
		p.Logger.Warn("Malformed color", *userInfo.Data.UserInfo.ColorId)
		return
	}

	p.authorManager.SetAuthorColor(session.Author, *userInfo.Data.UserInfo.ColorId)
	name := ""
	if userInfo.Data.UserInfo.Name != nil {
		name = *userInfo.Data.UserInfo.Name
	}
	p.authorManager.SetAuthorName(session.Author, name)
	var padId = session.PadId

	var userNewInfoDat = ws.UserNewInfoDat{
		UserId:  session.Author,
		Name:    userInfo.Data.UserInfo.Name,
		ColorId: *userInfo.Data.UserInfo.ColorId,
	}

	var userNewInfo = ws.UserNewInfoData{
		Type:     "USER_NEWINFO",
		UserInfo: userNewInfoDat,
	}

	var userNewInfoActual = ws.UserNewInfo{
		Type: "COLLABROOM",
		Data: userNewInfo,
	}

	var arr = make([]interface{}, 2)
	arr[0] = "message"
	arr[1] = userNewInfoActual

	var marshalled, _ = json.Marshal(arr)
	p.broadcastToRoom(padId, marshalled, "")
}

func (p *PadMessageHandler) correctMarkersInPad(atext apool.AText, apool apool.APool) *string {
	var text = []rune(atext.Text)

	// collect char positions of line markers (e.g. bullets) in new atext
	// that aren't at the start of a line
	var badMarkers = make([]int, 0)
	var offset = 0

	deserializedOps, err := changeset.DeserializeOps(atext.Attribs)
	if err != nil {
		p.Logger.Warnf("Error deserializing atext attribs while correcting markers: %v", err)
		return nil
	}

	for _, op := range *deserializedOps {
		var attribs = changeset.FromString(op.Attribs, &apool)
		var hasMarker = changeset.HasAttrib(attribs)

		if hasMarker {
			for i := 0; i < op.Chars; i++ {
				if offset > 0 && text[offset-1] != '\n' {
					badMarkers = append(badMarkers, offset)
				}
				offset++
			}
		} else {
			offset += op.Chars
		}
	}

	if len(badMarkers) == 0 {
		return nil
	}

	// create changeset that removes these bad markers
	offset = 0

	var builder = changeset.NewBuilder(len(text))

	for _, i := range badMarkers {
		builder.KeepText(string(text[offset:i]), nil, nil)
		builder.Remove(1, 0)
		offset = i + 1
	}

	var stringifierBuilder = builder.ToString()
	return &stringifierBuilder
}

func (p *PadMessageHandler) HandleDisconnectOfPadClient(client *Client, settings *settings.Settings, logger *zap.SugaredLogger) {
	p.sheetOps.Delete(client.SessionId)
	p.slidesSessions.Delete(client.SessionId)
	var thisSession = p.SessionStore.getSession(client.SessionId)
	if thisSession == nil || thisSession.PadId == "" {
		p.SessionStore.removeSession(client.SessionId)
		return
	}

	logger.Infof("[LEAVE] pad:%s socket:%s IP:%s ", thisSession.PadId, client.SessionId, settings.LogIP(client.ClientIP))

	// Presence is keyed by author. With several sessions of one author
	// (etherpad-lite #7656) only the last one to leave announces USER_LEAVE
	// and runs the userLeave hooks.
	for _, other := range p.GetRoomSockets(thisSession.PadId) {
		if other.SessionId == client.SessionId {
			continue
		}
		if s := p.SessionStore.getSession(other.SessionId); s != nil && s.Author == thisSession.Author && s.PadId == thisSession.PadId {
			p.SessionStore.removeSession(client.SessionId)
			return
		}
	}

	var authorToRemove, err = p.authorManager.GetAuthor(thisSession.Author)
	if err != nil {
		p.Logger.Warn("Error retrieving author for disconnect")
		p.SessionStore.removeSession(client.SessionId)
		return
	}

	userLeave := ws.UserLeaveData{
		Type: "COLLABROOM",
		Data: struct {
			Type     string `json:"type"`
			UserInfo struct {
				ColorId string `json:"colorId"`
				UserId  string `json:"userId"`
			} `json:"userInfo"`
		}{Type: "USER_LEAVE", UserInfo: struct {
			ColorId string `json:"colorId"`
			UserId  string `json:"userId"`
		}{
			ColorId: authorToRemove.ColorId,
			UserId:  thisSession.Author,
		}},
	}
	var arr = make([]interface{}, 2)
	arr[0] = "message"
	arr[1] = userLeave
	var marshalled, _ = json.Marshal(arr)
	p.broadcastToRoom(thisSession.PadId, marshalled, client.SessionId)

	// Fire userLeave hooks
	padId := thisSession.PadId
	authorId := thisSession.Author
	p.hooks.ExecuteUserLeaveHooks(&events.UserJoinLeaveContext{
		PadId:    padId,
		AuthorId: authorId,
		BroadcastChat: func(message map[string]any) {
			p.BroadcastSystemChatToRoom(padId, message)
		},
	})

	p.SessionStore.removeSession(client.SessionId)
}

func (p *PadMessageHandler) HandleClientReadyMessage(ready ws.ClientReady, client *Client, thisSession *ws.Session, retrievedSettings *settings.Settings, logger *zap.SugaredLogger) {
	if ready.Data.UserInfo.ColorId != nil && !colorRegEx.MatchString(*ready.Data.UserInfo.ColorId) {
		p.Logger.Warn("Invalid color id")
		ready.Data.UserInfo.ColorId = nil
	}

	if ready.Data.UserInfo.Name != nil {
		p.authorManager.SetAuthorName(thisSession.Author, *ready.Data.UserInfo.Name)
	}

	if ready.Data.UserInfo.ColorId != nil {
		p.authorManager.SetAuthorColor(thisSession.Author, *ready.Data.UserInfo.ColorId)
	}

	// Spreadsheet documents take a separate path: SHEET_VARS instead of
	// CLIENT_VARS, backed by the sheet document manager rather than the text
	// changeset model. The /s/:pad client identifies itself via component;
	// presentations (/d/:pad) likewise get SLIDES_VARS.
	if ready.Data.Component == DocumentTypeSlides {
		p.HandleSlidesClientReady(ready, client, thisSession)
		return
	}
	if ready.Data.Component == "sheet" {
		p.HandleSheetClientReady(ready, client, thisSession)
		return
	}

	// Loading (or creating) the pad, the retention check and the catch-up
	// snapshot sent in CLIENT_VARS must see one consistent head revision, so
	// no commit may land in between (cf. etherpad-lite #8409).
	unlock, err := p.padManager.LockPad(thisSession.PadId)
	if err != nil {
		p.dropUnavailable(client, thisSession.PadId, err)
		return
	}
	defer unlock()

	var retentionNotice *pad.RetentionNotice
	if p.retention != nil {
		retentionNotice = p.retention.CheckOnOpen(thisSession.PadId)
	}

	padExisted := true
	if retrievedSettings.EnablePadWideSettings && ready.Data.PadSettingsDefaults != nil {
		if exists, err := p.padManager.DoesPadExist(thisSession.PadId); err == nil && exists != nil {
			padExisted = *exists
		}
	}

	retrievedPad, err := p.padManager.GetPad(thisSession.PadId, nil, &thisSession.Author)

	if err != nil {
		p.Logger.Warn("Error getting pad")
		return
	}
	if !padExisted && !thisSession.ReadOnly {
		defaults := pad2.DefaultsFromSettings(retrievedSettings)
		defaults.Warn = func(msg string) { p.Logger.Warn(msg) }
		if _, err := retrievedPad.SetPadSettings(ready.Data.PadSettingsDefaults, defaults); err != nil {
			p.Logger.Warnf("Storing the creator's settings of new pad %s: %v", thisSession.PadId, err)
		}
	}
	// A pad opened for the first time had no row yet when the session got
	// its read-only id, so that id was never stored. Now the pad exists:
	// take the stored id (claimed atomically, the same on every instance).
	if !thisSession.ReadOnly {
		p.SessionStore.addPadReadOnlyIds(client.SessionId, thisSession.PadId, p.readOnlyManager.GetReadOnlyId(thisSession.PadId), false)
		thisSession = p.SessionStore.getSession(client.SessionId)
	}

	var loggerStr = "pad:%s socket:%s"
	var argsForLogger = []interface{}{thisSession.PadId, client.SessionId}
	if retrievedPad.Head == 0 {
		loggerStr = "[CREATE] " + loggerStr
	} else {
		loggerStr = "[ENTER] " + loggerStr
	}

	loggerStr += " IP:%s "
	argsForLogger = append(argsForLogger, retrievedSettings.LogIP(client.ClientIP))

	logger.Infof(loggerStr, argsForLogger...)

	var foundAuthor, errAuth = p.authorManager.GetAuthor(thisSession.Author)

	if errAuth != nil {
		p.Logger.Warn("Error retrieving author")
		return
	}

	if foundAuthor == nil || (*foundAuthor).Id == "" {
		p.Logger.Warn("Author not found")
		return
	}

	var authors = retrievedPad.GetAllAuthors()
	chatAuthors, err := retrievedPad.GetAllChatters()
	if err != nil {
		p.Logger.Errorf("Error retrieving chat authors")
		return
	}

	setOfAuthors := make(map[string]struct{})
	for _, a := range authors {
		setOfAuthors[a] = struct{}{}
	}
	for _, ca := range *chatAuthors {
		setOfAuthors[ca] = struct{}{}
	}

	var historicalAuthorData = make(map[string]author.Author)

	authorIds := make([]string, 0, len(setOfAuthors))
	for authorId := range setOfAuthors {
		authorIds = append(authorIds, authorId)
	}

	allAuthors, err := p.authorManager.GetAuthors(authorIds)
	if err != nil {
		p.Logger.Errorf("Error retrieving authors: %v", err)
		return
	}

	for _, a := range *allAuthors {
		historicalAuthorData[a.Id] = a
	}

	// The duplicate-author kick is for stale tabs of one browser, whose
	// author comes from the browser's token. An authenticated user has one
	// identity across windows and devices, so several sessions of that
	// author are legitimate (etherpad-lite #7656).
	if client.WebAccessUser == nil {
		p.disconnectDuplicates(thisSession.PadId, thisSession.Author, client.SessionId)
	}
	var roomSockets = p.GetRoomSockets(thisSession.PadId)

	if ready.Data.Reconnect != nil && *ready.Data.Reconnect {
		// This is a reconnect - the client already has the pad content
		// We need to send any changesets the client missed while disconnected
		p.SessionStore.setPadId(client.SessionId, retrievedPad.Id)

		// Get the client's current revision
		clientRev := 0
		if ready.Data.ClientRev != nil {
			clientRev = *ready.Data.ClientRev
		}

		// Save the revision in sessioninfos
		thisSession.Revision = clientRev
		thisSession.Joined = true

		headRev := retrievedPad.Head

		// Calculate the range of revisions needed
		startNum := clientRev + 1
		endNum := headRev + 1

		if endNum > headRev+1 {
			endNum = headRev + 1
		}
		if startNum < 0 {
			startNum = 0
		}

		logger.Infof("Client reconnected to pad %s at revision %d (head: %d), sending revisions %d to %d",
			thisSession.PadId, clientRev, headRev, startNum, endNum-1)

		// If there are revisions to send
		if startNum < endNum {
			// Load all needed revisions in one query
			revisions, err := retrievedPad.GetRevisions(startNum, endNum-1)
			if err != nil {
				logger.Warnf("Error getting revisions for reconnect: %v", err)
				return
			}

			// Send each missed revision as CLIENT_RECONNECT
			for _, rev := range *revisions {
				forWire := changeset.PrepareForWire(rev.Changeset, retrievedPad.Pool)
				wirePool := forWire.Pool.ToJsonable()

				var authorId string
				if rev.AuthorId != nil {
					authorId = *rev.AuthorId
				}

				reconnectMsg := ClientReconnectMessage{
					Type: "COLLABROOM",
					Data: ClientReconnectData{
						Type:        "CLIENT_RECONNECT",
						HeadRev:     headRev,
						NewRev:      rev.RevNum,
						Changeset:   forWire.Translated,
						APool:       wirePool,
						Author:      authorId,
						CurrentTime: rev.Timestamp,
					},
				}

				arr := make([]interface{}, 2)
				arr[0] = "message"
				arr[1] = reconnectMsg

				encoded, err := json.Marshal(arr)
				if err != nil {
					logger.Warnf("Error marshaling CLIENT_RECONNECT message: %v", err)
					continue
				}

				client.SafeSend(encoded)

				// Update session revision
				thisSession.Revision = rev.RevNum
				thisSession.Time = rev.Timestamp
			}
		} else {
			// No changes - send a noChanges message
			noChangesMsg := ClientReconnectMessage{
				Type: "COLLABROOM",
				Data: ClientReconnectData{
					Type:      "CLIENT_RECONNECT",
					NoChanges: true,
					NewRev:    headRev,
				},
			}

			arr := make([]interface{}, 2)
			arr[0] = "message"
			arr[1] = noChangesMsg

			encoded, _ := json.Marshal(arr)
			client.SafeSend(encoded)

			thisSession.Revision = headRev
		}
	} else {
		// Capture atext and head revision atomically so the client's initial
		// state is internally consistent — otherwise concurrent edits between
		// the two reads can produce "mismatched apply" errors on the client.
		// See upstream fix #7480.
		atextSnapshot := changeset.CloneAText(retrievedPad.AText)
		headRevSnapshot := retrievedPad.Head
		attribsForWire := changeset.PrepareForWire(atextSnapshot.Attribs, retrievedPad.Pool)
		atextSnapshot.Attribs = attribsForWire.Translated
		wirePool := attribsForWire.Pool.ToJsonable()

		// Count includes the joining user — their session.PadId has already
		// been set via addPadReadOnlyIds() before HandleClientReadyMessage runs.
		numConnected := len(p.GetRoomSockets(retrievedPad.Id))

		retrivedClientVars, err := p.factory.NewClientVars(*retrievedPad, thisSession, wirePool, atextSnapshot.Attribs, historicalAuthorData, retrievedSettings, numConnected)
		if err != nil {
			p.Logger.Warn("Error creating client vars", err.Error())
			return
		}
		p.setDeletionClientVars(retrivedClientVars, retrievedPad, thisSession, client, retrievedSettings)
		if retentionNotice != nil {
			retrivedClientVars.PadRetention = &clientVarsModel.PadRetention{
				State:           retentionNotice.State,
				MsRemaining:     retentionNotice.MsRemaining,
				DeleteAfterDays: retentionNotice.DeleteAfterDays,
			}
		}
		// Honor the atomic snapshot in the outgoing CLIENT_VARS.
		retrivedClientVars.CollabClientVars.Rev = headRevSnapshot
		retrivedClientVars.CollabClientVars.InitialAttributedText.Text = atextSnapshot.Text
		retrivedClientVars.CollabClientVars.InitialAttributedText.Attribs = atextSnapshot.Attribs

		cvCtx := &events.ClientVarsContext{
			ClientVars: retrivedClientVars,
			Extra:      map[string]any{},
			PadId:      thisSession.PadId,
			AuthorId:   thisSession.Author,
		}
		p.hooks.ExecuteClientVarsHooks(cvCtx)

		// Initialize session time before broadcasting so timeDelta calculations
		// in UpdatePadClients don't produce nonsense values. Upstream #7480.
		if thisSession.Time == 0 {
			thisSession.Time = retrivedClientVars.CollabClientVars.Time
		}
		var arr = make([]interface{}, 2)
		arr[0] = "message"
		if len(cvCtx.Extra) == 0 {
			arr[1] = Message{
				Data: *retrivedClientVars,
				Type: "CLIENT_VARS",
			}
		} else {
			merged, mergeErr := MergeClientVarsExtra(retrivedClientVars, cvCtx.Extra)
			if mergeErr != nil {
				p.Logger.Warn("Error merging clientVars extras", mergeErr.Error())
				return
			}
			arr[1] = map[string]any{
				"type": "CLIENT_VARS",
				"data": merged,
			}
		}
		encoded, encErr := json.Marshal(arr)
		if encErr != nil {
			// A clientVars hook likely placed a non-serializable value in Extra.
			// Fall back to the typed payload without plugin extras so the client
			// still receives a valid CLIENT_VARS message instead of empty bytes.
			p.Logger.Warnf("Error marshaling CLIENT_VARS for pad %s author %s; sending without plugin extras: %v", thisSession.PadId, thisSession.Author, encErr)
			arr[1] = Message{Data: *retrivedClientVars, Type: "CLIENT_VARS"}
			encoded, encErr = json.Marshal(arr)
			if encErr != nil {
				p.Logger.Warn("Error marshaling fallback CLIENT_VARS", encErr.Error())
				return
			}
		}
		// Join the pad and start receiving updates
		p.SessionStore.setPadId(client.SessionId, retrievedPad.Id)
		// Send the clientVars to the Client
		client.SafeSend(encoded)
		// Save the current revision in sessioninfos, should be the same as in clientVars
		thisSession.Revision = headRevSnapshot
		thisSession.Joined = true

		// Flush any revisions that landed between the atomic snapshot and
		// this socket officially joining the pad room. Upstream #7480.
		// Only the joining socket is behind; catching up the whole room
		// here could advance another session's revision behind the back of
		// its own commit in flight. Upstream #8409.
		if retrievedPad.Head > headRevSnapshot {
			p.updatePadClients(retrievedPad, client)
		}
	}

	retrievedAuthor, err := p.authorManager.GetAuthor(thisSession.Author)
	if err != nil {
		p.Logger.Warn("Error retrieving author for USER_NEWINFO broadcast")
		return
	}

	// Create and broadcast USER_NEWINFO message to all Clients in the pad
	var userNewInfoDat = ws.UserNewInfoDat{
		UserId:  thisSession.Author,
		Name:    retrievedAuthor.Name,
		ColorId: retrievedAuthor.ColorId,
	}
	var userNewInfo = ws.UserNewInfoData{
		Type:     "USER_NEWINFO",
		UserInfo: userNewInfoDat,
	}

	var userNewInfoActual = ws.UserNewInfo{
		Type: "COLLABROOM",
		Data: userNewInfo,
	}

	var arr = make([]interface{}, 2)
	arr[0] = "message"
	arr[1] = userNewInfoActual

	var marshalled, _ = json.Marshal(arr)

	for _, socket := range roomSockets {
		socket.SafeSend(marshalled)
	}
	// Announce the user on the other instances too; they answer with their
	// users of this pad.
	p.publish(cluster.Event{Kind: cluster.KindJoin, Pad: thisSession.PadId, Session: client.SessionId, Author: thisSession.Author, Payload: marshalled})

	// send all other users' info to the new client
	for _, socket := range roomSockets {
		if socket.SessionId == client.SessionId {
			continue
		}
		var sinfo = p.SessionStore.getSession(socket.SessionId)
		if sinfo == nil {
			continue
		}
		otherAuthor, err := p.authorManager.GetAuthor(sinfo.Author)
		if err != nil {
			p.Logger.Warn("Error retrieving author for USER_NEWINFO send to new client")
			continue
		}
		var userNewInfoDat = ws.UserNewInfoDat{
			UserId:  sinfo.Author,
			Name:    otherAuthor.Name,
			ColorId: otherAuthor.ColorId,
		}
		var userNewInfo = ws.UserNewInfoData{
			Type:     "USER_NEWINFO",
			UserInfo: userNewInfoDat,
		}

		var userNewInfoActual = ws.UserNewInfo{
			Type: "COLLABROOM",
			Data: userNewInfo,
		}

		var arr = make([]interface{}, 2)
		arr[0] = "message"
		arr[1] = userNewInfoActual
		var marshalled, _ = json.Marshal(arr)

		client.SafeSend(marshalled)
	}

	// Fire userJoin hooks
	p.hooks.ExecuteUserJoinHooks(&events.UserJoinLeaveContext{
		PadId:    thisSession.PadId,
		AuthorId: thisSession.Author,
		BroadcastChat: func(message map[string]any) {
			p.BroadcastSystemChatToRoom(thisSession.PadId, message)
		},
	})

	// Fire clientReady hooks now that the client has fully joined the pad.
	var clientReadyToken string
	if thisSession.Auth != nil {
		clientReadyToken = thisSession.Auth.Token
	}
	p.hooks.ExecuteClientReadyHooks(&events.ClientReadyContext{
		PadId:    thisSession.PadId,
		AuthorId: thisSession.Author,
		Token:    clientReadyToken,
	})
}

// UpdatePadClients sends every client of the pad the revisions it hasn't
// seen yet (NEW_CHANGES).
func (p *PadMessageHandler) UpdatePadClients(pad *pad2.Pad) {
	p.updatePadClients(pad, nil)
	// Called after every change made here: tell the other instances.
	p.publish(cluster.Event{Kind: cluster.KindRevision, Pad: pad.Id, Rev: pad.Head})
}

// updatePadClients is UpdatePadClients, restricted to the session of only
// when it is non-nil.
func (p *PadMessageHandler) updatePadClients(pad *pad2.Pad, only *Client) {
	var roomSockets = p.GetRoomSockets(pad.Id)
	if only != nil {
		roomSockets = slices.DeleteFunc(roomSockets, func(c Client) bool { return c.SessionId != only.SessionId })
	}
	if len(roomSockets) == 0 {
		return
	}
	// All clients get the same revisions: load the ones the furthest
	// behind client misses, changesets only, in one query.
	// Sessions still joining are left out: their Revision does not say yet
	// what the client has, and they get the current state with CLIENT_VARS.
	// Catching them up from revision 0 would load and send the whole history.
	from := pad.Head + 1
	for _, socket := range roomSockets {
		if sessionInfo := p.SessionStore.getSession(socket.SessionId); sessionInfo != nil && sessionInfo.Joined {
			from = min(from, sessionInfo.Revision+1)
		}
	}
	if from > pad.Head {
		return
	}
	revCache := make(map[int]db2.RevisionDelta)
	deltas, err := pad.RevisionDeltas(max(from, 0), pad.Head)
	if err != nil {
		p.Logger.Warnf("Cannot load revisions %d..%d of pad %s for NEW_CHANGES: %v", from, pad.Head, pad.Id, err)
		return
	}
	for _, d := range deltas {
		revCache[d.Rev] = d
	}
	for _, socket := range roomSockets {
		var sessionInfo = p.SessionStore.getSession(socket.SessionId)
		if sessionInfo == nil || !sessionInfo.Joined {
			continue
		}

		for sessionInfo.Revision < pad.Head {
			p.Logger.Debugf("Sending NEW_CHANGES to client for pad %s from rev %d to %d", pad.Id, sessionInfo.Revision, pad.Head)
			var r = sessionInfo.Revision + 1
			revision, ok := revCache[r]
			if !ok {
				p.Logger.Warnf("Cannot load revision %d of pad %s for NEW_CHANGES", r, pad.Id)
				break
			}
			var author string
			if revision.AuthorId != nil {
				author = *revision.AuthorId
			}
			var currentTime = revision.Timestamp

			var forWire = changeset.PrepareForWire(revision.Changeset, pad.Pool)
			var jsonAblePoolWithWire = forWire.Pool.ToJsonable()

			var arr = make([]interface{}, 2)
			arr[0] = "message"
			var msg = NewChangesMessage{
				Type: "COLLABROOM",
				Data: NewChangesMessageData{
					Type:        "NEW_CHANGES",
					NewRev:      r,
					Changeset:   forWire.Translated,
					APool:       jsonAblePoolWithWire,
					Author:      author,
					CurrentTime: currentTime,
					TimeDelta:   currentTime - sessionInfo.Time,
				},
			}
			arr[1] = msg

			marshalledMessage, err := json.Marshal(arr)

			if err != nil {
				p.Logger.Warn("Error sending NEW_CHANGES message to client")
				return
			}

			socket.SafeSend(marshalledMessage)
			metrics.RecordSocketEmit("NEW_CHANGES")
			sessionInfo.Time = currentTime
			sessionInfo.Revision = r
		}
	}
}

// SendCustomMessageToPad broadcasts a custom COLLABROOM message type to all
// clients of a pad, mirroring the original handleCustomMessage (backing the
// sendClientsMessage HTTP API).
func (p *PadMessageHandler) SendCustomMessageToPad(padId string, msgType string) {
	payload := map[string]any{
		"type": "COLLABROOM",
		"data": map[string]any{
			"type": msgType,
			"time": time.Now().UnixMilli(),
		},
	}
	encoded, err := json.Marshal([]any{"message", payload})
	if err != nil {
		p.Logger.Errorf("Error marshalling custom message %q: %v", msgType, err)
		return
	}
	p.broadcastToRoom(padId, encoded, "")
	metrics.RecordSocketEmit(msgType)
}

// HandleClientMessage handles the COLLABROOM CLIENT_MESSAGE family,
// mirroring the original's handleSuggestUserName / handlePadOptionsMessage.
func (p *PadMessageHandler) HandleClientMessage(message ws.ClientMessage, client *Client, session *ws.Session, retrievedSettings *settings.Settings) {
	if session == nil || session.PadId == "" || session.Author == "" {
		p.Logger.Warn("CLIENT_MESSAGE received before session was ready")
		return
	}

	payload := message.Data.Data.Payload
	switch payload.Type {
	case "suggestUserName":
		// Unauthenticated input sent on to other clients: capped (GHSA-w4w9).
		if n := author.SanitizeName(payload.NewName); n != nil {
			payload.NewName = *n
			message.Data.Data.Payload.NewName = *n
		} else {
			payload.NewName = ""
		}
		if payload.NewName == "" || payload.UnnamedId == "" {
			p.Logger.Warnf("suggestUserName from %s is missing newName or unnamedId", session.Author)
			return
		}
		// Relay the message verbatim to the sockets of the unnamed author.
		arr := []any{"message", message.Data}
		encoded, err := json.Marshal(arr)
		if err != nil {
			p.Logger.Errorf("Error marshalling suggestUserName relay: %v", err)
			return
		}
		for _, socket := range p.GetRoomSockets(session.PadId) {
			targetSession := p.SessionStore.getSession(socket.SessionId)
			if targetSession != nil && targetSession.Author == payload.UnnamedId {
				socket.SafeSend(encoded)
			}
		}
		p.publish(cluster.Event{Kind: cluster.KindAuthor, Pad: session.PadId, Author: payload.UnnamedId, Payload: encoded})
	case "padoptions":
		p.handlePadOptions(payload, client, session, retrievedSettings)
	default:
		p.Logger.Warnf("Unknown CLIENT_MESSAGE payload type %q from %s", payload.Type, session.Author)
	}
}

func (p *PadMessageHandler) GetRoomSockets(padID string) []Client {
	var sockets = make([]Client, 0)
	p.hub.ClientsRWMutex.RLock()
	for k := range p.hub.Clients {
		if k != nil && padID != "" && p.SessionStore.padOf(k.SessionId) == padID {
			sockets = append(sockets, *k)
		}
	}
	p.hub.ClientsRWMutex.RUnlock()
	return sockets
}

// disconnectSession tells one client why and closes its connection.
func (p *PadMessageHandler) disconnectSession(client *Client, reason string) {
	sendDisconnectMessage(client, reason)
	if client.Conn != nil {
		_ = client.Conn.Close()
	}
}

// DisconnectAuthor closes the connections of an erased author's sessions on
// every instance, so none of them can write the identity back.
func (p *PadMessageHandler) DisconnectAuthor(authorID string) {
	p.disconnectAuthorLocal(authorID)
	p.publish(cluster.Event{Kind: cluster.KindErased, Author: authorID})
}

func (p *PadMessageHandler) disconnectAuthorLocal(authorID string) {
	if authorID == "" {
		return
	}
	var victims []*Client
	p.hub.ClientsRWMutex.RLock()
	for k := range p.hub.Clients {
		if k == nil || k.SessionId == "" {
			continue
		}
		if s := p.SessionStore.getSession(k.SessionId); s != nil && s.Author == authorID {
			victims = append(victims, k)
		}
	}
	p.hub.ClientsRWMutex.RUnlock()
	for _, k := range victims {
		p.disconnectSession(k, "kicked")
	}
}

func (p *PadMessageHandler) KickSessionsFromPad(padID string) {
	p.hub.ClientsRWMutex.RLock()
	for k := range p.hub.Clients {
		if k == nil || k.SessionId == "" {
			continue
		}
		retrievedSession := p.SessionStore.getSession(k.SessionId)
		if retrievedSession == nil {
			continue
		}

		if padID != "" && p.SessionStore.padOf(k.SessionId) == padID {
			k.SendPadDelete()
		}
	}
	p.hub.ClientsRWMutex.RUnlock()
}

func (p *PadMessageHandler) BroadcastSocketEvent(event string, payload interface{}) {
	arr := make([]interface{}, 2)
	arr[0] = event
	arr[1] = payload
	marshalled, err := json.Marshal(arr)
	if err != nil {
		p.Logger.Warnf("Could not marshal socket event %s: %v", event, err)
		return
	}

	p.hub.ClientsRWMutex.RLock()
	for client := range p.hub.Clients {
		if client == nil {
			continue
		}
		client.SafeSend(marshalled)
	}
	p.hub.ClientsRWMutex.RUnlock()
}

func (p *PadMessageHandler) HandleSavedRevisionMessage(foundPad *pad2.Pad, author string) {
	if err := foundPad.AddSavedRevision(author); err != nil {
		p.Logger.Warnf("Error adding saved revision:%s", err)
	}
	p.Logger.Infof("Added saved revision:%v by %s", foundPad.Id, author)
}

// GetPadUsers returns the list of users currently in a pad
func (p *PadMessageHandler) GetPadUsers(padId string) []PadUserInfo {
	return p.SessionStore.GetPadSessions(padId)
}

// GetPadUsersCount returns the number of users currently in a pad
func (p *PadMessageHandler) GetPadUsersCount(padId string) int {
	return p.SessionStore.GetPadSessionsCount(padId)
}

// dropUnavailable closes the connection of a client whose message could not
// be handled because its pad is unavailable (database unreachable). The
// client reconnects, behind a load balancer possibly to another instance,
// and sends the unacknowledged change again.
func (p *PadMessageHandler) dropUnavailable(client *Client, padID string, err error) {
	p.Logger.Warnw("closing connection: pad unavailable", "pad", padID, "error", err)
	_ = client.Conn.Close()
}

// disconnectDuplicates disconnects this instance's other sessions of author
// in padID ("userdup"), as a newer session of the same author takes over.
// It runs for joins here and, through the cluster, for joins on other
// instances.
func (p *PadMessageHandler) disconnectDuplicates(padID, author, exceptSession string) {
	if author == "" {
		return
	}
	for _, otherSocket := range p.GetRoomSockets(padID) {
		if otherSocket.SessionId == exceptSession {
			continue
		}
		sinfo := p.SessionStore.getSession(otherSocket.SessionId)
		if sinfo == nil || sinfo.Author != author {
			continue
		}
		p.SessionStore.resetSession(otherSocket.SessionId)
		// Send before leaving: leaving closes the client's send channel,
		// and the message would be dropped.
		encoded, _ := json.Marshal([]interface{}{"message", UserDupMessage{Disconnect: "userdup"}})
		otherSocket.SafeSend(encoded)
		otherSocket.Leave()
	}
}

// handlePadOptions stores pad-wide settings sent by the pad's creator and
// sends them to every client of the pad on every instance (etherpad-lite's
// handlePadOptionsMessage). Other users get a notice instead.
func (p *PadMessageHandler) handlePadOptions(payload ws.ClientMessagePayload, client *Client, session *ws.Session, retrievedSettings *settings.Settings) {
	if retrievedSettings == nil || !retrievedSettings.EnablePadWideSettings {
		return
	}
	if session.ReadOnly {
		p.Logger.Warnf("Ignoring padoptions from read-only session of %s", session.Author)
		return
	}
	exists, err := p.padManager.DoesPadExist(session.PadId)
	if err != nil || exists == nil || !*exists {
		p.Logger.Warnf("Ignoring padoptions for missing pad %s", session.PadId)
		return
	}

	unlock, err := p.padManager.LockPad(session.PadId)
	if err != nil {
		p.dropUnavailable(client, session.PadId, err)
		return
	}
	defer unlock()
	retrievedPad, err := p.padManager.GetPad(session.PadId, nil, nil)
	if err != nil {
		p.Logger.Warnf("padoptions: loading pad %s: %v", session.PadId, err)
		return
	}
	creator, err := retrievedPad.GetRevisionAuthor(0)
	if err != nil || creator == nil || *creator != session.Author {
		sendShout(client, "Only the pad creator can change pad settings", false)
		return
	}

	defaults := pad2.DefaultsFromSettings(retrievedSettings)
	defaults.Warn = func(msg string) { p.Logger.Warn(msg) }
	stored, err := retrievedPad.SetPadSettings(payload.Options, defaults)
	if err != nil {
		p.Logger.Errorf("padoptions: storing settings of pad %s: %v", session.PadId, err)
		return
	}

	// Clients merge what they get, so the complete, normalised settings are
	// sent: a key the server dropped is thereby dropped on every client too.
	changedBy, _ := payload.Extra["changedBy"].(string)
	msg := map[string]any{
		"type": "COLLABROOM",
		"data": map[string]any{
			"type": "CLIENT_MESSAGE",
			"payload": map[string]any{
				"type":      "padoptions",
				"options":   stored,
				"changedBy": changedBy,
			},
		},
	}
	encoded, err := json.Marshal([]any{"message", msg})
	if err != nil {
		p.Logger.Errorf("padoptions: encoding broadcast: %v", err)
		return
	}
	p.broadcastToRoom(session.PadId, encoded, "")
}

// sendShoutKey shows a localised notice (an l10n key) to one client.
func sendShoutKey(client *Client, messageKey string) {
	msg := map[string]any{
		"type": "COLLABROOM",
		"data": map[string]any{
			"type": "shoutMessage",
			"payload": map[string]any{
				"message":   map[string]any{"messageKey": messageKey, "sticky": false},
				"timestamp": time.Now().UnixMilli(),
			},
		},
	}
	encoded, err := json.Marshal([]any{"shout", msg})
	if err != nil {
		return
	}
	client.SafeSend(encoded)
}

// sendShout shows a notice to one client, in the envelope of the admin shout.
func sendShout(client *Client, message string, sticky bool) {
	resp := admin.ShoutMessageResponse{Type: "COLLABROOM"}
	resp.Data.Type = "shoutMessage"
	resp.Data.Payload = admin.ShoutMessage{
		Timestamp: time.Now().UnixMilli(),
		Message:   admin.ShoutMessageRequest{Message: message, Sticky: sticky},
	}
	encoded, err := json.Marshal([]any{"shout", resp})
	if err != nil {
		return
	}
	client.SafeSend(encoded)
}

// ReadOnlyManagerForTest exposes the handler's read-only manager to tests.
func (p *PadMessageHandler) ReadOnlyManagerForTest() *pad.ReadOnlyManager {
	return p.readOnlyManager
}
