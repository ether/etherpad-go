// Package slidesio holds the HTTP routes of presentations.
package slidesio

import (
	"github.com/ether/etherpad-go/lib"
	"github.com/ether/etherpad-go/lib/api/docaccess"
	"github.com/ether/etherpad-go/lib/models/db"
	"github.com/ether/etherpad-go/lib/pptx"
	"github.com/gofiber/fiber/v3"
)

// Init registers the presentation routes.
func Init(store *lib.InitStore) {
	store.C.Get("/d/:pad/export.pptx", ExportDeck(store))
	// The editor and the command line without a token; and for tokens.
	for path, a := range map[string]access{"/d/:pad": pageAccess{store}, TokenPath + ":pad": tokenAccess{store}} {
		store.C.Post(path+"/assets", withDeck(store, a, true, func(c fiber.Ctx, padId string) error { return uploadAsset(store, padId, c) }))
		store.C.Get(path+"/assets/:hash", withDeck(store, a, false, func(c fiber.Ctx, padId string) error { return getAsset(store, padId, c) }))
		store.C.Get(path+"/folder", withDeck(store, a, false, func(c fiber.Ctx, padId string) error { return getFolder(store, padId, c) }))
		store.C.Post(path+"/folder", pushFolder(store, a))
		store.C.Get(path+"/history", withDeck(store, a, false, func(c fiber.Ctx, padId string) error { return getHistory(store, padId, c) }))
		store.C.Get(path+"/history/:rev", withDeck(store, a, false, func(c fiber.Ctx, padId string) error { return getRevision(store, padId, c) }))
		store.C.Post(path+"/history/:rev/restore", restoreRevision(store, a))
	}
}

// ExportDeck handles GET /d/:pad/export.pptx.
func ExportDeck(store *lib.InitStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := c.Params("pad")
		if _, err := docaccess.CheckGrant(c, store, id, false); err != nil {
			return err
		}
		padId, err := docaccess.Existing(store, id, "slides")
		if err != nil {
			return err
		}
		deck, _, err := store.Handler.SlidesManager().Snapshot(padId)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "could not load the presentation")
		}
		data, err := pptx.Export(deck, func(hash string) (*db.SlidesAssetDB, error) {
			return store.Store.GetSlidesAsset(padId, hash)
		})
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "could not export the presentation")
		}
		// The name in the URL, so a read-only link does not give the pad away.
		c.Attachment(id + ".pptx")
		c.Set(fiber.HeaderContentType, "application/vnd.openxmlformats-officedocument.presentationml.presentation")
		return c.Send(data)
	}
}
