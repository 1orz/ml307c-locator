// Package broker wraps the MQTT connection used to publish downlink commands/config.
package broker

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/ml307c/locsrv/internal/config"
)

// tlsConfigFor builds a TLS config for ssl:// brokers (self-signed mosquitto).
func tlsConfigFor(cfg *config.Config) (*tls.Config, error) {
	t := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: cfg.MQTTInsecure} //nolint:gosec // self-signed broker on the internal network; toggled via MQTT_TLS_INSECURE
	if cfg.MQTTCAFile != "" {
		pem, err := os.ReadFile(cfg.MQTTCAFile)
		if err != nil {
			return nil, fmt.Errorf("read mqtt ca: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("mqtt ca: no certificates parsed")
		}
		t.RootCAs = pool
		t.InsecureSkipVerify = false
	}
	return t, nil
}

// normalizeBrokerURL maps mqtts://|tls:// to paho's ssl:// scheme.
func normalizeBrokerURL(u string) string {
	for _, p := range []string{"mqtts://", "tls://"} {
		if strings.HasPrefix(u, p) {
			return "ssl://" + strings.TrimPrefix(u, p)
		}
	}
	return u
}

func isTLS(u string) bool {
	return strings.HasPrefix(u, "ssl://") || strings.HasPrefix(u, "mqtts://") ||
		strings.HasPrefix(u, "tls://") || strings.HasPrefix(u, "wss://")
}

// Topic builds a per-device topic: <base>/<sn>/<leaf>.
func Topic(base, sn, leaf string) string {
	return fmt.Sprintf("%s/%s/%s", base, sn, leaf)
}

// Connect dials the MQTT broker and returns a connected client.
func Connect(cfg *config.Config, clientID string) (mqtt.Client, error) {
	opts := mqtt.NewClientOptions().
		AddBroker(normalizeBrokerURL(cfg.MQTTURL)).
		SetClientID(clientID).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(5 * time.Second).
		SetKeepAlive(30 * time.Second).
		SetCleanSession(true) // server consumers don't need offline queues; avoids orphaned persistent sessions
	if cfg.MQTTUser != "" {
		opts.SetUsername(cfg.MQTTUser).SetPassword(cfg.MQTTPass)
	}
	if isTLS(cfg.MQTTURL) {
		tc, err := tlsConfigFor(cfg)
		if err != nil {
			return nil, err
		}
		opts.SetTLSConfig(tc)
	}
	c := mqtt.NewClient(opts)
	tok := c.Connect()
	if !tok.WaitTimeout(15 * time.Second) {
		return nil, fmt.Errorf("mqtt connect timeout to %s", cfg.MQTTURL)
	}
	if err := tok.Error(); err != nil {
		return nil, fmt.Errorf("mqtt connect: %w", err)
	}
	return c, nil
}

// Publisher publishes downlink messages to devices.
type Publisher struct {
	c       mqtt.Client
	base    string                 // default topic cluster (fallback)
	baseFor func(sn string) string // per-device base resolver (topic separation); may be nil
}

// NewPublisher connects a publisher client.
func NewPublisher(cfg *config.Config) (*Publisher, error) {
	c, err := Connect(cfg, "locsrv-api-"+randSuffix())
	if err != nil {
		return nil, err
	}
	return &Publisher{c: c, base: cfg.TopicBase}, nil
}

// SetBaseResolver installs a per-device topic-base resolver. When it returns a
// non-empty base for an sn, commands go there instead of the default cluster; this
// lets a device that migrated to its own model cluster (dev/ml307a_gsln) keep
// receiving downlink without changing any call site.
func (p *Publisher) SetBaseResolver(fn func(sn string) string) { p.baseFor = fn }

// topicBase picks the device's current cluster, falling back to the default.
func (p *Publisher) topicBase(sn string) string {
	if p.baseFor != nil {
		if b := p.baseFor(sn); b != "" {
			return b
		}
	}
	return p.base
}

// PublishCmd sends a command to <base>/<sn>/cmd (QoS1, no retain).
func (p *Publisher) PublishCmd(sn string, payload []byte) error {
	tok := p.c.Publish(Topic(p.topicBase(sn), sn, "cmd"), 1, false, payload)
	tok.WaitTimeout(5 * time.Second)
	return tok.Error()
}

// PublishConfig sends desired config to .../config (QoS1, retained).
func (p *Publisher) PublishConfig(sn string, payload []byte) error {
	tok := p.c.Publish(Topic(p.topicBase(sn), sn, "config"), 1, true, payload)
	tok.WaitTimeout(5 * time.Second)
	return tok.Error()
}

// Close disconnects the publisher.
func (p *Publisher) Close() { p.c.Disconnect(250) }
