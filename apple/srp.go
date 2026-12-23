// Package apple provides a pure-Go, read-only iCloud Photos Web client.
package apple

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
)

// RFC 5054 2048-bit safe prime (N) and generator (g = 2) used by Apple SRP-6a.
const srpNHex = "AC6BDB41324A9A9BF166DE5E1389582FAF72B6651987EE07FC3192943DB56050" +
	"A37329CBB4A099ED8193E0757767A13DD52312AB4B03310DCD7F48A9DA04FD50" +
	"E8083969EDB767B0CF6095179A163AB3661A05FBD5FAAAE82918A9962F0B93B8" +
	"55F97993EC975EEAA80D740ADBF4FF747359D041D5C33EA71D281E446B14773B" +
	"CA97B43A23FB801676BD207A436C6481F1D2B9078717461A5B9D32E688F87748" +
	"544523B524B0D57D5EA77A2775D2ECFA032CFBDBF52FB3786160279004E57AE6" +
	"AF874E7303CE53299CCC041C7BC308D82A5698F3A8D0C38271AE35F8E9DBFBB6" +
	"94B5C803D89F7AE435DE236D525F54759B65E372FCD68EF20FA7111F9E4AFF73"

var (
	srpN = mustHexBig(srpNHex)
	srpG = big.NewInt(2)
	srpL = (srpN.BitLen() + 7) / 8
)

func mustHexBig(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 16)
	if !ok {
		panic("invalid SRP prime")
	}
	return v
}

func padN(v *big.Int) []byte {
	b := v.Bytes()
	if len(b) >= srpL {
		return b[len(b)-srpL:]
	}
	out := make([]byte, srpL)
	copy(out[srpL-len(b):], b)
	return out
}

func hashAll(parts ...[]byte) []byte {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func xorBytes(a, b []byte) []byte {
	n := min(len(a), len(b))
	out := make([]byte, n)
	for i := range n {
		out[i] = a[i] ^ b[i]
	}
	return out
}

func derivePasswordKey(password, protocol string, salt []byte, iterations int) ([]byte, error) {
	if iterations <= 0 || iterations > 1_000_000 {
		return nil, errors.New("invalid SRP iteration count")
	}
	pw := sha256.Sum256([]byte(password))
	var input []byte
	switch protocol {
	case "s2k":
		input = pw[:]
	case "s2k_fo":
		input = []byte(hex.EncodeToString(pw[:]))
	default:
		return nil, errors.New("unsupported Apple SRP protocol")
	}
	return pbkdf2.Key(sha256.New, string(input), salt, iterations, sha256.Size)
}

type srpClient struct {
	user string
	a    *big.Int
	A    *big.Int
	k    *big.Int
}

func newSRPClient(user string) (*srpClient, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	a := new(big.Int).SetBytes(raw[:])
	A := new(big.Int).Exp(srpG, a, srpN)
	kBytes := hashAll(padN(srpN), padN(srpG))
	k := new(big.Int).SetBytes(kBytes)
	return &srpClient{user: strings.ToLower(strings.TrimSpace(user)), a: a, A: A, k: k}, nil
}

func (c *srpClient) publicBytes() []byte { return padN(c.A) }

func (c *srpClient) computeProofs(password, protocol string, salt, serverB []byte, iterations int) (m1, m2 []byte, err error) {
	B := new(big.Int).SetBytes(serverB)
	if new(big.Int).Mod(B, srpN).Sign() == 0 {
		return nil, nil, errors.New("invalid SRP server ephemeral")
	}
	dk, err := derivePasswordKey(password, protocol, salt, iterations)
	if err != nil {
		return nil, nil, err
	}
	inner := hashAll([]byte(":"), dk)
	x := new(big.Int).SetBytes(hashAll(salt, inner))
	u := new(big.Int).SetBytes(hashAll(padN(c.A), padN(B)))
	if u.Sign() == 0 {
		return nil, nil, errors.New("invalid SRP scrambling parameter")
	}
	gx := new(big.Int).Exp(srpG, x, srpN)
	kgx := new(big.Int).Mul(c.k, gx)
	kgx.Mod(kgx, srpN)
	base := new(big.Int).Sub(B, kgx)
	base.Mod(base, srpN)
	exp := new(big.Int).Mul(u, x)
	exp.Add(exp, c.a)
	S := new(big.Int).Exp(base, exp, srpN)
	K := hashAll(padN(S))

	hN := hashAll(padN(srpN))
	// iCloud hashes the generator at the modulus width in the M1 proof.
	hG := hashAll(padN(srpG))
	hI := hashAll([]byte(c.user))
	m1 = hashAll(xorBytes(hN, hG), hI, salt, padN(c.A), padN(B), K)
	m2 = hashAll(padN(c.A), m1, K)
	return m1, m2, nil
}
