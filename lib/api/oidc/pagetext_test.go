package oidc

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/ether/etherpad-go/lib/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Issue #571: the login page was hard-coded to lang="de" with a German
// heading and English form.
func TestLoginPageLanguage(t *testing.T) {
	old := locales
	locales = func() map[string]map[string]string {
		return map[string]map[string]string{
			"en": {"login.heading": "Log in to $1", "login.username": "Username"},
			"de": {"login.heading": "Bei $1 anmelden", "login.username": "Benutzername",
				"login.error.invalid": "Benutzername oder Passwort ungültig"},
			"pt-br": {"login.heading": "Entrar em $1"},
			// The pad is translated, the login pages are not.
			"fr": {"pad.toolbar.bold.title": "Gras"},
		}
	}
	t.Cleanup(func() { locales = old })

	ts := newTestServer(t, db.NewMemoryDataStore())
	loginURL := ts.startAuth(t, "openid")

	page := func(t *testing.T, header, cookie string) string {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, ts.URL+loginURL, nil)
		require.NoError(t, err)
		if header != "" {
			req.Header.Set("Accept-Language", header)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "language", Value: cookie})
		}
		resp, err := ts.client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { resp.Body.Close() })
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return body(t, resp)
	}

	t.Run("english browser", func(t *testing.T) {
		b := page(t, "en-US,en;q=0.9", "")
		assert.Contains(t, b, `<html lang="en" dir="ltr">`)
		// The client's display name.
		assert.Contains(t, b, `<h1 class="login-title">Log in to Admin</h1>`)
		assert.Contains(t, b, `>Username</label>`)
		assert.NotContains(t, b, "Login zu")
	})
	t.Run("german browser", func(t *testing.T) {
		b := page(t, "de-DE,de;q=0.9,en;q=0.8", "")
		assert.Contains(t, b, `<html lang="de" dir="ltr">`)
		assert.Contains(t, b, `<h1 class="login-title">Bei Admin anmelden</h1>`)
		assert.Contains(t, b, `>Benutzername</label>`)
		// A text without German falls back to English, not to the key.
		assert.Contains(t, b, `type="submit" value="Log in"`)
	})
	t.Run("region and case", func(t *testing.T) {
		assert.Contains(t, page(t, "pt-BR", ""), `<html lang="pt-br"`)
	})
	t.Run("unknown language: english", func(t *testing.T) {
		assert.Contains(t, page(t, "xx-YY, *", ""), `<html lang="en"`)
	})
	t.Run("login pages not translated: english, also as lang", func(t *testing.T) {
		assert.Contains(t, page(t, "fr-FR,fr;q=0.9", ""), `<html lang="en"`)
		assert.Contains(t, page(t, "fr-FR,de;q=0.5", ""), `<html lang="de"`)
	})
	t.Run("the language picked in the pad wins", func(t *testing.T) {
		assert.Contains(t, page(t, "de-DE", "en"), `<html lang="en"`)
		assert.Contains(t, page(t, "en-US", "de"), `<html lang="de"`)
	})
	t.Run("padOptions.lang without a browser language", func(t *testing.T) {
		de := "de"
		ts.auth.retrievedSettings.PadOptions.Lang = &de
		t.Cleanup(func() { ts.auth.retrievedSettings.PadOptions.Lang = nil })
		assert.Contains(t, page(t, "", ""), `<html lang="de"`)
		assert.Contains(t, page(t, "en", ""), `<html lang="en"`)
	})
	t.Run("error message in the page language", func(t *testing.T) {
		u, err := url.Parse(loginURL)
		require.NoError(t, err)
		form := url.Values{"authRequestID": {u.Query().Get("authRequestID")}, "username": {"admin"}, "password": {"nope"}}
		req, err := http.NewRequest(http.MethodPost, ts.URL+loginPath, strings.NewReader(form.Encode()))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept-Language", "de")
		resp, err := ts.client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { resp.Body.Close() })
		assert.Contains(t, body(t, resp), "Benutzername oder Passwort ungültig")
	})
}
