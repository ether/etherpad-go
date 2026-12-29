package slidesio

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ether/etherpad-go/lib"
	"github.com/ether/etherpad-go/lib/api/docaccess"
	"github.com/ether/etherpad-go/lib/slides"
	"github.com/ether/etherpad-go/lib/slidesdoc"
	"github.com/ether/etherpad-go/lib/slidesfmt"
	"github.com/gofiber/fiber/v3"
)

// State names a stored state of a presentation. Saved tells it from that of
// another presentation, which had the same revisions at other times.
type State struct {
	Revision int    `json:"revision"`
	Saved    string `json:"saved"`
}

const savedFormat = "2006-01-02T15:04:05.000Z"

func savedText(ms int64) string { return time.UnixMilli(ms).UTC().Format(savedFormat) }

// FolderState is a presentation as a folder (lib/slidesfmt).
type FolderState struct {
	State
	Files slidesfmt.Folder `json:"files"`
	// Assets are the images: the names of their files by their hashes.
	Assets map[string]string `json:"assets"`
}

// Push is a changed folder.
type Push struct {
	// Base is the state the folder was written from; nil makes a new
	// presentation.
	Base  *State           `json:"base,omitempty"`
	Files slidesfmt.Folder `json:"files"`
	// Assets are the hashes of the images by the names of their files.
	Assets map[string]string `json:"assets,omitempty"`
}

// Pushed answers a push.
type Pushed struct {
	// Changes counts the changes made.
	Changes int `json:"changes"`
	// Notes tell what others changed at the same places.
	Notes []string `json:"notes,omitempty"`
	// Missing are the hashes of images the presentation needs and does not
	// have: nothing was changed; upload them and push again.
	Missing []string `json:"missing,omitempty"`
	// Folder is the presentation now, with everyone's changes.
	Folder *FolderState `json:"folder,omitempty"`
}

// folderState is the presentation at a revision, or now (-1).
func folderState(store *lib.InitStore, padId string, rev int) (*FolderState, error) {
	manager := store.Handler.SlidesManager()
	if rev < 0 {
		var err error
		if _, rev, err = manager.State(padId); err != nil {
			return nil, err
		}
	}
	deck, saved, err := manager.At(padId, rev)
	if err != nil {
		return nil, err
	}
	out := &FolderState{State: State{rev, savedText(saved)}, Assets: map[string]string{}}
	for hash := range assetsOf(deck) {
		mime, err := store.Store.SlidesAssetMime(padId, hash)
		if err != nil {
			return nil, err
		}
		if mime != "" {
			out.Assets[hash] = hash + "." + strings.TrimPrefix(mime, "image/")
		}
	}
	out.Files, err = slidesfmt.Write(deck, func(hash string) string {
		if name := out.Assets[hash]; name != "" {
			return name
		}
		return hash
	})
	return out, err
}

func assetsOf(deck *slides.Deck) map[string]bool {
	out := map[string]bool{}
	for _, s := range deck.Slides {
		for _, e := range s.Elements {
			if e.Asset != "" {
				out[e.Asset] = true
			}
		}
	}
	return out
}

// getFolder handles GET …/folder, with ?revision= for an earlier one.
func getFolder(store *lib.InitStore, padId string, c fiber.Ctx) error {
	rev := -1
	if q := c.Query("revision"); q != "" {
		var err error
		if rev, err = strconv.Atoi(q); err != nil || rev < 0 {
			return fiber.NewError(fiber.StatusBadRequest, "invalid revision")
		}
	}
	state, err := folderState(store, padId, rev)
	if errors.Is(err, slidesdoc.ErrNoRevision) {
		return fiber.NewError(fiber.StatusNotFound, "the presentation has no such revision")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "could not load the presentation")
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(state)
}

