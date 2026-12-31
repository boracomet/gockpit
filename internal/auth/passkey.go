package auth

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
)

// A passkey is a pair of keys that a phone, a computer or a small stick keeps. The panel knows only the public one and
// checks signatures, as "Web Authentication" of the W3C describes it. Statements about the maker of a device are neither
// asked for nor read, which leaves little enough to do it here.

// Passkey is what stays on the server.
type Passkey struct {
	ID    string // base64url, as the browser writes it
	Key   []byte // the public key, PKIX
	Count uint32 // how often the device has signed; many always say 0
}

// Made is what a browser sends after it made a passkey. All fields are base64url.
type Made struct {
	ID     string `json:"id"`
	Client string `json:"client"` // clientDataJSON
	Object string `json:"object"` // attestationObject
}

// Shown is what a browser sends when somebody uses a passkey.
type Shown struct {
	ID     string `json:"id"`
	Client string `json:"client"` // clientDataJSON
	Data   string `json:"data"`   // authenticatorData
	Sign   string `json:"sign"`   // signature
	Handle string `json:"handle"` // userHandle
}

// Algorithms a passkey may use, the best one first: ES256, EdDSA, RS256.
var Algorithms = []int64{-7, -8, -257}

const (
	flagPresent = 1 << iota // somebody touched the device
	_
	flagVerified // …and showed that it is theirs, with a finger, a face or a PIN
	flagMayCopy
	flagCopied
	_
	flagKey
	flagMore
)

func b64(s string, most int) ([]byte, error) {
	if len(s) == 0 || len(s) > most {
		return nil, errors.New("passkey: a part is empty or too long")
	}
	return base64.RawURLEncoding.Strict().DecodeString(s)
}

type clientData struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	Origin    string `json:"origin"`
	Cross     bool   `json:"crossOrigin"`
}

// Challenge reads the question that an answer belongs to. It is only a hint which one to look for: Check compares it.
func Challenge(client string) string {
	var c clientData
	if raw, err := b64(client, 8<<10); err != nil || json.Unmarshal(raw, &c) != nil {
		return ""
	}
	return c.Challenge
}

func checkClient(text, kind, challenge, origin string) ([]byte, error) {
	raw, err := b64(text, 8<<10)
	if err != nil {
		return nil, err
	}
	var c clientData
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	switch {
	case c.Type != kind:
		return nil, fmt.Errorf("passkey: made for %q, not for %q", c.Type, kind)
	case challenge == "" || subtle.ConstantTimeCompare([]byte(c.Challenge), []byte(challenge)) != 1:
		return nil, errors.New("passkey: it answers another question")
	case c.Origin != origin || c.Cross:
		return nil, fmt.Errorf("passkey: used at %q, not at %q", c.Origin, origin)
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}

// checkData reads the part that both answers share. The person has to be there and to be known to the device.
func checkData(b []byte, host string) (flags byte, count uint32, rest []byte, err error) {
	if len(b) < 37 {
		return 0, 0, nil, errors.New("passkey: the data of the device is too short")
	}
	want := sha256.Sum256([]byte(host))
	if !bytes.Equal(b[:32], want[:]) {
		return 0, 0, nil, errors.New("passkey: it belongs to another name")
	}
	flags = b[32]
	if flags&flagPresent == 0 || flags&flagVerified == 0 {
		return 0, 0, nil, errors.New("passkey: the device did not check who uses it")
	}
	if flags&flagCopied != 0 && flags&flagMayCopy == 0 {
		return 0, 0, nil, errors.New("passkey: the data of the device contradicts itself")
	}
	return flags, binary.BigEndian.Uint32(b[33:37]), b[37:], nil
}

// Check accepts a new passkey for host, or says why not.
func (m Made) Check(challenge, origin, host string) (k Passkey, err error) {
	if _, err = checkClient(m.Client, "webauthn.create", challenge, origin); err != nil {
		return k, err
	}
	raw, err := b64(m.Object, 32<<10)
	if err != nil {
		return k, err
	}
	v, rest, err := readCBOR(raw, 0)
	if err != nil || len(rest) > 0 {
		return k, errors.Join(errors.New("passkey: the answer cannot be read"), err)
	}
	object, _ := v.(map[any]any)
	data, _ := object["authData"].([]byte)
	flags, count, data, err := checkData(data, host)
	if err != nil {
		return k, err
	}
	if flags&flagKey == 0 || len(data) < 18 {
		return k, errors.New("passkey: there is no key in it")
	}
	n := int(binary.BigEndian.Uint16(data[16:18])) // after the 16 bytes that name the kind of device
	if n == 0 || n > 1023 || len(data) < 18+n {
		return k, errors.New("passkey: its number has the wrong length")
	}
	id := data[18 : 18+n]
	if k.ID = base64.RawURLEncoding.EncodeToString(id); k.ID != m.ID {
		return k, errors.New("passkey: two different numbers")
	}
	v, rest, err = readCBOR(data[18+n:], 0)
	if err != nil {
		return k, err
	}
	if flags&flagMore != 0 {
		var more any
		if more, rest, err = readCBOR(rest, 0); err != nil {
			return k, err
		} else if _, ok := more.(map[any]any); !ok {
			return k, errors.New("passkey: something unknown after the key")
		}
	}
	if len(rest) > 0 {
		return k, errors.New("passkey: something unknown at the end")
	}
	key, err := readKey(v)
	if err != nil {
		return k, err
	}
	k.Count = count
	k.Key, err = x509.MarshalPKIXPublicKey(key)
	return k, err
}

// Check says whether the owner of k signed this answer just now. It returns the new count.
func (s Shown) Check(k Passkey, challenge, origin, host string) (uint32, error) {
	if s.ID != k.ID {
		return 0, errors.New("passkey: another one")
	}
	sum, err := checkClient(s.Client, "webauthn.get", challenge, origin)
	if err != nil {
		return 0, err
	}
	data, err := b64(s.Data, 8<<10)
	if err != nil {
		return 0, err
	}
	sign, err := b64(s.Sign, 4<<10)
	if err != nil {
		return 0, err
	}
	_, count, _, err := checkData(data, host)
	if err != nil {
		return 0, err
	}
	key, err := x509.ParsePKIXPublicKey(k.Key)
	if err != nil {
		return 0, err
	}
	signed := append(data[:len(data):len(data)], sum...)
	digest := sha256.Sum256(signed)
	ok := false
	switch key := key.(type) {
	case *ecdsa.PublicKey:
		ok = ecdsa.VerifyASN1(key, digest[:], sign)
	case ed25519.PublicKey:
		ok = ed25519.Verify(key, signed, sign)
	case *rsa.PublicKey:
		ok = rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sign) == nil
	}
	if !ok {
		return 0, errors.New("passkey: the signature is wrong")
	}
	if (count != 0 || k.Count != 0) && count <= k.Count {
		return 0, ErrCopied
	}
	return count, nil
}

