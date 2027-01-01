// Package core holds what the panel and the engine share: texts, errors, checks and the descriptions of sites.
package core

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Text is one sentence in the languages of the panel.
type Text struct {
	EN string `json:"en"`
	TR string `json:"tr"`
	Of string `json:"of,omitempty"` // what it was made of, for the languages that lie in files
}

func T(en, tr string) Text { return Text{EN: en, TR: tr} }

// Tf fills values in. A Text among them is said in the same language as the rest.
func Tf(en, tr string, args ...any) Text {
	if len(args) == 0 && !strings.Contains(en, "%") {
		return T(en, tr)
	}
	mine, yours := args, args
	for n, a := range args {
		if t, ok := a.(Text); ok {
			if &mine[0] == &args[0] {
				mine, yours = slices.Clone(args), slices.Clone(args)
			}
			mine[n], yours[n] = t.EN, t.TR
		}
	}
	return Text{EN: fmt.Sprintf(en, mine...), TR: fmt.Sprintf(tr, yours...), Of: keep(en, args)}
}

// In returns the text in a language. English stands in for every language the text does not have.
func (t Text) In(locale string) string {
	switch {
	case locale == "en" || locale == "":
		return t.EN
	case strings.HasPrefix(locale, "tr"):
		return cmp.Or(t.TR, t.EN)
	}
	return t.other(locale)
}

func (t Text) String() string { return t.EN }

// Error is a problem a person can read. It travels from the engine through the panel to the page.
type Error struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
	Field  string `json:"field,omitempty"`
	Msg    Text   `json:"message"`
	cause  error
}

func (e *Error) Error() string {
	if e.cause != nil {
		return e.Msg.EN + " (" + e.cause.Error() + ")"
	}
	return e.Msg.EN
}

func (e *Error) Unwrap() error { return e.cause }

// With keeps the technical reason for the log. It never reaches the page.
func (e *Error) With(cause error) *Error {
	c := *e
	c.cause = cause
	return &c
}

func Bad(field string, msg Text) *Error {
	return &Error{Status: 422, Code: "invalid", Field: field, Msg: msg}
}

func Conflict(msg Text) *Error { return &Error{Status: 409, Code: "conflict", Msg: msg} }

var (
	ErrNotFound = &Error{Status: 404, Code: "not_found", Msg: T("We could not find that.", "Bunu bulamadık.")}
	ErrLogin    = &Error{Status: 401, Code: "unauthorized", Msg: T("Please sign in.", "Lütfen giriş yapın.")}
	ErrDenied   = &Error{Status: 403, Code: "forbidden", Msg: T("Your account may not do this.", "Hesabınızın buna yetkisi yok.")}
	ErrTooMany  = &Error{Status: 429, Code: "too_many", Msg: T("Too many attempts. Please wait a moment.", "Çok fazla deneme yapıldı. Lütfen biraz bekleyin.")}
	ErrServer   = &Error{Status: 500, Code: "internal", Msg: T("Something went wrong on the server. The details are in the log.", "Sunucuda bir sorun oluştu. Ayrıntılar günlükte.")}
)

// AsError turns every error into one that can be shown. Unknown ones stay vague on purpose.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return ErrServer.With(err)
}

// Clip makes what somebody else said fit to be shown: one line, not too long.
func Clip(s string, most int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))), " ")
	if len(s) > most {
		s = strings.ToValidUTF8(s[:most], "") + "…"
	}
	return s
}
