package slidesio

import (
	"strings"

	"github.com/ether/etherpad-go/lib"
	"github.com/ether/etherpad-go/lib/accounts"
	"github.com/ether/etherpad-go/lib/api/docaccess"
	"github.com/ether/etherpad-go/lib/tokens"
	"github.com/gofiber/fiber/v3"
)

// TokenPath is where requests with a token (admin page: Tokens) find the
// routes that others find under /d/. The access check of the pages does not
// know tokens, so these routes check them.
const TokenPath = "/api/decks/"

// access tells who a request may read or change a presentation as.
type access interface {
	// author authorizes the request and returns its author.
	author(c fiber.Ctx, write bool) (string, error)
	// mayCreate reports whether the request may create the pad.
	mayCreate(c fiber.Ctx, padId string) error
}

// pageAccess is that of the pages: the login, the cookies.
type pageAccess struct{ store *lib.InitStore }

func (a pageAccess) author(c fiber.Ctx, write bool) (string, error) {
	if write {
		if err := docaccess.FromThisSite(c); err != nil {
			return "", err
		}
	}
	return docaccess.CheckGrant(c, a.store, c.Params("pad"), write)
}

// The access check refuses a pad that is missing and may not be created.
func (a pageAccess) mayCreate(c fiber.Ctx, padId string) error {
	_, err := docaccess.CheckGrant(c, a.store, padId, true)
	return err
}

// tokenAccess is that of a token in the Authorization header, with the same
// scopes as for the HTTP API and MCP.
type tokenAccess struct{ store *lib.InitStore }

func (a tokenAccess) use(c fiber.Ctx) (*tokens.Use, error) {
	key, ok := strings.CutPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ")
	if !ok {
		return nil, fiber.NewError(fiber.StatusUnauthorized, "a token is needed")
	}
	use, err := tokens.For(a.store.Store, a.store.RetrievedSettings).Authenticate(strings.TrimSpace(key), c.IP())
	if err != nil {
		return nil, fiber.NewError(fiber.StatusUnauthorized, "invalid token")
	}
	return use, nil
}

func (a tokenAccess) author(c fiber.Ctx, write bool) (string, error) {
	use, err := a.use(c)
	if err != nil {
		return "", err
	}
	id := c.Params("pad")
	rom := a.store.SecurityManager.ReadOnlyManager
	real := id
	if rom.IsReadOnlyID(&id) {
		// Read-only links are for people; whoever has a token has rights
		// on the pad itself.
		padId, err := rom.GetPadId(id)
		if write || err != nil || padId == nil {
			return "", fiber.NewError(fiber.StatusForbidden, "accessDenied")
		}
		real = *padId
	}
	scope := accounts.ScopePadRead
	if write {
		scope = accounts.ScopePadWrite
	}
	if !use.Grants.Has(scope, real) {
		return "", fiber.NewError(fiber.StatusForbidden, "accessDenied")
	}
	if !write {
		return "", nil
	}
	author, err := accounts.For(a.store.Store).HolderAuthorOf(use.Account.ID, func(name string) (string, error) {
		created, err := a.store.AuthorManager.CreateAuthor(&name)
		if err != nil {
			return "", err
		}
		return created.Id, nil
	})
	if err != nil {
		return "", fiber.NewError(fiber.StatusInternalServerError, "the token's author is not available")
	}
	if a.store.AuthorManager.IsErased(author) {
		return "", fiber.NewError(fiber.StatusForbidden, "the author of this token's account was erased")
	}
	return author, nil
}

func (a tokenAccess) mayCreate(c fiber.Ctx, padId string) error {
	use, err := a.use(c)
	if err != nil {
		return err
	}
	for _, scope := range []string{accounts.ScopePadCreate, accounts.ScopePadWrite} {
		if !use.Grants.Has(scope, padId) {
			return fiber.NewError(fiber.StatusForbidden, "accessDenied")
		}
	}
	return nil
}

// withDeck authorizes a request and runs fn on the presentation it names.
func withDeck(store *lib.InitStore, a access, write bool, fn func(c fiber.Ctx, padId string) error) fiber.Handler {
	return func(c fiber.Ctx) error {
		if _, err := a.author(c, write); err != nil {
			return err
		}
		padId, err := docaccess.Existing(store, c.Params("pad"), "slides")
		if err != nil {
			return err
		}
		return fn(c, padId)
	}
}
