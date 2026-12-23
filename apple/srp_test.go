package apple

import (
	"bytes"
	"crypto/rand"
	"math/big"
	"testing"
)

func TestSRPRoundTrip(t *testing.T) {
	for _, protocol := range []string{"s2k", "s2k_fo"} {
		t.Run(protocol, func(t *testing.T) {
			const (
				user       = "User@Example.COM"
				password   = "correct horse battery staple"
				iterations = 2000
			)
			salt := []byte("0123456789abcdef")

			client, err := newSRPClient(user)
			if err != nil {
				t.Fatalf("newSRPClient: %v", err)
			}

			// Server side: derive verifier v = g^x mod N.
			dk, err := derivePasswordKey(password, protocol, salt, iterations)
			if err != nil {
				t.Fatalf("derivePasswordKey: %v", err)
			}
			x := new(big.Int).SetBytes(hashAll(salt, hashAll([]byte(":"), dk)))
			v := new(big.Int).Exp(srpG, x, srpN)

			var bRaw [32]byte
			if _, err := rand.Read(bRaw[:]); err != nil {
				t.Fatalf("rand.Read: %v", err)
			}
			b := new(big.Int).SetBytes(bRaw[:])
			k := new(big.Int).SetBytes(hashAll(padN(srpN), padN(srpG)))
			kv := new(big.Int).Mul(k, v)
			gb := new(big.Int).Exp(srpG, b, srpN)
			B := new(big.Int).Add(kv, gb)
			B.Mod(B, srpN)

			m1, m2, err := client.computeProofs(password, protocol, salt, padN(B), iterations)
			if err != nil {
				t.Fatalf("computeProofs: %v", err)
			}

			// Verify M1 and M2 on server side.
			A := new(big.Int).SetBytes(client.publicBytes())
			u := new(big.Int).SetBytes(hashAll(padN(A), padN(B)))
			vu := new(big.Int).Exp(v, u, srpN)
			base := new(big.Int).Mul(A, vu)
			base.Mod(base, srpN)
			S := new(big.Int).Exp(base, b, srpN)
			K := hashAll(padN(S))

			hN := hashAll(padN(srpN))
			// Encode the 2048-bit group's generator independently of client padding.
			hG := hashAll(srpG.FillBytes(make([]byte, 256)))
			hI := hashAll([]byte("user@example.com"))
			wantM1 := hashAll(xorBytes(hN, hG), hI, salt, padN(A), padN(B), K)
			wantM2 := hashAll(padN(A), wantM1, K)

			if !bytes.Equal(m1, wantM1) {
				t.Fatalf("M1 mismatch")
			}
			if !bytes.Equal(m2, wantM2) {
				t.Fatalf("M2 mismatch")
			}
		})
	}
}

func TestSRPValidation(t *testing.T) {
	c, err := newSRPClient("alice@example.com")
	if err != nil {
		t.Fatalf("newSRPClient: %v", err)
	}
	if _, _, err := c.computeProofs("pw", "s2k", []byte("salt"), big.NewInt(0).Bytes(), 1000); err == nil {
		t.Fatal("expected error for zero server ephemeral")
	}
	if _, err := derivePasswordKey("pw", "unknown", []byte("salt"), 1000); err == nil {
		t.Fatal("expected error for unsupported protocol")
	}
	if _, err := derivePasswordKey("pw", "s2k", []byte("salt"), 0); err == nil {
		t.Fatal("expected error for zero iterations")
	}
}
