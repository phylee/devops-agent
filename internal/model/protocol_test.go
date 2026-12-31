package model

import "testing"

func TestModelAPIURL(t *testing.T) {
	for _, base := range []string{"https://example.org", "https://example.org/gateway"} {
		for _, endpoint := range []string{base, base + "/"} {
			if err := validateModelEndpoint(endpoint); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"/models", "/chat/completions", "/responses", "/messages"} {
				if got := modelAPIURL(endpoint, path); got != base+"/v1"+path {
					t.Fatal(got)
				}
			}
		}
		for _, suffix := range []string{"/v1", "/v1/"} {
			if err := validateModelEndpoint(base + suffix); err == nil {
				t.Fatalf("accepted endpoint ending in %s", suffix)
			}
		}
	}
}
