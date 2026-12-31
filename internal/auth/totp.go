// This file comes from Gocker.

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"

	"rsc.io/qr"

	"github.com/boracomet/gockpit/internal/core"
)

const (
	totpPeriod    = 30 // seconds
	recoveryCount = 10
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

func NewTOTPSecret() string {
	b := make([]byte, sha1.Size)
	_, _ = rand.Read(b)
	return totpEncoding.EncodeToString(b)
}

// totpAt is the 6-digit code of RFC 6238 (RFC 4226 with a time counter) for one time step.
func totpAt(key []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	at := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[at:at+4])&0x7fffffff)%1_000_000)
}

// MatchTOTP finds the time step a code belongs to, one step early or late included.
// The caller must still make sure that the step was not used before.
func MatchTOTP(secret, code string, now time.Time) (step int64, ok bool) {
	key, err := totpEncoding.DecodeString(secret)
	if err != nil || len(key) == 0 || len(code) != 6 {
		return 0, false
	}
	current := now.Unix() / totpPeriod
	for s := current - 1; s <= current+1; s++ {
		if subtle.ConstantTimeCompare([]byte(totpAt(key, s)), []byte(code)) == 1 {
			step, ok = s, true
		}
	}
	return step, ok
}

// TOTPURI is what authenticator apps read from the QR code.
func TOTPURI(name, email, secret string) string {
	name = strings.ReplaceAll(name, ":", " ")
	return "otpauth://totp/" + url.PathEscape(name) + ":" + url.PathEscape(email) + "?secret=" + secret + "&issuer=" + url.PathEscape(name) + "&algorithm=SHA1&digits=6&period=30"
}

func QRDataURI(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG()), nil
}

// QRText draws the same picture with characters, black on white in every terminal.
func QRText(text string) (string, error) {
	code, err := qr.Encode(text, qr.L)
	if err != nil {
		return "", err
	}
	const edge = 2
	var b strings.Builder
	for y := -edge; y < code.Size+edge; y += 2 { // one character is two points high
		b.WriteString("  \x1b[38;5;16;48;5;231m")
		for x := -edge; x < code.Size+edge; x++ {
			b.WriteString([]string{" ", "▄", "▀", "█"}[bit(code.Black(x, y))<<1|bit(code.Black(x, y+1))])
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String(), nil
}

func bit(on bool) int {
	if on {
		return 1
	}
	return 0
}

// NewRecoveryCodes returns 10 codes such as "abcd-efgh-jkmn-pqrs" (80 random bits each).
func NewRecoveryCodes() []string {
	out := make([]string, recoveryCount)
	for i := range out {
		s := core.Secret(10)
		out[i] = s[:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:]
	}
	return out
}

// CleanCode removes what people add when they type or paste a code.
func CleanCode(s string) string {
	if len(s) > 64 {
		return ""
	}
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "", "\u00a0", "", "\t", "", "\n", "").Replace(s))
}

// HashRecovery binds a code to its owner, so equal rows of two people would still differ.
func HashRecovery(userID, code string) string {
	sum := sha256.Sum256([]byte("recovery:" + userID + ":" + CleanCode(code)))
	return hex.EncodeToString(sum[:])
}
