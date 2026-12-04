// Package notify delivers alert notifications to outbound channels: Feishu (Lark)
// custom-bot webhooks (interactive card, schema 2.0) and generic JSON webhooks.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Channel is a resolved delivery target.
type Channel struct {
	Type   string // "feishu" | "webhook" | "sms" | "email"
	URL    string
	Secret string          // optional signing secret (Feishu custom-bot signature verification)
	Config json.RawMessage // type-specific settings (sms/email)
}

// Message is a rendered notification.
type Message struct {
	Type     string    // alert type (geofence_enter, movement, low_battery, offline, …)
	Severity string    // info | warning | critical
	Title    string    // short heading
	Text     string    // markdown body (Feishu markdown / plain for generic)
	Device   string    // device display name
	TS       time.Time // event time
}

var httpClient = &http.Client{Timeout: 8 * time.Second}

// Send delivers a message to a channel. Returns an error on transport failure,
// non-2xx status, or a Feishu logical error code.
func Send(ctx context.Context, ch Channel, m Message) error {
	switch ch.Type {
	case "feishu":
		return sendFeishu(ctx, ch, m)
	case "sms":
		return sendSMSChannel(ctx, ch, m)
	case "email":
		return sendEmailChannel(ch, m)
	case "webpush":
		// Web Push is per-subscription fan-out, handled by the dispatcher, not here.
		return errors.New("webpush is delivered per subscription")
	default:
		return sendGeneric(ctx, ch, m)
	}
}

// InQuietHours reports whether the current time falls inside a channel's
// Do-Not-Disturb window. start/end are "HH:MM" in the given IANA tz. A window that
// wraps past midnight (start > end, e.g. 22:00→07:00) is handled. Empty = never quiet.
func InQuietHours(start, end, tz string) bool {
	if start == "" || end == "" {
		return false
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "" {
		loc = time.Local
	}
	now := time.Now().In(loc)
	cur := now.Hour()*60 + now.Minute()
	s := parseHHMM(start)
	e := parseHHMM(end)
	if s < 0 || e < 0 {
		return false
	}
	if s <= e {
		return cur >= s && cur < e
	}
	// wraps midnight
	return cur >= s || cur < e
}

func parseHHMM(s string) int {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil {
		return -1
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return -1
	}
	return h*60 + m
}

// headerTemplate maps severity to a Feishu card header colour.
func headerTemplate(severity string) string {
	switch severity {
	case "critical":
		return "red"
	case "warning":
		return "orange"
	default:
		return "blue"
	}
}

func sendFeishu(ctx context.Context, ch Channel, m Message) error {
	card := map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"title":    map[string]any{"tag": "plain_text", "content": m.Title},
			"template": headerTemplate(m.Severity),
		},
		"body": map[string]any{
			"elements": []any{
				map[string]any{"tag": "markdown", "content": m.Text},
			},
		},
	}
	payload := map[string]any{"msg_type": "interactive", "card": card}
	if ch.Secret != "" {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		payload["timestamp"] = ts
		payload["sign"] = feishuSign(ts, ch.Secret)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return post(ctx, ch.URL, body, true)
}

func sendGeneric(ctx context.Context, ch Channel, m Message) error {
	body, err := json.Marshal(map[string]any{
		"type":     m.Type,
		"severity": m.Severity,
		"title":    m.Title,
		"device":   m.Device,
		"message":  m.Text,
		"ts":       m.TS.Unix(),
	})
	if err != nil {
		return err
	}
	return post(ctx, ch.URL, body, false)
}

// feishuSign computes the custom-bot signature: base64(HMAC-SHA256(key="ts\nsecret", msg="")).
func feishuSign(timestamp, secret string) string {
	mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func post(ctx context.Context, url string, body []byte, feishu bool) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("http %d: %s", resp.StatusCode, string(b))
	}
	// Feishu answers 200 even on logical errors; a non-zero code means failure.
	if feishu {
		var r struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if json.Unmarshal(b, &r) == nil && r.Code != 0 {
			return fmt.Errorf("feishu code %d: %s", r.Code, r.Msg)
		}
	}
	return nil
}
