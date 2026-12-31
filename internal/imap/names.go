package imap

import (
	"encoding/base64"
	"strings"
	"unicode/utf16"
)

var letters = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+,").WithPadding(base64.NoPadding)

// Plain turns the name of a folder into text for people. IMAP writes everything outside ASCII as "&…-".
func Plain(s string) string {
	var out strings.Builder
	for {
		a, rest, ok := strings.Cut(s, "&")
		out.WriteString(a)
		if !ok {
			return out.String()
		}
		code, after, ok := strings.Cut(rest, "-")
		if !ok {
			return out.String() + "&" + rest
		}
		if s = after; code == "" {
			out.WriteByte('&')
			continue
		}
		b, err := letters.DecodeString(code)
		if err != nil || len(b)%2 != 0 {
			out.WriteString("&" + code + "-")
			continue
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		}
		out.WriteString(string(utf16.Decode(u)))
	}
}
