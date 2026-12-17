package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func Digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func Now() string            { return time.Now().UTC().Format(time.RFC3339Nano) }
