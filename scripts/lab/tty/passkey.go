package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"

	"github.com/boracomet/gockpit/internal/panel"
)

// device is a phone with one passkey in it.
type device struct {
	key    *ecdsa.PrivateKey
	id     []byte
	handle string
	count  uint32
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// data is what every answer begins with. flags: 1 somebody was there, 4 the device knows who, 64 a new key follows.
func (d *device) data(host string, flags byte) []byte {
	d.count++
	sum := sha256.Sum256([]byte(host))
	return binary.BigEndian.AppendUint32(append(sum[:], 1|4|flags), d.count)
}

func client(kind, challenge string) []byte {
	return fmt.Appendf(nil, `{"type":"webauthn.%s","challenge":%q,"origin":"https://%s","crossOrigin":false}`, kind, challenge, base)
}

func (d *device) create(q panel.PasskeyQuestion) map[string]string {
	d.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	d.id, d.handle = make([]byte, 32), q.User.ID
	_, _ = rand.Read(d.id)
	at, err := d.key.PublicKey.Bytes()
	if err != nil {
		fail("%v", err)
	}
	// The key and the envelope in CBOR
	data := slices.Concat(d.data(q.Host, 64), make([]byte, 16), []byte{0, 32}, d.id, []byte{0xa5, 1, 2, 3, 0x26, 0x20, 1, 0x21, 0x58, 32}, at[1:33], []byte{0x22, 0x58, 32}, at[33:])
	object := slices.Concat([]byte("\xa3\x63fmt\x64none\x67attStmt\xa0\x68authData\x58"), []byte{byte(len(data))}, data)
	return map[string]string{"name": "lab", "id": b64(d.id), "client": b64(client("create", q.Challenge)), "object": b64(object)}
}

func (d *device) use(q panel.PasskeyQuestion) map[string]string {
	data, said := d.data(q.Host, 0), client("get", q.Challenge)
	sum := sha256.Sum256(said)
	digest := sha256.Sum256(slices.Concat(data, sum[:]))
	sign, err := ecdsa.SignASN1(rand.Reader, d.key, digest[:])
	if err != nil {
		fail("%v", err)
	}
	return map[string]string{"id": b64(d.id), "client": b64(said), "data": b64(data), "sign": b64(sign), "handle": d.handle}
}

// byPasskey makes a passkey, gets the word for a terminal as root with it and removes it again.
func byPasskey(server string) []byte {
	password := map[string]string{"password": os.Getenv("PASSWORD")}
	ask := func(path string, in any) (q struct{ Data panel.PasskeyQuestion }) {
		_, raw := post(path, in)
		_ = json.Unmarshal(raw, &q)
		return q
	}
	d := &device{}
	post("/account/passkeys", d.create(ask("/account/passkeys/start", password).Data))
	_, out := post("/servers/"+server+"/terminal", map[string]any{"key": d.use(ask("/servers/"+server+"/terminal/passkey", struct{}{}).Data)})
	var me struct{ Passkeys []panel.Passkey }
	_, raw := call(http.MethodGet, "/account", nil)
	_ = json.Unmarshal(raw, &me)
	for _, k := range me.Passkeys {
		if k.Name == "lab" {
			post(fmt.Sprintf("/account/passkeys/%d/remove", k.ID), password)
		}
	}
	return out
}
