package identity

import (
	"encoding/json"
)

func HashValue(v any) string { b, _ := json.Marshal(v); return Digest(b) }
