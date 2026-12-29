package slidesio

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"hash/fnv"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"sync"

	"github.com/ether/etherpad-go/lib"
	"github.com/ether/etherpad-go/lib/models/db"
	"github.com/gofiber/fiber/v3"
)

const (
	// maxAsset is the size of one image. The server takes requests up to
	// 4 MiB; the editor scales larger images down before it sends them.
	maxAsset = 4_000_000
	// maxPixels keeps out small files that unpack to huge images.
	maxPixels = 100_000_000
	// maxAssets is what the images of one presentation may take together.
	maxAssets = 250_000_000
)

// uploadLocks serialize the uploads into a presentation, so that uploads at
// the same moment do not pass the limit together. By pad id.
var uploadLocks [64]sync.Mutex

// uploadAsset takes an image (PNG, JPEG or GIF) as the request's body and
// answers its hash, by which an element of the deck names it, and its size
// in pixels.
func uploadAsset(store *lib.InitStore, padId string, c fiber.Ctx) error {
	// Raw: a compressed body is not unpacked.
	data := bytes.Clone(c.BodyRaw())
	if len(data) > maxAsset {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "the image is too large")
	}
	// The content decides what it is, not what the request says.
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 {
		return fiber.NewError(fiber.StatusUnsupportedMediaType, "not a PNG, JPEG or GIF image")
	}
	if int64(config.Width)*int64(config.Height) > maxPixels {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "the image has too many pixels")
	}
	sum := sha256.Sum256(data)
	asset := db.SlidesAssetDB{Hash: hex.EncodeToString(sum[:]), Mime: "image/" + format, Data: data}

	h := fnv.New32a()
	_, _ = h.Write([]byte(padId))
	lock := &uploadLocks[h.Sum32()%uint32(len(uploadLocks))]
	lock.Lock()
	defer lock.Unlock()
	mime, err := store.Store.SlidesAssetMime(padId, asset.Hash)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "could not store the image")
	}
	if mime == "" {
		size, err := store.Store.SlidesAssetsSize(padId)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "could not store the image")
		}
		if size+int64(len(data)) > maxAssets {
			return fiber.NewError(fiber.StatusInsufficientStorage, "the images of this presentation are too large together")
		}
		if err := store.Store.SaveSlidesAsset(padId, asset); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "could not store the image")
		}
	}
	return c.JSON(fiber.Map{"hash": asset.Hash, "width": config.Width, "height": config.Height})
}

// getAsset sends an image of the presentation.
func getAsset(store *lib.InitStore, padId string, c fiber.Ctx) error {
	asset, err := store.Store.GetSlidesAsset(padId, c.Params("hash"))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "could not load the image")
	}
	if asset == nil {
		return fiber.NewError(fiber.StatusNotFound, "image not found")
	}
	c.Set(fiber.HeaderContentType, asset.Mime)
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	c.Set(fiber.HeaderContentSecurityPolicy, "default-src 'none'; sandbox")
	// The hash names these bytes for good; private, as reading needs
	// access to the pad.
	c.Set(fiber.HeaderCacheControl, "private, max-age=31536000, immutable")
	return c.Send(asset.Data)
}
