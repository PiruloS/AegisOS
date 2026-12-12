package updatenet

import (
	"crypto/ed25519"
	"encoding/hex"
)

// PublicKeyHex is the ed25519 public key that signs update packages (64 hex letters).
// It is made on the PC with build/aegis_build/updsign.py keygen; the private half stays in the keys\ folder (not in git).
// To change it: run keygen with another --keys-dir, paste the new value here and rebuild the image.
// Every system that carries the old key will refuse packages signed with the new one.
const PublicKeyHex = "38fb03a1b375ca98e5c2048106de85a90afce93c6c95f1e8bf1abb2130b1f824"

// PublicKey returns the embedded key (nil if the constant is broken: then no package is accepted).
func PublicKey() ed25519.PublicKey {
	b, err := hex.DecodeString(PublicKeyHex)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(b)
}
