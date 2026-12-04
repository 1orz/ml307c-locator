package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
)

// DeviceCredVersion is the current derivation version, allowing the server secret
// to be rotated later (bump this + accept both during a migration window).
const DeviceCredVersion = "v1"

// DeviceMQTTPassword derives a device's MQTT password deterministically from its
// identity and the shared server secret — the "one-machine-one-secret" scheme:
//
//	password = Base64URL(HMAC-SHA256(secret, "v1|"+SN+"|"+IMEI))[:32]
//
// Firmware computes the same value at boot (it knows its own SN + IMEI and carries
// the secret), so no per-device password ever needs to be stored or provisioned.
func DeviceMQTTPassword(secret, sn, imei string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(DeviceCredVersion + "|" + sn + "|" + imei))
	full := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if len(full) > 32 {
		full = full[:32]
	}
	return full
}

// VerifyDeviceMQTTPassword checks a presented password against the derived value in
// constant time.
func VerifyDeviceMQTTPassword(secret, sn, imei, presented string) bool {
	want := DeviceMQTTPassword(secret, sn, imei)
	return subtle.ConstantTimeCompare([]byte(want), []byte(presented)) == 1
}
