package slidesio

import (
	"errors"
	"strconv"

	"github.com/ether/etherpad-go/lib"
	"github.com/ether/etherpad-go/lib/api/docaccess"
	"github.com/ether/etherpad-go/lib/slidesdoc"
	"github.com/ether/etherpad-go/lib/slidesfmt"
	"github.com/gofiber/fiber/v3"
)

type historyAuthor struct {
	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty"`
}

// getHistory handles GET …/history: the stored changes with their time and
// author, oldest first. As for sheets (lib/api/sheetio).
func getHistory(store *lib.InitStore, padId string, c fiber.Ctx) error {
	revs, head, err := store.Handler.SlidesManager().History(padId)
	if err != nil {
		return historyError(err)
	}
	authors := map[string]historyAuthor{}
	for _, r := range revs {
		if _, done := authors[r.Author]; done || r.Author == "" {
			continue
		}
		a := historyAuthor{}
		if got, err := store.AuthorManager.GetAuthor(r.Author); err == nil && got != nil {
			if got.Name != nil {
				a.Name = *got.Name
			}
			a.Color = got.ColorId
		}
		authors[r.Author] = a
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(fiber.Map{"head": head, "revisions": revs, "authors": authors})
}

func revisionOf(c fiber.Ctx) (int, error) {
	rev, err := strconv.Atoi(c.Params("rev"))
	if err != nil || rev < 0 {
		return 0, fiber.NewError(fiber.StatusBadRequest, "invalid revision")
	}
	return rev, nil
}

// getRevision handles GET …/history/:rev: the deck as it was.
func getRevision(store *lib.InitStore, padId string, c fiber.Ctx) error {
	rev, err := revisionOf(c)
	if err != nil {
		return err
	}
	deck, _, err := store.Handler.SlidesManager().At(padId, rev)
	if err != nil {
		return historyError(err)
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(fiber.Map{"rev": rev, "deck": deck})
}

// restoreRevision handles POST …/history/:rev/restore. What differs between
// now and then is changed back with ordinary ops: everyone sees it, the
// versions in between stay in the history, and restoring the last of them
// undoes the restore.
func restoreRevision(store *lib.InitStore, a access) fiber.Handler {
	return func(c fiber.Ctx) error {
		author, err := a.author(c, true)
		if err != nil {
			return err
		}
		padId, err := docaccess.Existing(store, c.Params("pad"), "slides")
		if err != nil {
			return err
		}
		rev, err := revisionOf(c)
		if err != nil {
			return err
		}
		unlock, err := store.PadManager.LockPad(padId)
		if err != nil {
			return fiber.NewError(fiber.StatusServiceUnavailable, "the presentation is not available right now")
		}
		defer unlock()

		manager := store.Handler.SlidesManager()
		doc, err := manager.Copy(padId)
		if err != nil {
			return historyError(err)
		}
		then, _, err := manager.At(padId, rev)
		if err != nil {
			return historyError(err)
		}
		want, err := slidesfmt.FromDeck(then)
		if err != nil {
			return historyError(err)
		}
		head := doc.Head()
		ops, _, err := slidesfmt.Merge(doc, doc.Deck().Clone(), head, want, author, slidesfmt.PushID("restore", strconv.Itoa(rev), strconv.Itoa(head)))
		if err != nil {
			return historyError(err)
		}
		if err := Store(store, padId, author, ops); err != nil {
			return fiber.NewError(fiber.StatusServiceUnavailable, "not everything could be stored, please try again")
		}
		return c.JSON(fiber.Map{"changes": len(ops), "head": doc.Head()})
	}
}

func historyError(err error) error {
	if errors.Is(err, slidesdoc.ErrNoRevision) {
		return fiber.NewError(fiber.StatusNotFound, "no such revision")
	}
	return fiber.NewError(fiber.StatusInternalServerError, "the history is not available")
}
