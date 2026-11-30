package oidc

import (
	"net/http"
	"strings"

	"github.com/ether/etherpad-go/assets/login"
	"github.com/ether/etherpad-go/lib/hooks"
)

// locales are the loaded translations (language -> key -> text); a var so
// tests can use their own.
var locales = hooks.AllLocales

// available reports whether the login pages are translated to lang (any
// case) and its spelling in the locale files. A language without them would
// give an English page marked as another language: English is used then.
func available(all map[string]map[string]string) func(string) (string, bool) {
	translated := func(code string) bool { return all[code]["login.heading"] != "" }
	return func(lang string) (string, bool) {
		if translated(lang) {
			return lang, true
		}
		for code := range all {
			if strings.EqualFold(code, lang) && translated(code) {
				return code, true
			}
		}
		return "", false
	}
}

// pageLanguage is the language of the login, password and consent pages:
// the language picked in the pad (cookie "language"), else the browser's
// (Accept-Language), else padOptions.lang, else English.
func (a *Authenticator) pageLanguage(req *http.Request, all map[string]map[string]string) string {
	has := available(all)
	if c, err := req.Cookie("language"); err == nil {
		if code, ok := has(c.Value); ok {
			return code
		}
	}
	if lang := login.Negotiate(req.Header.Get("Accept-Language"), has); lang != "" {
		return lang
	}
	if s := a.retrievedSettings; s != nil && s.PadOptions.Lang != nil {
		if code, ok := has(*s.PadOptions.Lang); ok {
			return code
		}
	}
	return "en"
}

// texts are the page texts in the request's language.
func (a *Authenticator) texts(req *http.Request) login.T {
	all := locales()
	lang := a.pageLanguage(req, all)
	dir := "ltr"
	if info, ok := hooks.AvailableLangs[lang]; ok && info.Direction == "rtl" {
		dir = "rtl"
	}
	return login.NewT(lang, dir, all)
}

func (a *Authenticator) title() string {
	if a.retrievedSettings == nil {
		return ""
	}
	return a.retrievedSettings.Title
}
