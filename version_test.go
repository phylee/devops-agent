package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestVersionScript(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"default", nil, (&App{}).ClientVersion()},
		{"override", []string{"VERSION=1.20.3", "BUILD_NUMBER=42"}, "1.20.3 (42)"},
		{"missing patch", []string{"VERSION=1.2"}, ""},
		{"leading zero", []string{"VERSION=01.2.3"}, ""},
		{"invalid suffix", []string{"VERSION=1.2.3</string>"}, ""},
		{"zero build", []string{"BUILD_NUMBER=0"}, ""},
		{"negative build", []string{"BUILD_NUMBER=-1"}, ""},
		{"empty build", []string{"BUILD_NUMBER="}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("bash", "scripts/version.sh")
			cmd.Env = append([]string{"PATH=/bin:/usr/bin"}, tc.env...)
			out, err := cmd.CombinedOutput()
			if tc.want == "" {
				if err == nil {
					t.Fatalf("accepted invalid input: %s", out)
				}
				return
			}
			if err != nil || strings.TrimSpace(string(out)) != "DevOps Agent "+tc.want {
				t.Fatalf("version: %s (%v)", out, err)
			}
		})
	}
}
