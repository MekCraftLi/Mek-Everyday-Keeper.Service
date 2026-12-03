package energy

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type MeterQueryError struct {
	Message    string
	ErrorType  string
	HTTPStatus *int
}

func (e *MeterQueryError) Error() string {
	return e.Message
}

type MeterReading struct {
	Balance             *float64
	Power               *float64
	RawData             map[string]any
	RawJSON             string
	HTTPStatus          int
	CredNotifyThreshold *float64
	CredNotifyWebhook   string
}

func Dig(obj any, path string) any {
	if strings.TrimSpace(path) == "" || obj == nil {
		return nil
	}
	cur := obj
	for _, part := range strings.Split(path, ".") {
		switch typed := cur.(type) {
		case []any:
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(typed) {
				return nil
			}
			cur = typed[idx]
		case map[string]any:
			val, ok := typed[part]
			if !ok {
				return nil
			}
			cur = val
		default:
			return nil
		}
		if cur == nil {
			return nil
		}
	}
	return cur
}

func ParseNumber(v any) *float64 {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case float64:
		val := x
		return &val
	case int:
		val := float64(x)
		return &val
	case int64:
		val := float64(x)
		return &val
	case string:
		cleaned := strings.TrimSpace(strings.ReplaceAll(x, ",", ""))
		if cleaned == "" {
			return nil
		}
		if f, err := strconv.ParseFloat(cleaned, 64); err == nil {
			return &f
		}
		for i := 0; i < len(cleaned); i++ {
			b := cleaned[i]
			isSign := (b == '+' || b == '-') && i+1 < len(cleaned) && cleaned[i+1] >= '0' && cleaned[i+1] <= '9'
			if (b >= '0' && b <= '9') || isSign {
				j := i + 1
				seenDot := false
				for j < len(cleaned) {
					c := cleaned[j]
					if c >= '0' && c <= '9' {
						j++
					} else if c == '.' && !seenDot && j+1 < len(cleaned) && cleaned[j+1] >= '0' && cleaned[j+1] <= '9' {
						seenDot = true
						j++
					} else {
						break
					}
				}
				if f, err := strconv.ParseFloat(cleaned[i:j], 64); err == nil {
					return &f
				}
			}
		}
	}
	return nil
}

