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
	store.C.Post("/d/:pad/assets", UploadAsset(store))
	store.C.Get("/d/:pad/assets/:hash", GetAsset(store))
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
