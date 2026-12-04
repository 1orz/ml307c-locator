package api

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/ml307c/locsrv/internal/auth"
)

// ctEq is a constant-time string comparison for secrets/tokens.
func ctEq(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// MQTT broker HTTP-auth endpoints, designed for the mosquitto-go-auth "http" backend.
// The broker POSTs {username,password,clientid,topic,acc} and expects HTTP 200 with
// {"Ok":true} to allow. This realizes one-machine-one-secret: devices authenticate
// with username="SN|IMEI" and a password derived from the shared DEVICE_SECRET, and
// an ACL confines each device (clientid=SN) to its own dev/ml307c_gc/<SN>/# subtree.
//
// The ingest service account (MQTT_USER/MQTT_PASS) is a superuser with full access.

type mqttAuthReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	ClientID string `json:"clientid"`
	Topic    string `json:"topic"`
	Acc      int    `json:"acc"`
}

func mqttOk(w http.ResponseWriter, ok bool) {
	writeJSON(w, http.StatusOK, map[string]bool{"Ok": ok})
}

// mqttAuthGuard enforces the optional shared token the broker must present.
func (s *Server) mqttAuthGuard(r *http.Request) bool {
	if s.cfg.MQTTAuthToken == "" {
		return true
	}
	return ctEq(r.Header.Get("X-Auth-Token"), s.cfg.MQTTAuthToken)
}

// splitDeviceUsername parses "SN|IMEI" into its parts (IMEI may be empty).
func splitDeviceUsername(u string) (sn, imei string) {
	if i := strings.IndexByte(u, '|'); i >= 0 {
		return u[:i], u[i+1:]
	}
	return u, ""
}

// mqttAuthUser verifies a connection's credentials.
func (s *Server) mqttAuthUser(w http.ResponseWriter, r *http.Request) {
	if !s.mqttAuthGuard(r) {
		mqttOk(w, false)
		return
	}
	var req mqttAuthReq
	if !decode(w, r, &req) {
		return
	}
	// Ingest / service account.
	if s.cfg.MQTTUser != "" && req.Username == s.cfg.MQTTUser {
		mqttOk(w, ctEq(req.Password, s.cfg.MQTTPass))
		return
	}
	// Device: derive from SN|IMEI + shared secret.
	if s.cfg.DeviceSecret == "" {
		mqttOk(w, false)
		return
	}
	sn, imei := splitDeviceUsername(req.Username)
	mqttOk(w, sn != "" && auth.VerifyDeviceMQTTPassword(s.cfg.DeviceSecret, sn, imei, req.Password))
}

// mqttAuthSuperuser grants full access only to the service account.
func (s *Server) mqttAuthSuperuser(w http.ResponseWriter, r *http.Request) {
	if !s.mqttAuthGuard(r) {
		mqttOk(w, false)
		return
	}
	var req mqttAuthReq
	if !decode(w, r, &req) {
		return
	}
	mqttOk(w, s.cfg.MQTTUser != "" && req.Username == s.cfg.MQTTUser)
}

// mqttAuthACL confines a device (clientid=SN) to its own topic subtree.
func (s *Server) mqttAuthACL(w http.ResponseWriter, r *http.Request) {
	if !s.mqttAuthGuard(r) {
		mqttOk(w, false)
		return
	}
	var req mqttAuthReq
	if !decode(w, r, &req) {
		return
	}
	if s.cfg.MQTTUser != "" && req.Username == s.cfg.MQTTUser {
		mqttOk(w, true) // service account: unrestricted
		return
	}
	sn, _ := splitDeviceUsername(req.Username)
	if sn == "" || req.ClientID != sn {
		mqttOk(w, false)
		return
	}
	base := strings.TrimRight(s.cfg.TopicBase, "/") + "/" + sn
	mqttOk(w, req.Topic == base || strings.HasPrefix(req.Topic, base+"/"))
}
