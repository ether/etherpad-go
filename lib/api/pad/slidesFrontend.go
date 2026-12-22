package pad

import (
	"github.com/a-h/templ"
	"github.com/ether/etherpad-go/lib/settings"
	"github.com/ether/etherpad-go/lib/utils"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"

	slidesAsset "github.com/ether/etherpad-go/assets/slides"
)

// HandleSlidesOpen serves the presentation editor for /d/:pad. The deck is
// opened (or created) when the page joins over the websocket.
func HandleSlidesOpen(c fiber.Ctx, s *settings.Settings) error {
	padName := c.Params("pad")
	jsFilePath := "../js/slides/assets/slides.js?v=" + utils.RandomVersionString
	comp := slidesAsset.SlidesIndex(padName, jsFilePath, SlidesPage(s))
	return adaptor.HTTPHandler(templ.Handler(comp))(c)
}

// SlidesPage describes the <html> element of the presentation page; it
// takes the same theme and accent as the spreadsheet.
func SlidesPage(s *settings.Settings) slidesAsset.Page {
	p := SheetPage(s)
	return slidesAsset.Page{Theme: p.Theme, DarkMode: p.DarkMode, Style: p.Style}
}
