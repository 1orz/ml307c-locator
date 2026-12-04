package notify

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/hkdf"
)

// ErrPushGone signals that a push subscription is no longer valid (HTTP 404/410),
// so the caller should delete it.
var ErrPushGone = errors.New("push subscription gone")

var b64url = base64.RawURLEncoding

// vapidState holds the parsed VAPID keypair used to authorize Web Push requests.
var vapidState struct {
	publicB64 string            // base64url uncompressed public key (sent to the browser + as k=)
	priv      *ecdsa.PrivateKey // signing key for the VAPID JWT
	subject   string            // mailto: or https: contact
}

// ConfigureVAPID parses the VAPID keypair. publicB64/privateB64 are base64url of the
// raw uncompressed public point (65 bytes) and the raw private scalar (32 bytes).
func ConfigureVAPID(publicB64, privateB64, subject string) error {
	if publicB64 == "" || privateB64 == "" {
		return errors.New("empty VAPID key")
	}
	d, err := b64url.DecodeString(privateB64)
	if err != nil {
		return fmt.Errorf("vapid private: %w", err)
	}
	pub, err := b64url.DecodeString(publicB64)
	if err != nil {
		return fmt.Errorf("vapid public: %w", err)
	}
	k := new(ecdsa.PrivateKey)
	k.Curve = elliptic.P256()
	k.D = new(big.Int).SetBytes(d)
	k.X, k.Y = elliptic.P256().ScalarBaseMult(d)
	vapidState.priv = k
	vapidState.publicB64 = publicB64
	vapidState.subject = subject
	_ = pub
	return nil
}

// VAPIDEnabled reports whether Web Push is configured.
func VAPIDEnabled() bool { return vapidState.priv != nil }

// VAPIDPublicKey returns the base64url application server key for the browser to subscribe with.
func VAPIDPublicKey() string { return vapidState.publicB64 }

// PushSub is a browser push subscription's crypto material.
type PushSub struct {
	Endpoint string
	P256dh   string // base64url receiver public key (65 bytes)
	Auth     string // base64url auth secret (16 bytes)
}

// SendWebPush encrypts payload for the subscription (RFC 8291, aes128gcm content
// coding per RFC 8188) and POSTs it with a VAPID Authorization header.
func SendWebPush(ctx context.Context, sub PushSub, payload []byte) error {
	if vapidState.priv == nil {
		return errors.New("VAPID not configured")
	}
	body, err := encryptPush(sub, payload)
	if err != nil {
		return err
	}
	auth, err := vapidHeader(sub.Endpoint)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400")
	req.Header.Set("Urgency", "high")
	req.Header.Set("Authorization", auth)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return ErrPushGone
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("push http %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// encryptPush builds the aes128gcm-encoded request body for a single record.
func encryptPush(sub PushSub, plaintext []byte) ([]byte, error) {
	uaPub, err := b64url.DecodeString(sub.P256dh)
	if err != nil {
		return nil, fmt.Errorf("p256dh: %w", err)
	}
	authSecret, err := b64url.DecodeString(sub.Auth)
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	asPub := asPriv.PublicKey().Bytes() // 65-byte uncompressed
	uaKey, err := ecdh.P256().NewPublicKey(uaPub)
	if err != nil {
		return nil, fmt.Errorf("recipient key: %w", err)
	}
	shared, err := asPriv.ECDH(uaKey)
	if err != nil {
		return nil, err
	}

	// RFC 8291 §3.4: derive the input keying material.
	info := []byte("WebPush: info\x00")
	info = append(info, uaPub...)
	info = append(info, asPub...)
	ikm := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, shared, authSecret, info), ikm); err != nil {
		return nil, err
	}

	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	cek := make([]byte, 16)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: aes128gcm\x00")), cek); err != nil {
		return nil, err
	}
	nonce := make([]byte, 12)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: nonce\x00")), nonce); err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// Single record: plaintext followed by the 0x02 last-record delimiter.
	rec := append(append([]byte{}, plaintext...), 0x02)
	ct := gcm.Seal(nil, nonce, rec, nil)

	// RFC 8188 header: salt(16) | rs(4, uint32) | idlen(1) | keyid(as_public 65) | ciphertext
	var buf bytes.Buffer
	buf.Write(salt)
	_ = binary.Write(&buf, binary.BigEndian, uint32(4096))
	buf.WriteByte(byte(len(asPub)))
	buf.Write(asPub)
	buf.Write(ct)
	return buf.Bytes(), nil
}

// vapidHeader builds the "vapid t=<jwt>, k=<pubkey>" Authorization header for an endpoint.
func vapidHeader(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	claims := jwt.MapClaims{
		"aud": u.Scheme + "://" + u.Host,
		"exp": time.Now().Add(12 * time.Hour).Unix(),
		"sub": vapidState.subject,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	signed, err := tok.SignedString(vapidState.priv)
	if err != nil {
		return "", err
	}
	return "vapid t=" + signed + ", k=" + vapidState.publicB64, nil
}
