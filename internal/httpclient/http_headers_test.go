package httpclient

import (
	"strings"
	"testing"
)

func TestHeaderValidation(t *testing.T) {
	for _, h := range []map[string]string{{"X-Token": "foo", "x-token": "bar"}, {"Host": "other"}, {"X-Token": "bad\r\nvalue"}, {"bad name": "test"}, {"authorization": "Bearer other"}} {
		if ValidateHeaders(h, "legacy") == nil {
			t.Fatal("invalid header accepted")
		}
	}
	if got := MaskHeaders("secret and private", map[string]string{"authorization": "Bearer secret", "X-Api-Key": "private"}); strings.Contains(got, "secret") || strings.Contains(got, "private") {
		t.Fatal("unmasked header")
	}
}
