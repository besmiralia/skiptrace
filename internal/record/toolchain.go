package record

import (
	"crypto/sha256"
	"encoding/hex"
)

func DigestToolchain(s string) string {
	h := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(h[:])
}
