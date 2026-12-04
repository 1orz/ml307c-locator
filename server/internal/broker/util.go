package broker

import (
	"crypto/rand"
	"encoding/hex"
)

// randSuffix returns a short random hex string for unique MQTT client IDs.
func randSuffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ClientID appends a random suffix to prefix, ensuring a unique MQTT client id.
func ClientID(prefix string) string { return prefix + randSuffix() }
