package core

import (
	"crypto/rand"
	"encoding/base32"
	"strings"
)

var small = base32.NewEncoding("abcdefghijkmnpqrstuvwxyz23456789").WithPadding(base32.NoPadding)

// Secret returns n random bytes as letters and digits that nobody mixes up.
func Secret(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return small.EncodeToString(b)
}

// Password is a new password for a person or a database: 24 characters in groups.
func Password() string {
	s := Secret(15)
	return strings.ToUpper(s[:1]) + s[1:8] + "-" + s[8:16] + "-" + s[16:24]
}
