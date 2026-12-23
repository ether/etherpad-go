package sheetio

import (
	"net/url"

	"github.com/ether/etherpad-go/lib"
	"github.com/ether/etherpad-go/lib/api/docaccess"
	"github.com/ether/etherpad-go/lib/sheet"
	"github.com/ether/etherpad-go/lib/xlsx"
	"github.com/gofiber/fiber/v3"
)

// fromThisSite refuses a changing request a browser sent for another site
// (a form or fetch on a foreign page, which carries this site's cookies).
// The browser says where it came from in Sec-Fetch-Site; older browsers
// send at least Origin on a POST. Requests without either (not from a
// browser) pass: they hold no visitor's cookies.
func fromThisSite(c fiber.Ctx) error {
	switch c.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return nil
	case "":
	default:
		return fiber.NewError(fiber.StatusForbidden, "cross-site request")
	}
	origin := c.Get(fiber.HeaderOrigin)
	if origin == "" {
		return nil
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host != c.Host() {
		return fiber.NewError(fiber.StatusForbidden, "cross-site request")
	}
	return nil
}

// ImportSheet handles POST /s/:pad/import (multipart "file"), replacing the
// sheet's workbook and notifying connected clients to reload.
func ImportSheet(store *lib.InitStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		padId := c.Params("pad")
		if err := fromThisSite(c); err != nil {
			return err
		}
		// Same lock as SHEET_OPs, so an import can't interleave with an op.
		unlock, err := store.PadManager.LockPad(padId)
		if err != nil {
			return c.Status(503).SendString("Pad temporarily unavailable")
		}
		defer unlock()
		if _, err := docaccess.CheckGrant(c, store, padId, true); err != nil {
			return err
		}

		fileHeader, err := c.FormFile("file")
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "missing file")
		}
		if max := store.RetrievedSettings.ImportMaxFileSize; max > 0 && fileHeader.Size > int64(max) {
			return fiber.NewError(fiber.StatusBadRequest, "maxFileSize")
		}
		file, err := fileHeader.Open()
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "uploadFailed")
		}
		defer file.Close()

		snap, err := xlsx.Import(file)
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid xlsx: "+err.Error())
		}
		wb := sheet.WorkbookFromSnapshot(snap)
		if err := store.Handler.SheetManager().SetWorkbook(padId, wb); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		store.Handler.BroadcastSheetReload(padId)
		return c.JSON(fiber.Map{"code": 0, "message": "ok"})
	}
}

// ExportSheet handles GET /s/:pad/export.xlsx.
func ExportSheet(store *lib.InitStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		padId := c.Params("pad")
		if _, err := docaccess.CheckGrant(c, store, padId, false); err != nil {
			return err
		}
		padId, err := docaccess.Existing(store, padId, "sheet")
		if err != nil {
			return err
		}

		snap, _, err := store.Handler.SheetManager().Snapshot(padId)
		if err != nil {
			return fiber.NewError(fiber.StatusNotFound, "sheet not found")
		}
		data, err := xlsx.Export(sheet.WorkbookFromSnapshot(snap))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		c.Set(fiber.HeaderContentType, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		c.Set(fiber.HeaderContentDisposition, `attachment; filename="`+padId+`.xlsx"`)
		return c.Send(data)
	}
}
