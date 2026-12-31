package stand

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math/big"

	"github.com/boracomet/gockpit/internal/auth"
	"github.com/boracomet/gockpit/internal/panel"
)

// Device pretends to be a phone with passkeys, together with the browser in front of it. The fields spoil its answers.
type Device struct {
	Alg    int64  // -7, -8 or -257
	Origin string // what the browser says where it is
	Host   string // another name than the one it was asked for
	Flags  byte   // instead of "there, and known to the device"
	Kind   string // another kind of answer
	Count  uint32
	Cross  bool
	id     []byte
	handle string
	key    crypto.Signer
}

func num(kind byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{kind<<5 | byte(n)}
	case n < 256:
		return []byte{kind<<5 | 24, byte(n)}
	}
	return binary.BigEndian.AppendUint16([]byte{kind<<5 | 25}, uint16(n))
}

func (d *Device) cborKey() []byte {
	n := func(v int64) []byte {
		if v < 0 {
			return num(1, uint64(-1-v))
		}
		return num(0, uint64(v))
	}
	b := func(v []byte) []byte { return append(num(2, uint64(len(v))), v...) }
	out := []byte{}
	add := func(parts ...[]byte) {
		for _, p := range parts {
			out = append(out, p...)
		}
	}
	switch k := d.key.Public().(type) {
	case *ecdsa.PublicKey:
		raw, _ := k.Bytes()
		add(num(5, 5), n(1), n(2), n(3), n(-7), n(-1), n(1), n(-2), b(raw[1:33]), n(-3), b(raw[33:]))
	case ed25519.PublicKey:
		add(num(5, 4), n(1), n(1), n(3), n(-8), n(-1), n(6), n(-2), b(k))
	case *rsa.PublicKey:
		add(num(5, 4), n(1), n(3), n(3), n(-257), n(-1), b(k.N.Bytes()), n(-2), b(big.NewInt(int64(k.E)).Bytes()))
	}
	return out
}

func (d *Device) data(host string, more byte) []byte {
	if d.Host != "" {
		host = d.Host
	}
	flags := d.Flags
	if flags == 0 {
		flags = 1 | 4
	}
	sum := sha256.Sum256([]byte(host))
	return binary.BigEndian.AppendUint32(append(sum[:], flags|more), d.Count)
}

func (d *Device) client(kind, challenge string) []byte {
	if d.Kind != "" {
		kind = d.Kind
	}
	raw := `{"type":"` + kind + `","challenge":"` + challenge + `","origin":"` + d.Origin + `","crossOrigin":`
	if d.Cross {
		return []byte(raw + "true}")
	}
	return []byte(raw + "false}")
}

// Make answers a question for a new passkey.
func (d *Device) Make(q panel.PasskeyQuestion) auth.Made {
	d.id = make([]byte, 32)
	_, _ = rand.Read(d.id)
	d.handle = q.User.ID
	switch d.Alg {
	case -8:
		_, d.key, _ = ed25519.GenerateKey(rand.Reader)
	case -257:
		d.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	default:
		d.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	data := append(d.data(q.Host, 64), make([]byte, 16)...)
	data = binary.BigEndian.AppendUint16(data, uint16(len(d.id)))
	data = append(append(data, d.id...), d.cborKey()...)
	object := num(5, 3)
	object = append(append(object, num(3, 3)...), "fmt"...)
	object = append(append(object, num(3, 4)...), "none"...)
	object = append(append(object, num(3, 7)...), "attStmt"...)
	object = append(object, num(5, 0)...)
	object = append(append(object, num(3, 8)...), "authData"...)
	object = append(append(object, num(2, uint64(len(data)))...), data...)
	return auth.Made{ID: d.ID(), Client: b64(d.client("webauthn.create", q.Challenge)), Object: b64(object)}
}

func (d *Device) ID() string { return base64.RawURLEncoding.EncodeToString(d.id) }

// Use answers a question with the passkey that Make made. It counts first.
func (d *Device) Use(q panel.PasskeyQuestion) auth.Shown {
	d.Count++
	data, client := d.data(q.Host, 0), d.client("webauthn.get", q.Challenge)
	sum := sha256.Sum256(client)
	signed := append(data[:len(data):len(data)], sum[:]...)
	how := crypto.SignerOpts(crypto.SHA256)
	if _, ok := d.key.(ed25519.PrivateKey); ok {
		how = crypto.Hash(0)
	} else {
		digest := sha256.Sum256(signed)
		signed = digest[:]
	}
	sign, err := d.key.Sign(rand.Reader, signed, how)
	if err != nil {
		panic(err)
	}
	return auth.Shown{ID: d.ID(), Client: b64(client), Data: b64(data), Sign: b64(sign), Handle: d.handle}
}
