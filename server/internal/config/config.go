// Package config loads runtime configuration from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings for every mode of the server.
type Config struct {
	Mode string // api | ingest | realtime | worker | sim

	HTTPAddr    string
	DatabaseURL string
	RedisURL    string

	// MQTT / broker
	MQTTURL      string // tcp://host:1883 (plain) or ssl://host:8883 (TLS)
	MQTTUser     string
	MQTTPass     string
	MQTTClientID string
	MQTTInsecure bool   // skip TLS cert verification (self-signed broker on the internal network)
	MQTTCAFile   string // optional CA bundle to trust instead of InsecureSkipVerify
	TopicBase    string // dev/ml307c_gc

	// Auth
	JWTSecret  string
	AccessTTL  time.Duration
	RefreshTTL time.Duration

	// Login abuse protection (Redis-backed; a no-op when Redis is unavailable).
	// LoginMaxFails is the per-(ip,email) failure ceiling within LoginLockWindow;
	// the per-IP ceiling is 5x that to also blunt address-wide spraying.
	LoginMaxFails   int
	LoginLockWindow time.Duration

	// Device health monitoring (evaluated in the ingest process).
	LowBatteryPct  int           // low-battery alert threshold in %; 0 disables
	OfflineAfter   time.Duration // an online device with no contact for this long is marked offline
	CommandTimeout time.Duration // a 'sent' command unacked for this long is marked 'timeout'

	// Bootstrap super admin (created on first api start if absent)
	SuperEmail    string
	SuperPassword string

	// CORS allowed origins for the API (comma separated). Empty = allow all (dev).
	CORSOrigins []string

	// Amap web-service key (server-side routing proxy). Optional in P0.
	AmapKey string

	// Amap IoT positioning (基站/WiFi 定位) — Web服务 key + private key for signed
	// server-side cell/wifi → coordinate lookups. Empty disables LBS fallback.
	AmapWSKey     string
	AmapWSPrivate string

	// Outbound mail relay (alert emails, password-reset + invite links). Empty Host disables email.
	SMTPHost string
	SMTPPort int
	SMTPUser string
	SMTPPass string
	SMTPFrom string

	// Web Push (VAPID). Base64url of the raw public point (65B) and private scalar (32B).
	// Empty disables Web Push. VAPIDSubject is a mailto:/https: contact.
	VAPIDPublic  string
	VAPIDPrivate string
	VAPIDSubject string

	// Public base URL of the web app, used to build links in emails (reset/invite).
	AppBaseURL string

	// Static API key for scripts/automation (X-API-Key header): grants superadmin
	// scope without a password login / short-lived JWT. Empty disables; must be
	// >=32 chars to be honoured (enforced at auth time).
	APIKey string

	// Shared secret for deriving per-device MQTT passwords: HMAC(secret, "v1|SN|IMEI").
	// The MQTT auth endpoints (/mqtt/auth, /mqtt/acl) recompute and compare.
	DeviceSecret string

	// Optional shared token the broker's HTTP-auth plugin must present (X-Auth-Token
	// header) when calling /mqtt/*. Empty disables the check (rely on network isolation).
	MQTTAuthToken string
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envDur(key string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
		// allow plain seconds
		if n, err := strconv.Atoi(v); err == nil {
			return time.Duration(n) * time.Second
		}
	}
	return def
}

// Load reads configuration from the environment. mode overrides MODE env when non-empty.
func Load(mode string) (*Config, error) {
	if mode == "" {
		mode = env("MODE", "api")
	}
	c := &Config{
		Mode:            mode,
		HTTPAddr:        env("HTTP_ADDR", ":8080"),
		DatabaseURL:     env("DATABASE_URL", "postgres://locator:locator@db:5432/locator?sslmode=disable"),
		RedisURL:        env("REDIS_URL", "redis://redis:6379/0"),
		MQTTURL:         env("MQTT_URL", "tcp://emqx:1883"),
		MQTTUser:        env("MQTT_USER", ""),
		MQTTPass:        env("MQTT_PASS", ""),
		MQTTClientID:    env("MQTT_CLIENT_ID", ""),
		MQTTInsecure:    env("MQTT_TLS_INSECURE", "") == "true" || env("MQTT_TLS_INSECURE", "") == "1",
		MQTTCAFile:      env("MQTT_CA_FILE", ""),
		TopicBase:       env("TOPIC_BASE", "dev/ml307c_gc"),
		JWTSecret:       env("JWT_SECRET", ""),
		AccessTTL:       envDur("ACCESS_TTL", 15*time.Minute),
		RefreshTTL:      envDur("REFRESH_TTL", 720*time.Hour),
		LoginMaxFails:   envInt("LOGIN_MAX_FAILS", 5),
		LoginLockWindow: envDur("LOGIN_LOCK_WINDOW", 15*time.Minute),
		LowBatteryPct:   envInt("LOW_BATTERY_PCT", 20),
		OfflineAfter:    envDur("OFFLINE_AFTER", 15*time.Minute),
		CommandTimeout:  envDur("COMMAND_TIMEOUT", 2*time.Minute),
		SuperEmail:      env("SUPERADMIN_EMAIL", "admin@locator.local"),
		SuperPassword:   env("SUPERADMIN_PASSWORD", ""),
		AmapKey:         env("AMAP_KEY", ""),
		AmapWSKey:       env("AMAP_WS_KEY", ""),
		AmapWSPrivate:   env("AMAP_WS_PRIVATE_KEY", ""),
		SMTPHost:        env("SMTP_HOST", ""),
		SMTPPort:        envInt("SMTP_PORT", 587),
		SMTPUser:        env("SMTP_USER", ""),
		SMTPPass:        env("SMTP_PASS", ""),
		SMTPFrom:        env("SMTP_FROM", ""),
		VAPIDPublic:     env("VAPID_PUBLIC_KEY", ""),
		VAPIDPrivate:    env("VAPID_PRIVATE_KEY", ""),
		VAPIDSubject:    env("VAPID_SUBJECT", "mailto:admin@locator.local"),
		AppBaseURL:      env("APP_BASE_URL", ""),
		APIKey:          env("API_KEY", ""),
		DeviceSecret:    env("DEVICE_SECRET", ""),
		MQTTAuthToken:   env("MQTT_AUTH_TOKEN", ""),
	}
	if origins := env("CORS_ORIGINS", ""); origins != "" {
		for _, o := range strings.Split(origins, ",") {
			if t := strings.TrimSpace(o); t != "" {
				c.CORSOrigins = append(c.CORSOrigins, t)
			}
		}
	}

	if c.JWTSecret == "" {
		if c.Mode == "api" || c.Mode == "realtime" {
			return nil, fmt.Errorf("JWT_SECRET is required for mode %q", c.Mode)
		}
	}
	return c, nil
}
