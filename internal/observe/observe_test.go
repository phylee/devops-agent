package observe

import (
	"strings"
	"testing"
	"time"
)

func TestLogSignatureNormalizes(t *testing.T) {
	a := logSignature("2026-12-06T01:02:03Z request 123 failed id 550e8400-e29b-41d4-a716-446655440000 from 10.0.0.1")
	b := logSignature("2026-12-07T04:05:06Z request 456 failed id 550e8400-e29b-41d4-a716-446655440001 from 10.0.0.2")
	if a != b {
		t.Fatalf("signatures differ:\n%s\n%s", a, b)
	}
	if !strings.Contains(a, "<n>") {
		t.Fatalf("numbers not normalized: %s", a)
	}
}

func TestESQueryRejectsScript(t *testing.T) {
	env := Environment{Name: "staging", Service: "checkout", WindowMinutes: 5}
	if _, err := esUserQuery(`{"script":{"script":"return true"}}`, env, time.Now().Add(-time.Minute), time.Now()); err == nil {
		t.Fatal("expected script query to be rejected")
	}
	if _, err := esUserQuery(`{"term":{"service":"$service"}}`, env, time.Now().Add(-time.Minute), time.Now()); err != nil {
		t.Fatal(err)
	}
}
