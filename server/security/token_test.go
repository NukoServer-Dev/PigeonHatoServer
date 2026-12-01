package security

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestIssueVerify(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	token, exp, err := Issue(secret, "203.0.113.7", time.Minute)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if exp <= time.Now().Unix() {
		t.Fatal("expiry must be in the future")
	}
	claims, err := Verify(secret, token, "203.0.113.7")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.IPHash != HashIP("203.0.113.7") {
		t.Fatal("IP hash mismatch")
	}
}

func TestVerifyRejectsTamperingAndWrongIP(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	token, _, _ := Issue(secret, "192.0.2.10", time.Minute)
	if _, err := Verify(secret, token, "192.0.2.11"); err == nil {
		t.Fatal("wrong IP was accepted")
	}
	parts := strings.Split(token, ".")
	parts[1] = parts[1][:len(parts[1])-2] + "aa"
	if _, err := Verify(secret, strings.Join(parts, "."), "192.0.2.10"); err == nil {
		t.Fatal("tampered signature was accepted")
	}
	if _, err := Verify(secret, "garbage", "192.0.2.10"); err == nil {
		t.Fatal("malformed token was accepted")
	}
}

func TestVerifyExpired(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	claims := Claims{
		Version:   tokenVersion,
		IssuedAt:  time.Now().Add(-2 * time.Hour).Unix(),
		ExpiresAt: time.Now().Add(-time.Hour).Unix(),
		IPHash:    HashIP("198.51.100.4"),
		Nonce:     "testnonce",
	}
	payload, _ := json.Marshal(claims)
	body := base64.RawURLEncoding.EncodeToString(payload)
	token := body + "." + sign(secret, body)
	if _, err := Verify(secret, token, "198.51.100.4"); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expected expiry error, got %v", err)
	}
}
