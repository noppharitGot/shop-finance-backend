package auth

import "testing"

func TestHashPasswordRejectsEdgeWhitespace(t *testing.T) {
	if _, err := HashPassword(" secret123 "); err == nil {
		t.Fatal("expected password with edge whitespace to be rejected")
	}
}

func TestHashPasswordAcceptsInternalWhitespace(t *testing.T) {
	hash, err := HashPassword("secret 123")
	if err != nil {
		t.Fatalf("expected password with internal whitespace to be accepted: %v", err)
	}
	if err := ComparePassword(hash, "secret 123"); err != nil {
		t.Fatalf("expected hashed password to match original input: %v", err)
	}
}
