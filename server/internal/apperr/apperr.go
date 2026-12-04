// Package apperr defines the application-level error contract shared by the API
// and the frontend. Unlike HTTP status codes, these stable numeric codes (grouped
// by range) and machine-readable names let the UI classify failures, show a brief
// localized message, and reveal technical detail on demand.
//
// Code ranges:
//
//	1000+ auth        认证 / 授权
//	2000+ validation  请求 / 参数
//	3000+ resource    资源
//	4000+ device      设备交互
//	5000+ upstream    上游依赖（高德 / broker）
//	9000+ internal    服务器内部
package apperr

import (
	"fmt"
	"net/http"
)

// Category groups codes for coarse client-side handling.
type Category string

const (
	CatAuth       Category = "auth"
	CatValidation Category = "validation"
	CatResource   Category = "resource"
	CatDevice     Category = "device"
	CatUpstream   Category = "upstream"
	CatInternal   Category = "internal"
)

// E is one application error. It is both a Go error and the JSON payload sent
// under the response envelope {"error": E}.
type E struct {
	Code      int      `json:"code"`
	Name      string   `json:"name"`
	Category  Category `json:"category"`
	Message   string   `json:"message"`          // user-facing, localized (zh)
	Detail    string   `json:"detail,omitempty"` // technical, shown on "详情"
	Retriable bool     `json:"retriable"`
	HTTP      int      `json:"-"` // transport status, not serialized
}

func (e *E) Error() string { return fmt.Sprintf("%s(%d): %s", e.Name, e.Code, e.Message) }

// WithDetail returns a copy carrying technical detail (predefined vars stay clean).
func (e *E) WithDetail(format string, args ...any) *E {
	c := *e
	c.Detail = fmt.Sprintf(format, args...)
	return &c
}

// WithMessage returns a copy with an overridden user-facing message.
func (e *E) WithMessage(msg string) *E {
	c := *e
	c.Message = msg
	return &c
}

// Predefined errors. Construct request-specific variants via WithDetail/WithMessage.
var (
	Unauthenticated = &E{1001, "UNAUTHENTICATED", CatAuth, "请先登录", "", false, http.StatusUnauthorized}
	Forbidden       = &E{1003, "FORBIDDEN", CatAuth, "没有权限执行此操作", "", false, http.StatusForbidden}

	BadJSON             = &E{2001, "BAD_JSON", CatValidation, "请求体格式错误", "", false, http.StatusBadRequest}
	MissingField        = &E{2002, "MISSING_FIELD", CatValidation, "缺少必填字段", "", false, http.StatusBadRequest}
	InvalidParam        = &E{2003, "INVALID_PARAM", CatValidation, "参数非法", "", false, http.StatusBadRequest}
	UnknownCommand      = &E{2010, "UNKNOWN_COMMAND", CatValidation, "不支持的命令", "", false, http.StatusBadRequest}
	CommandParamInvalid = &E{2011, "COMMAND_PARAM_INVALID", CatValidation, "命令参数非法", "", false, http.StatusBadRequest}

	DeviceNotFound = &E{3001, "DEVICE_NOT_FOUND", CatResource, "设备不存在", "", false, http.StatusNotFound}
	NotFound       = &E{3002, "NOT_FOUND", CatResource, "资源不存在", "", false, http.StatusNotFound}

	DeviceOffline   = &E{4001, "DEVICE_OFFLINE", CatDevice, "设备离线，无法定位", "", true, http.StatusServiceUnavailable}
	ScanTimeout     = &E{4002, "SCAN_TIMEOUT", CatDevice, "设备未在限定时间内回传扫描，可能离线或信号弱", "", true, http.StatusGatewayTimeout}
	ScanPending     = &E{4003, "SCAN_PENDING", CatDevice, "定位请求已下发，设备回传后将自动更新", "", false, http.StatusAccepted}
	NoScanData      = &E{4004, "NO_SCAN_DATA", CatDevice, "设备未扫描到基站 / WiFi 数据", "", true, http.StatusUnprocessableEntity}
	CommandRejected = &E{4005, "COMMAND_REJECTED", CatDevice, "设备拒绝了该命令", "", false, http.StatusBadGateway}

	LBSFailed         = &E{5001, "LBS_FAILED", CatUpstream, "高德定位服务失败", "", true, http.StatusBadGateway}
	BrokerUnavailable = &E{5002, "BROKER_UNAVAILABLE", CatUpstream, "消息服务不可用，无法下发命令", "", true, http.StatusServiceUnavailable}
	PublishFailed     = &E{5003, "PUBLISH_FAILED", CatUpstream, "命令下发失败", "", true, http.StatusBadGateway}
	LBSNotConfigured  = &E{5004, "LBS_NOT_CONFIGURED", CatUpstream, "未配置 LBS 定位服务", "", false, http.StatusServiceUnavailable}

	Internal = &E{9000, "INTERNAL", CatInternal, "服务器内部错误", "", false, http.StatusInternalServerError}
	DBError  = &E{9001, "DB_ERROR", CatInternal, "数据库错误", "", false, http.StatusInternalServerError}
)

// FromHTTP wraps a legacy (status, message) pair into the unified envelope so
// handlers still using writeErr emit the same shape. msg becomes the user message.
func FromHTTP(status int, msg string) *E {
	base := Internal
	switch status {
	case http.StatusBadRequest:
		base = &E{2000, "BAD_REQUEST", CatValidation, "", "", false, status}
	case http.StatusUnauthorized:
		base = Unauthenticated
	case http.StatusTooManyRequests:
		base = &E{1005, "RATE_LIMITED", CatAuth, "", "", true, status}
	case http.StatusForbidden:
		base = Forbidden
	case http.StatusNotFound:
		base = NotFound
	case http.StatusConflict:
		base = &E{2050, "CONFLICT", CatValidation, "", "", false, status}
	case http.StatusServiceUnavailable:
		base = &E{5000, "UNAVAILABLE", CatUpstream, "", "", true, status}
	case http.StatusBadGateway:
		base = &E{5000, "UPSTREAM_ERROR", CatUpstream, "", "", true, status}
	}
	c := *base
	if msg != "" {
		c.Message = msg
	}
	c.HTTP = status
	return &c
}
