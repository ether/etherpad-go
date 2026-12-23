// Package docaccess resolves and authorizes the document an HTTP route
// names, for the routes of spreadsheets and presentations.
package docaccess

import (
	"github.com/ether/etherpad-go/lib"
	"github.com/gofiber/fiber/v3"
)

// CheckGrant authorizes the request for the pad, returning the author id:
// with the webaccess user and the author token cookie, as pad import and
// export do. write also needs write access (not through the read-only id,
// not with a readOnly authorization).
func CheckGrant(c fiber.Ctx, store *lib.InitStore, padId string, write bool) (string, error) {
	granted, err := store.SecurityManager.CheckRequestAccess(c, padId)
	if err != nil || granted == nil || granted.AccessStatus != "grant" {
		return "", fiber.NewError(fiber.StatusForbidden, "accessDenied")
	}
	if write && !store.SecurityManager.RequestCanModify(c, padId) {
		return "", fiber.NewError(fiber.StatusForbidden, "accessDenied")
	}
	return granted.AuthorId, nil
}

// Existing is the pad a request's id names, for routes that only read: a
// read-only id stands for its pad (CheckGrant enforces that it only reads),
// and the pad must exist and be of docType, so reading never creates one.
func Existing(store *lib.InitStore, id, docType string) (string, error) {
	notFound := fiber.NewError(fiber.StatusNotFound, docType+" not found")
	rom := store.SecurityManager.ReadOnlyManager
	if rom.IsReadOnlyID(&id) {
		padId, err := rom.GetPadId(id)
		if err != nil || padId == nil {
			return "", notFound
		}
		id = *padId
	}
	if ok, err := store.PadManager.DoesPadExist(id); err != nil || ok == nil || !*ok {
		return "", notFound
	}
	p, err := store.PadManager.GetTypedPad(id, docType, nil)
	if err != nil || p.DocumentType != docType {
		return "", notFound
	}
	return id, nil
}
