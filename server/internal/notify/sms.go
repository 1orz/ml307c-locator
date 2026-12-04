package notify

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// smsConfig is the per-channel config JSON for type "sms" (Aliyun dysmsapi).
// The approved template must use exactly the variables ${device} and ${type},
// e.g. "您的设备${device}触发${type}告警，请及时处理。".
type smsConfig struct {
	AccessKeyID     string   `json:"access_key_id"`
	AccessKeySecret string   `json:"access_key_secret"`
	SignName        string   `json:"sign_name"`
	TemplateCode    string   `json:"template_code"`
	Phones          []string `json:"phones"`
	Region          string   `json:"region"` // optional, default cn-hangzhou
}

func sendSMSChannel(ctx context.Context, ch Channel, m Message) error {
	var cfg smsConfig
	if len(ch.Config) > 0 {
		_ = json.Unmarshal(ch.Config, &cfg)
	}
	if cfg.AccessKeyID == "" || cfg.AccessKeySecret == "" || cfg.SignName == "" || cfg.TemplateCode == "" {
		return errors.New("sms channel missing access key / sign_name / template_code")
	}
	if len(cfg.Phones) == 0 {
		return errors.New("sms channel has no phone numbers")
	}
	// Aliyun caps template variable length; keep the device name short.
	device := m.Device
	if len([]rune(device)) > 20 {
		device = string([]rune(device)[:20])
	}
	param, _ := json.Marshal(map[string]string{"device": device, "type": m.Title})
	return sendAliyunSMS(ctx, cfg, strings.Join(cfg.Phones, ","), string(param))
}

// sendAliyunSMS performs a signed dysmsapi SendSms RPC (2017-05-25).
func sendAliyunSMS(ctx context.Context, cfg smsConfig, phones, templateParam string) error {
	region := cfg.Region
	if region == "" {
		region = "cn-hangzhou"
	}
	params := map[string]string{
		"AccessKeyId":      cfg.AccessKeyID,
		"Action":           "SendSms",
		"Format":           "JSON",
		"PhoneNumbers":     phones,
		"RegionId":         region,
		"SignName":         cfg.SignName,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureNonce":   nonceHex(),
		"SignatureVersion": "1.0",
		"TemplateCode":     cfg.TemplateCode,
		"TemplateParam":    templateParam,
		"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"Version":          "2017-05-25",
	}
	params["Signature"] = aliyunSign("GET", params, cfg.AccessKeySecret)

	q := make(url.Values, len(params))
	for k, v := range params {
		q.Set(k, v)
	}
	endpoint := "https://dysmsapi.aliyuncs.com/?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	var r struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	_ = json.Unmarshal(b, &r)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || (r.Code != "" && r.Code != "OK") {
		return fmt.Errorf("aliyun sms %s: %s", r.Code, r.Message)
	}
	return nil
}

// aliyunSign computes the RPC-style HMAC-SHA1 signature over the sorted params.
func aliyunSign(method string, params map[string]string, secret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var canon strings.Builder
	for i, k := range keys {
		if i > 0 {
			canon.WriteByte('&')
		}
		canon.WriteString(aliyunEncode(k))
		canon.WriteByte('=')
		canon.WriteString(aliyunEncode(params[k]))
	}
	stringToSign := method + "&" + aliyunEncode("/") + "&" + aliyunEncode(canon.String())
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// aliyunEncode applies Aliyun's percent-encoding rules (RFC 3986 with + -> %20).
func aliyunEncode(s string) string {
	e := url.QueryEscape(s)
	e = strings.ReplaceAll(e, "+", "%20")
	e = strings.ReplaceAll(e, "*", "%2A")
	e = strings.ReplaceAll(e, "%7E", "~")
	return e
}

func nonceHex() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
