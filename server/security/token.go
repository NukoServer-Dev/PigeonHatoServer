// Package security implements the primitives used to bind a connection to an
// authenticated session and to detect tampered state reports.
package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const tokenVersion = 1

// Claims is the signed payload of a session token.
type Claims struct {
	Version   int    `json:"v"`
	ExpiresAt int64  `json:"exp"`
	IssuedAt  int64  `json:"iat"`
	IPHash    string `json:"iph"`
	Nonce     string `json:"n"`
}

// Issue creates a short-lived token bound to the caller's IP address.
func Issue(secret []byte, ip string, ttl time.Duration) (string, int64, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", 0, fmt.Errorf("nonce: %w", err)
	}
	now := time.Now().Unix()
	claims := Claims{
		Version:   tokenVersion,
		IssuedAt:  now,
		ExpiresAt: now + int64(ttl.Seconds()),
		IPHash:    HashIP(ip),
		Nonce:     hex.EncodeToString(nonce),
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", 0, fmt.Errorf("marshal claims: %w", err)
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return body + "." + sign(secret, body), claims.ExpiresAt, nil
}

// Verify checks signature, expiry, version and IP binding.
func Verify(secret []byte, token, ip string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errors.New("malformed token")
	}
	expected := sign(secret, parts[0])
	if !hmac.Equal([]byte(expected), []byte(parts[1])) {
		return nil, errors.New("invalid token signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("malformed token payload")
	}
	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, errors.New("malformed token claims")
	}
	if claims.Version != tokenVersion {
		return nil, errors.New("unsupported token version")
	}
	now := time.Now().Unix()
	if claims.ExpiresAt <= now {
		return nil, errors.New("token expired")
	}
	if claims.IssuedAt > now+60 {
		return nil, errors.New("token issued in the future")
	}
	if !hmac.Equal([]byte(claims.IPHash), []byte(HashIP(ip))) {
		return nil, errors.New("token bound to a different IP")
	}
	return &claims, nil
}

// HashIP returns a stable, non-reversible representation of a client IP.
func HashIP(ip string) string {
	sum := sha256.Sum256([]byte(ip))
	return hex.EncodeToString(sum[:])
}

func sign(secret []byte, body string) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// HashSnapshot reproduces the deterministic string hashed by the client.
// It is used for logs and as a second opinion when a host report is checked.
func HashSnapshot(tick uint64, p, f [][]float64, lookie int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|", tick)
	for _, row := range p {
		for i, v := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(fmt.Sprintf("%.2f", v))
		}
		b.WriteByte(';')
	}
	b.WriteByte('|')
	for _, row := range f {
		for i, v := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(fmt.Sprintf("%.2f", v))
		}
		b.WriteByte(';')
	}
	fmt.Fprintf(&b, "|%d", lookie)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}
