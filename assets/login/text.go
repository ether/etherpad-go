package login

import (
	"context"
	"html"
	"io"
	"strconv"
	"strings"

	"github.com/a-h/templ"
)

// T holds the texts of the login, password and consent pages in one
// language. The texts live in the locale files (assets/locales/*.json,
// keys "login.*"), so they are translated like the rest of Etherpad;
// english is the fallback for a missing key or language, and the built-in
// texts below are the fallback when no locale is loaded (tests).
type T struct {
	// Lang and Dir are the page's lang and dir attributes.
	Lang string
	Dir  string
	// texts of Lang, then of English.
	texts, fallback map[string]string
}

// NewT gives the texts of lang from locales (language tag -> key -> text).
func NewT(lang, dir string, locales map[string]map[string]string) T {
	if lang == "" {
		lang = "en"
	}
	if dir == "" {
		dir = "ltr"
	}
	return T{Lang: lang, Dir: dir, texts: locales[lang], fallback: locales["en"]}
}

// Get is the text of key, with $1, $2 … replaced by args.
func (t T) Get(key string, args ...string) string {
	s, ok := t.texts[key]
	if !ok || s == "" {
		s, ok = t.fallback[key]
	}
	if !ok || s == "" {
		s = builtin[key]
	}
	if s == "" {
		s = key
	}
	return fill(s, args)
}

// Rich renders the text of key as HTML: the text is escaped, and $1, $2 …
// become the given components (e.g. a name in <strong>).
func (t T) Rich(key string, args ...templ.Component) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		parts := placeholders(t.Get(key))
		for _, p := range parts {
			if p.arg > 0 && p.arg <= len(args) {
				if err := args[p.arg-1].Render(ctx, w); err != nil {
					return err
				}
				continue
			}
			text := p.text
			if p.arg > 0 {
				// No component for it: keep the placeholder, like Get.
				text = "$" + strconv.Itoa(p.arg)
			}
			if _, err := io.WriteString(w, html.EscapeString(text)); err != nil {
				return err
			}
		}
		return nil
	})
}

type part struct {
	text string
	arg  int // 1-based placeholder number, 0 for text
}

// placeholders splits s at $1 … $9; any other "$" is text.
func placeholders(s string) []part {
	var out []part
	var text strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '$' && i+1 < len(s) && s[i+1] >= '1' && s[i+1] <= '9' {
			if text.Len() > 0 {
				out = append(out, part{text: text.String()})
				text.Reset()
			}
			out = append(out, part{arg: int(s[i+1] - '0')})
			i++
			continue
		}
		text.WriteByte(s[i])
	}
	if text.Len() > 0 {
		out = append(out, part{text: text.String()})
	}
	return out
}

func fill(s string, args []string) string {
	var b strings.Builder
	for _, p := range placeholders(s) {
		if p.arg > 0 {
			if p.arg <= len(args) {
				b.WriteString(args[p.arg-1])
			} else {
				b.WriteString("$" + strconv.Itoa(p.arg))
			}
			continue
		}
		b.WriteString(p.text)
	}
	return b.String()
}

// builtin are the English texts, used when no locale is loaded. They match
// assets/locales/en.json.
var builtin = map[string]string{
	"login.pageTitle":               "Log in – $1",
	"login.heading":                 "Log in to $1",
	"login.username":                "Username",
	"login.password":                "Password",
	"login.submit":                  "Log in",
	"login.error.invalid":           "Username or password invalid",
	"login.error.locked":            "Too many failed logins. Please try again in 15 minutes.",
	"login.changePassword.heading":  "New password for $1",
	"login.changePassword.intro":    "Please choose a new password before you log in to $1 for the first time.",
	"login.changePassword.new":      "New password",
	"login.changePassword.repeat":   "Repeat new password",
	"login.changePassword.submit":   "Set password and log in",
	"login.changePassword.mismatch": "The passwords do not match",
	"login.changePassword.same":     "Choose a password different from the current one",
	"login.changePassword.failed":   "The password could not be changed",
	"login.changePassword.tooShort": "The password needs at least $1 characters",
	"login.consent.pageTitle":       "Allow access – $1",
	"login.consent.heading":         "Allow access?",
	"login.consent.unknownApp":      "An application",
	"login.consent.wants":           "$1 wants to access Etherpad as $2.",
	"login.consent.note":            "It registered itself; its name is not verified. After you allow it, you go back to $1. It can never do more than you can, and you can end its access at any time under “My tokens”.",
	"login.consent.allow":           "Allow:",
	"login.consent.pads":            "Only these pads (empty: all you may use)",
	"login.consent.padsExample":     "e.g. notes-*",
	"login.consent.deny":            "Deny",
	"login.consent.accept":          "Allow",
	"login.consent.noScope":         "Choose at least one right.",
	"login.consent.badPattern":      "The pad pattern is invalid.",
}

// Negotiate picks the first language of an Accept-Language header that
// is available (exact tag, any case; else its primary subtag), or "".
// Quality values are not weighed: browsers list languages by preference.
func Negotiate(acceptLanguage string, available func(lang string) (string, bool)) string {
	for _, raw := range strings.Split(acceptLanguage, ",") {
		tag := strings.TrimSpace(strings.SplitN(raw, ";", 2)[0])
		if tag == "" || tag == "*" {
			continue
		}
		if code, ok := available(tag); ok {
			return code
		}
		if i := strings.Index(tag, "-"); i > 0 {
			if code, ok := available(tag[:i]); ok {
				return code
			}
		}
	}
	return ""
}