// ErrCopied means that a device counted backwards: somebody may have a copy of it.
var ErrCopied = errors.New("passkey: it counts backwards, so there may be a copy of it")

// readKey takes a key apart that is written as COSE describes it.
func readKey(v any) (any, error) {
	m, _ := v.(map[any]any)
	bad := errors.New("passkey: a key of an unknown kind")
	num := func(k int64) int64 { n, _ := m[k].(int64); return n }
	raw := func(k int64) []byte { b, _ := m[k].([]byte); return b }
	switch kind, alg := num(1), num(3); {
	case kind == 2 && alg == -7 && num(-1) == 1: // P-256
		x, y := raw(-2), raw(-3)
		if len(x) != 32 || len(y) != 32 {
			return nil, bad
		}
		return ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
	case kind == 1 && alg == -8 && num(-1) == 6: // Ed25519
		if len(raw(-2)) != ed25519.PublicKeySize {
			return nil, bad
		}
		return ed25519.PublicKey(raw(-2)), nil
	case kind == 3 && alg == -257:
		n, e := new(big.Int).SetBytes(raw(-1)), new(big.Int).SetBytes(raw(-2))
		if n.BitLen() < 2048 || n.BitLen() > 4096 || e.BitLen() > 31 || e.Int64() < 3 || e.Bit(0) == 0 {
			return nil, bad
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
	}
	return nil, bad
}

// readCBOR reads one value of the small part of CBOR that devices use: numbers, bytes, text, lists, maps, yes and no, all
// with their length in front. Numbers become int64.
func readCBOR(b []byte, deep int) (v any, rest []byte, err error) {
	bad := errors.New("passkey: the bytes of the device cannot be read")
	if len(b) == 0 || deep > 6 {
		return nil, nil, bad
	}
	kind, small := b[0]>>5, b[0]&31
	b = b[1:]
	n := uint64(small)
	if small >= 24 && kind != 7 {
		size := 1 << (small - 24)
		if small > 27 || len(b) < size {
			return nil, nil, bad
		}
		var x [8]byte
		copy(x[8-size:], b[:size])
		n, b = binary.BigEndian.Uint64(x[:]), b[size:]
	}
	if kind != 7 && n > math.MaxInt64-1 {
		return nil, nil, bad
	}
	switch kind {
	case 0:
		return int64(n), b, nil
	case 1:
		return -1 - int64(n), b, nil
	case 2, 3:
		if n > uint64(len(b)) {
			return nil, nil, bad
		}
		if kind == 3 {
			return string(b[:n]), b[n:], nil
		}
		return b[:n:n], b[n:], nil
	case 4:
		if n > uint64(len(b)) { // every part needs a byte at least
			return nil, nil, bad
		}
		out := []any{}
		for range n {
			if v, b, err = readCBOR(b, deep+1); err != nil {
				return nil, nil, err
			}
			out = append(out, v)
		}
		return out, b, nil
	case 5:
		if n > uint64(len(b)/2) {
			return nil, nil, bad
		}
		out := map[any]any{}
		for range n {
			var k any
			if k, b, err = readCBOR(b, deep+1); err != nil {
				return nil, nil, err
			}
			switch k.(type) {
			case int64, string:
			default:
				return nil, nil, bad
			}
			if _, twice := out[k]; twice {
				return nil, nil, bad
			}
			if v, b, err = readCBOR(b, deep+1); err != nil {
				return nil, nil, err
			}
			out[k] = v
		}
		return out, b, nil
	case 7:
		switch small {
		case 20, 21:
			return small == 21, b, nil
		case 22:
			return nil, b, nil
		}
	}
	return nil, nil, bad
}
