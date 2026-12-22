package oppo

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"strings"
)

// Published V2 service public key from cloud.oppo.com/js/chunk-vendors-ext.6fac462e.js.
// The web protocol wraps a fresh per-request AES key and IV independently.
const servicePublicKey = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAu/gk/IJZwPFNknptbQ0P3Alw4xvKOxH3bb3khN01bD0QadkQhvi2TtiM92AnOxLiRXBZJ3G0ksbsX8L258p/WIh1CWjZxoboymypHt0wvdAoGgZsHaLU+8bik1zkN1WB1shReDTe8D8JgYgHcA+KTT4ZOecDo+5OiM816w3nJQmXpDkD85RkYG7kvfA9jCg9S1D6GTnCALTonLKXYqXlwoQb1qkHRzFidvfiXLKG2CrXMkwYKbaD9EWncYHOiaawjXDjEfh+/tgaq19owPPEgUgcY5VRMdmGCxZ64dfT9v+4sh1ifc+xHgR95Cezr3O1gSfBV22DJSIBXlLWCggpjwIDAQAB"

type envelope struct{ key, iv []byte }

func (e envelope) apply(data []byte) []byte {
	block, err := aes.NewCipher(e.key)
	if err != nil {
		panic(err)
	}
	out := make([]byte, len(data))
	cipher.NewCTR(block, e.iv).XORKeyStream(out, data)
	return out
}

func seal(data []byte) (envelope, string, error) {
	var e envelope
	der, err := base64.StdEncoding.DecodeString(servicePublicKey)
	if err != nil {
		return e, "", err
	}
	key, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return e, "", err
	}
	pub, ok := key.(*rsa.PublicKey)
	if !ok {
		return e, "", errors.New("invalid OPPO service key")
	}
	parts := make([]string, 3)
	for i, target := range []*[]byte{&e.key, &e.iv} {
		*target = []byte(rand.Text()[:aes.BlockSize])
		encrypted, err := rsa.EncryptPKCS1v15(rand.Reader, pub, *target)
		if err != nil {
			return e, "", err
		}
		parts[i] = base64.StdEncoding.EncodeToString(encrypted)
	}
	parts[2] = base64.StdEncoding.EncodeToString(e.apply(data))
	return e, strings.Join(parts, "."), nil
}
