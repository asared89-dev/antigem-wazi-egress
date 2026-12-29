package egress

import (
	"encoding/json"
	"net/http"
	"strings"
)

type LimitKind string

const (
	LimitNone      LimitKind = ""
	LimitRate      LimitKind = "rate_limit"
	LimitUsage     LimitKind = "usage_limit"
	LimitQuota     LimitKind = "quota"
	LimitOverloaded LimitKind = "overloaded"
)

type LimitSignal struct {
	Hit    bool      `json:"hit"`
	Kind   LimitKind `json:"kind,omitempty"`
	Status int       `json:"status,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

func DetectStatus(status int, headers http.Header, body []byte) LimitSignal {
	kind, reason := classify(status, headers, body)
	if kind == LimitNone {
		return LimitSignal{}
	}
	if reason == "" { reason = http.StatusText(status) }
	return LimitSignal{Hit: true, Kind: kind, Status: status, Reason: reason}
}

func classify(status int, headers http.Header, body []byte) (LimitKind, string) {
	lowerBody := strings.ToLower(string(body))
	if status == http.StatusTooManyRequests {
		if strings.Contains(lowerBody, "quota") || strings.Contains(lowerBody, "usage limit") || strings.Contains(lowerBody, "insufficient_quota") {
			return LimitQuota, snippet(body)
		}
		return LimitRate, snippet(body)
	}
	if status == 402 || status == 403 {
		if hasAny(lowerBody, "usage limit", "quota exceeded", "insufficient_quota", "billing", "credit", "rate limit", "too many requests") {
			return LimitUsage, snippet(body)
		}
	}
	if status >= 500 && status <= 599 {
		if hasAny(lowerBody, "overloaded", "capacity", "temporarily unavailable", "rate limit", "too many requests") {
			return LimitOverloaded, snippet(body)
		}
	}
	var obj map[string]any
	if json.Unmarshal(body, &obj) == nil {
		if k, r := classifyJSON(obj); k != LimitNone {
			return k, r
		}
	}
	if hasAny(lowerBody, "usage limit", "quota exceeded", "insufficient_quota", "rate limit exceeded", "too many requests") {
		if hasAny(lowerBody, "quota", "usage limit", "insufficient_quota") { return LimitQuota, snippet(body) }
		return LimitRate, snippet(body)
	}
	_ = headers
	return LimitNone, ""
}

func classifyJSON(v any) (LimitKind, string) {
	switch x := v.(type) {
	case map[string]any:
		if e, ok := x["error"]; ok {
			if k, r := classifyJSON(e); k != LimitNone { return k, r }
		}
		msg := str(x["message"]) + " " + str(x["error"]) + " " + str(x["detail"])
		code := strings.ToLower(str(x["code"]) + " " + str(x["type"]) + " " + str(x["status"]))
		all := strings.ToLower(msg + " " + code)
		if hasAny(code, "insufficient_quota", "quota_exceeded", "usage_limit") || hasAny(all, "usage limit", "quota exceeded", "insufficient_quota") {
			return LimitQuota, firstNonEmpty(str(x["message"]), str(x["detail"]), code)
		}
		if hasAny(code, "rate_limit", "too_many_requests") || hasAny(all, "rate limit", "too many requests") {
			return LimitRate, firstNonEmpty(str(x["message"]), str(x["detail"]), code)
		}
		for _, vv := range x { if k, r := classifyJSON(vv); k != LimitNone { return k, r } }
	case []any:
		for _, vv := range x { if k, r := classifyJSON(vv); k != LimitNone { return k, r } }
	}
	return LimitNone, ""
}

func str(v any) string { s, _ := v.(string); return s }
func hasAny(s string, needles ...string) bool {
	for _, n := range needles { if strings.Contains(s, n) { return true } }
	return false
}
func firstNonEmpty(v ...string) string {
	for _, s := range v { if strings.TrimSpace(s) != "" { return strings.TrimSpace(s) } }
	return ""
}
func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 180 { return s[:180] + "..." }
	return s
}
