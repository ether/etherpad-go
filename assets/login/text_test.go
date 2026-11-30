package login

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/a-h/templ"
)

func TestTexts(t *testing.T) {
	tr := NewT("de", "ltr", map[string]map[string]string{
		"en": {"login.heading": "Log in to $1", "login.username": "Username"},
		"de": {"login.heading": "Bei $1 anmelden", "login.username": ""},
	})
	cases := map[string][2]string{
		"own language":            {tr.Get("login.heading", "Etherpad"), "Bei Etherpad anmelden"},
		"empty falls back to en":  {tr.Get("login.username"), "Username"},
		"missing: built-in":       {tr.Get("login.submit"), "Log in"},
		"unknown key: the key":    {tr.Get("nope"), "nope"},
		"missing argument stays":  {NewT("en", "", nil).Get("login.changePassword.tooShort"), "The password needs at least $1 characters"},
		"a $ that is no argument": {fill("costs $5 and $x", []string{"a", "b", "c", "d", "e"}), "costs e and $x"},
	}
	for name, c := range cases {
		if c[0] != c[1] {
			t.Errorf("%s: got %q, want %q", name, c[0], c[1])
		}
	}
	if d := NewT("", "", nil); d.Lang != "en" || d.Dir != "ltr" {
		t.Errorf("defaults: %+v", d)
	}
}

func TestRichEscapesTheText(t *testing.T) {
	tr := NewT("en", "ltr", map[string]map[string]string{"en": {"k": "<b>$1</b> & $2"}})
	strong := templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		_, err := w.Write([]byte("<strong>x</strong>"))
		return err
	})
	var buf bytes.Buffer
	if err := tr.Rich("k", strong).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	if got, want := buf.String(), "&lt;b&gt;<strong>x</strong>&lt;/b&gt; &amp; $2"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNegotiate(t *testing.T) {
	has := func(l string) (string, bool) {
		switch l {
		case "de", "en", "pt-br":
			return l, true
		case "pt-BR":
			return "pt-br", true
		}
		return "", false
	}
	for header, want := range map[string]string{
		"en-US,en;q=0.9":    "en",
		"de-DE,de;q=0.9,en": "de",
		"fr-FR, de;q=0.5":   "de",
		"pt-BR":             "pt-br",
		"*":                 "",
		"":                  "",
		"xx, yy-ZZ;q=0.2":   "",
	} {
		if got := Negotiate(header, has); got != want {
			t.Errorf("%q: got %q, want %q", header, got, want)
		}
	}
}

// The built-in texts are the English locale's: they must not drift apart,
// and every language that translates the login pages translates all of it.
func TestBuiltinMatchesTheLocales(t *testing.T) {
	read := func(lang string) map[string]string {
		raw, err := os.ReadFile("../locales/" + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]any
		if err := json.Unmarshal(raw, &all); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for k, v := range all {
			if s, ok := v.(string); ok && strings.HasPrefix(k, "login.") {
				out[k] = s
			}
		}
		return out
	}
	en := read("en")
	if len(en) != len(builtin) {
		t.Errorf("en.json has %d login texts, built-in %d", len(en), len(builtin))
	}
	for k, v := range builtin {
		if en[k] != v {
			t.Errorf("%s: en.json %q, built-in %q", k, en[k], v)
		}
	}
	for k := range read("de") {
		if _, ok := builtin[k]; !ok {
			t.Errorf("de.json has unknown key %s", k)
		}
	}
	if de := read("de"); len(de) != len(builtin) {
		t.Errorf("de.json translates %d of %d login texts", len(de), len(builtin))
	}
}