func looksLikeJSONAuthError(data map[string]any) bool {
	for _, key := range []string{"code", "status", "errcode", "errno"} {
		if val, ok := data[key]; ok {
			s := fmt.Sprintf("%v", val)
			if s == "401" || s == "403" {
				return true
			}
		}
	}
	var sb strings.Builder
	for _, key := range []string{"msg", "message", "errmsg", "error", "detail"} {
		if s, ok := data[key].(string); ok {
			sb.WriteString(strings.ToLower(s))
			sb.WriteByte(' ')
		}
	}
	combined := sb.String()
	for _, kw := range []string{"token", "未登录", "登录过期", "登录失效", "重新登录", "未授权", "unauthorized", "鉴权"} {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

func QueryMeter(ctx context.Context, credPath string) (*MeterReading, *MeterQueryError) {
	raw, err := os.ReadFile(credPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, &MeterQueryError{Message: fmt.Sprintf("缺少配置文件: %s", credPath), ErrorType: "missing_cred"}
		}
		return nil, &MeterQueryError{Message: fmt.Sprintf("读取 qf.cred.json 失败: %v", err), ErrorType: "parse_error"}
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, &MeterQueryError{Message: fmt.Sprintf("qf.cred.json JSON 解析失败: %v", err), ErrorType: "parse_error"}
	}
	rawURL, _ := cfg["url"].(string)
	if strings.TrimSpace(rawURL) == "" {
		return nil, &MeterQueryError{Message: "配置文件缺少必填字段: url", ErrorType: "parse_error"}
	}
	hdrObj, _ := cfg["headers"].(map[string]any)
	if len(hdrObj) == 0 {
		return nil, &MeterQueryError{Message: "配置文件缺少必填字段: headers", ErrorType: "parse_error"}
	}

	method := "GET"
	if m, ok := cfg["method"].(string); ok && strings.TrimSpace(m) != "" {
		method = strings.ToUpper(strings.TrimSpace(m))
	}
	timeoutSec := 15.0
	if t := ParseNumber(cfg["timeout"]); t != nil && *t >= 1 {
		timeoutSec = *t
	}
	verify := true
	if v, ok := cfg["verify"].(bool); ok {
		verify = v
	}
	trustEnv := false
	if v, ok := cfg["trust_env"].(bool); ok {
		trustEnv = v
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, &MeterQueryError{Message: fmt.Sprintf("无效 URL: %v", err), ErrorType: "parse_error"}
	}
	if paramsObj, ok := cfg["params"].(map[string]any); ok && len(paramsObj) > 0 {
		q := parsedURL.Query()
		for k, v := range paramsObj {
			if v != nil {
				q.Set(k, fmt.Sprintf("%v", v))
			}
		}
		parsedURL.RawQuery = q.Encode()
	}

	var bodyReader io.Reader
	if jsonBody, ok := cfg["json"]; ok && jsonBody != nil {
		b, _ := json.Marshal(jsonBody)
		bodyReader = bytes.NewReader(b)
	} else if dataBody, ok := cfg["data"]; ok && dataBody != nil {
		if s, ok := dataBody.(string); ok {
			bodyReader = strings.NewReader(s)
		} else if m, ok := dataBody.(map[string]any); ok {
			form := url.Values{}
			for k, v := range m {
				if v != nil {
					form.Set(k, fmt.Sprintf("%v", v))
				}
			}
			bodyReader = strings.NewReader(form.Encode())
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec*float64(time.Second)))
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, parsedURL.String(), bodyReader)
	if err != nil {
		return nil, &MeterQueryError{Message: fmt.Sprintf("构造请求失败: %v", err), ErrorType: "parse_error"}
	}
	for k, v := range hdrObj {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		}
	}

	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: !verify}, //nolint:gosec
	}
	if trustEnv {
		tr.Proxy = http.ProxyFromEnvironment
	}
	client := &http.Client{Transport: tr, Timeout: time.Duration(timeoutSec * float64(time.Second))}

	resp, err := client.Do(req)
	if err != nil {
		return nil, &MeterQueryError{Message: fmt.Sprintf("请求全房通接口失败: %v", err), ErrorType: "network_error"}
	}
	defer resp.Body.Close()

	status := resp.StatusCode
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, &MeterQueryError{Message: fmt.Sprintf("读取响应失败: %v", err), ErrorType: "network_error", HTTPStatus: &status}
	}
	bodyText := string(bodyBytes)

	if status == 401 || status == 403 {
		return nil, &MeterQueryError{
			Message:    fmt.Sprintf("鉴权失败 HTTP %d：token 可能已过期，请重新抓包更新 qf.cred.json", status),
			ErrorType:  "auth_error",
			HTTPStatus: &status,
		}
	}
	if status >= 400 {
		return nil, &MeterQueryError{
			Message:    fmt.Sprintf("接口返回异常 HTTP %d: %s", status, clipRunes(bodyText, 300)),
			ErrorType:  "http_error",
			HTTPStatus: &status,
		}
	}

	var data map[string]any
	if err := json.Unmarshal(bodyBytes, &data); err != nil {
		return nil, &MeterQueryError{
			Message:    fmt.Sprintf("接口返回不是有效 JSON (HTTP %d): %s", status, clipRunes(bodyText, 300)),
			ErrorType:  "parse_error",
			HTTPStatus: &status,
		}
	}

	fields, _ := cfg["fields"].(map[string]any)
	balPath, _ := fields["balance"].(string)
	pwrPath, _ := fields["power"].(string)
	balance := ParseNumber(Dig(data, balPath))
	power := ParseNumber(Dig(data, pwrPath))
	if balance == nil && power == nil {
		snippet := clipRunes(bodyText, 240)
		if looksLikeJSONAuthError(data) {
			return nil, &MeterQueryError{
				Message:    fmt.Sprintf("接口返回鉴权失效（请重新抓包更新 qf.cred.json）: %s", snippet),
				ErrorType:  "auth_error",
				HTTPStatus: &status,
			}
		}
		return nil, &MeterQueryError{
			Message:    fmt.Sprintf("未能按 fields 路径提取到 balance 或 power，响应片段: %s", snippet),
			ErrorType:  "parse_error",
			HTTPStatus: &status,
		}
	}

	var credThresh *float64
	var credWebhook string
	if notifyCfg, ok := cfg["notify"].(map[string]any); ok {
		credThresh = ParseNumber(notifyCfg["threshold"])
		if wh, ok := notifyCfg["webhook"].(string); ok {
			credWebhook = strings.TrimSpace(wh)
		}
	}

	rawJSON := bodyText
	if len(rawJSON) > 65536 {
		rawJSON = rawJSON[:65536]
	}

	return &MeterReading{
		Balance:             balance,
		Power:               power,
		RawData:             data,
		RawJSON:             rawJSON,
		HTTPStatus:          status,
		CredNotifyThreshold: credThresh,
		CredNotifyWebhook:   credWebhook,
	}, nil
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
