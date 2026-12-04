package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// ErrInvalidToken is returned when an access token cannot be validated.
var ErrInvalidToken = errors.New("invalid token")

// Claims is the JWT payload for access tokens.
type Claims struct {
	UserID     int64  `json:"uid"`
	UserUUID   string `json:"uuid"`
	Role       string `json:"role"`
	TenantID   int64  `json:"tid,omitempty"` // 0 for superadmin
	TenantUUID string `json:"tuid,omitempty"`
	jwt.RegisteredClaims
}

// Issuer signs and verifies access tokens.
type Issuer struct {
	secret    []byte
	accessTTL time.Duration
}

// NewIssuer builds a token issuer.
func NewIssuer(secret string, accessTTL time.Duration) *Issuer {
	return &Issuer{secret: []byte(secret), accessTTL: accessTTL}
}

// Issue mints a signed access token for the principal.
func (i *Issuer) Issue(p Principal) (string, time.Time, error) {
	exp := time.Now().Add(i.accessTTL)
	c := Claims{
		UserID:   p.UserID,
		UserUUID: p.UserUUID,
		Role:     p.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   p.UserUUID,
			ExpiresAt: jwt.NewNumericDate(exp),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	if p.TenantID != nil {
		c.TenantID = *p.TenantID
		if p.TenantUUID != nil {
			c.TenantUUID = *p.TenantUUID
		}
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
	s, err := tok.SignedString(i.secret)
	return s, exp, err
}

// Parse validates a token and returns its principal.
func (i *Issuer) Parse(token string) (Principal, error) {
	var c Claims
	_, err := jwt.ParseWithClaims(token, &c, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, ErrInvalidToken
		}
		return i.secret, nil
	})
	if err != nil {
		return Principal{}, ErrInvalidToken
	}
	p := Principal{UserID: c.UserID, UserUUID: c.UserUUID, Role: c.Role}
	if c.TenantID != 0 {
		tid := c.TenantID
		p.TenantID = &tid
		tuid := c.TenantUUID
		p.TenantUUID = &tuid
	}
	return p, nil
}

// NewRefreshToken returns a random opaque refresh token and its sha256 hash.
func NewRefreshToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	hash = HashToken(token)
	return token, hash, nil
}

// HashToken returns the hex sha256 of an opaque token, for storage/lookup.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