// pushFolder handles POST …/folder: it merges a changed folder into the
// presentation. Everyone who has it open sees the changes at once.
func pushFolder(store *lib.InitStore, a access) fiber.Handler {
	return func(c fiber.Ctx) error {
		var in Push
		if err := json.Unmarshal(c.Body(), &in); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "malformed request")
		}
		if len(in.Files) > slides.MaxSlides+1 {
			return fiber.NewError(fiber.StatusBadRequest, "too many files")
		}
		id := c.Params("pad")
		author, err := a.author(c, true)
		if err != nil {
			return err
		}
		padId, err := docaccess.Existing(store, id, "slides")
		exists := err == nil
		if !exists {
			if in.Base != nil {
				return fiber.NewError(fiber.StatusNotFound, "there is no presentation "+strconv.Quote(id))
			}
			if padId, err = store.PadManager.SanitizePadId(id); err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "could not open the pad")
			}
			if ok, err := store.PadManager.CanOpenPadId(padId); err != nil || !ok {
				return fiber.NewError(fiber.StatusBadRequest, "invalid pad id")
			}
			if err := a.mayCreate(c, padId); err != nil {
				return err
			}
		}

		folder, err := slidesfmt.Read(in.Files, func(name string) (string, bool) {
			hash, ok := in.Assets[name]
			return hash, ok
		})
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}

		unlock, err := store.PadManager.LockPad(padId)
		if err != nil {
			return fiber.NewError(fiber.StatusServiceUnavailable, "the presentation is not available right now")
		}
		defer unlock()

		if !exists {
			// Try it first: a folder with a mistake leaves no empty pad.
			d := slides.NewDeck()
			if _, _, err := slidesfmt.Merge(slides.NewDocument(d.Clone()), d, 0, folder, author, "new"); err != nil {
				return fiber.NewError(fiber.StatusBadRequest, err.Error())
			}
			p, err := store.PadManager.GetTypedPad(padId, "slides", &author)
			if err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "could not create the presentation")
			}
			if p.DocumentType != "slides" {
				return fiber.NewError(fiber.StatusConflict, strconv.Quote(padId)+" exists and is no presentation")
			}
		}

		out, err := push(store, padId, author, in, folder)
		if err != nil {
			return err
		}
		return c.JSON(out)
	}
}

func push(store *lib.InitStore, padId, author string, in Push, folder *slidesfmt.Deck) (*Pushed, error) {
	unavailable := fiber.NewError(fiber.StatusServiceUnavailable, "the presentation is not available right now")
	manager := store.Handler.SlidesManager()
	doc, err := manager.Copy(padId)
	if err != nil {
		return nil, unavailable
	}
	rev := 0
	if in.Base != nil {
		rev = in.Base.Revision
	}
	base, saved, err := manager.At(padId, rev)
	if errors.Is(err, slidesdoc.ErrNoRevision) || err == nil && in.Base != nil && savedText(saved) != in.Base.Saved {
		return nil, fiber.NewError(fiber.StatusConflict, "the folder was not written from this presentation, or it was deleted and made anew")
	}
	if err != nil {
		return nil, unavailable
	}

	// The same push again (its answer was lost) must not do things twice.
	parts := []string{padId, strconv.Itoa(rev), savedText(saved)}
	for _, m := range []map[string]string{in.Files, in.Assets} {
		for _, name := range slices.Sorted(maps.Keys(m)) {
			parts = append(parts, name, m[name])
		}
	}
	name := slidesfmt.PushID(parts...)
	if in.Base == nil && doc.Head() > 0 &&
		!slices.ContainsFunc(doc.Log(), func(op slides.Op) bool { return strings.HasPrefix(op.Cid, name+":") }) {
		return nil, fiber.NewError(fiber.StatusConflict, "the presentation exists already: pull it first")
	}

	ops, notes, err := slidesfmt.Merge(doc, base, rev, folder, author, name)
	if err != nil {
		return nil, fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	out := &Pushed{Changes: len(ops), Notes: notes}

	known := assetsOf(base)
	for hash := range assetsOf(doc.Deck()) {
		if known[hash] {
			continue
		}
		mime, err := store.Store.SlidesAssetMime(padId, hash)
		if err != nil {
			return nil, unavailable
		}
		if mime == "" {
			out.Missing = append(out.Missing, hash)
		}
	}
	if len(out.Missing) > 0 {
		slices.Sort(out.Missing)
		return &Pushed{Missing: out.Missing}, nil
	}

	if err := Store(store, padId, author, ops); err != nil {
		// Nothing is lost: pushing again goes on where this one stopped.
		return nil, fiber.NewError(fiber.StatusServiceUnavailable, "not everything could be stored, please push again")
	}
	if out.Folder, err = folderState(store, padId, -1); err != nil {
		return nil, unavailable
	}
	return out, nil
}

// Store stores merged ops (slidesfmt.Merge) as author's and shows them to
// everyone who has the presentation open. The caller holds the pad's lock
// since it copied the document.
func Store(store *lib.InitStore, padId, author string, ops []slides.Op) error {
	manager := store.Handler.SlidesManager()
	head := 0
	var err error
	for i, op := range ops {
		if op.BaseRev == slidesfmt.AtHead {
			if _, op.BaseRev, err = manager.State(padId); err != nil {
				break
			}
		}
		var rev int
		if _, rev, _, err = manager.SubmitOnce(padId, op, &author, time.Now().UnixMilli()); err != nil {
			store.Logger.Warnf("change of %s stopped after %d of %d ops: %v", padId, i, len(ops), err)
			break
		}
		head = rev
	}
	if head > 0 {
		store.Handler.BroadcastSlides(padId, head)
	}
	return err
}
