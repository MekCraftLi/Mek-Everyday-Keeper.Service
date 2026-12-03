package energy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type NotifyResult struct {
	Delivered bool   `json:"delivered"`
	Detail    string `json:"detail"`
	Channel   string `json:"channel"`
}

func postJSONWithProxy(ctx context.Context, targetURL string, payload any, bearer string, proxyURL string, fallbackDirect bool) (map[string]any, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	var attempts []string
	if strings.TrimSpace(proxyURL) != "" {
		attempts = append(attempts, strings.TrimSpace(proxyURL))
		if fallbackDirect {
			attempts = append(attempts, "")
		}
	} else {
		attempts = append(attempts, "")
	}

	var lastErr error
	for _, p := range attempts {
		tr := &http.Transport{}
		if p != "" {
			parsedProxy, perr := url.Parse(p)
			if perr != nil {
				lastErr = fmt.Errorf("proxy parse error: %w", perr)
				continue
			}
			tr.Proxy = http.ProxyURL(parsedProxy)
		}
		client := &http.Client{Transport: tr, Timeout: 15 * time.Second}
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		req, rerr := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
		if rerr != nil {
			cancel()
			lastErr = rerr
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, derr := client.Do(req)
		if derr != nil {
			cancel()
			lastErr = derr
			continue
		}
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		resp.Body.Close()
		cancel()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, clipRunes(string(respBytes), 200))
			continue
		}
		var out map[string]any
		if uerr := json.Unmarshal(respBytes, &out); uerr != nil {
			lastErr = fmt.Errorf("json decode error: %w", uerr)
			continue
		}
		return out, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("request failed")
	}
	return nil, lastErr
}

func sendFeishuAppMessage(ctx context.Context, text, credsPath, chatID, proxy string, fallbackDirect bool) NotifyResult {
	raw, err := os.ReadFile(credsPath)
	if err != nil {
		return NotifyResult{Delivered: false, Detail: fmt.Sprintf("读取飞书凭据失败: %v", err), Channel: "feishu_app"}
	}
	var creds map[string]any
	if err := json.Unmarshal(raw, &creds); err != nil {
		return NotifyResult{Delivered: false, Detail: fmt.Sprintf("解析飞书凭据失败: %v", err), Channel: "feishu_app"}
	}
	appID, _ := creds["app_id"].(string)
	appSecret, _ := creds["app_secret"].(string)
	if appID == "" || appSecret == "" {
		return NotifyResult{Delivered: false, Detail: "飞书凭据缺少 app_id 或 app_secret", Channel: "feishu_app"}
	}

	tokResp, err := postJSONWithProxy(
		ctx,
		"https://open.feishu.cn/open-apis/auth/v3/tenant_access_token/internal",
		map[string]any{"app_id": appID, "app_secret": appSecret},
		"", proxy, fallbackDirect,
	)
	if err != nil {
		return NotifyResult{Delivered: false, Detail: fmt.Sprintf("飞书 API 发送异常: %v", err), Channel: "feishu_app"}
	}
	token, _ := tokResp["tenant_access_token"].(string)
	if token == "" {
		return NotifyResult{Delivered: false, Detail: fmt.Sprintf("获取 tenant_access_token 失败: %v", tokResp), Channel: "feishu_app"}
	}

	contentBytes, _ := json.Marshal(map[string]string{"text": text})
	sendResp, err := postJSONWithProxy(
		ctx,
		"https://open.feishu.cn/open-apis/im/v1/messages?receive_id_type=chat_id",
		map[string]any{
			"receive_id": chatID,
			"msg_type":   "text",
			"content":    string(contentBytes),
		},
		token, proxy, fallbackDirect,
	)
	if err != nil {
		return NotifyResult{Delivered: false, Detail: fmt.Sprintf("飞书 API 发送异常: %v", err), Channel: "feishu_app"}
	}
	codeNum := ParseNumber(sendResp["code"])
	if codeNum == nil || int(*codeNum) != 0 {
		return NotifyResult{
			Delivered: false,
			Detail:    fmt.Sprintf("飞书接口错误 code=%v msg=%v", sendResp["code"], sendResp["msg"]),
			Channel:   "feishu_app",
		}
	}
	msgID, _ := Dig(sendResp, "data.message_id").(string)
	if msgID == "" {
		msgID = "?"
	}
	return NotifyResult{Delivered: true, Detail: "feishu_app sent: " + msgID, Channel: "feishu_app"}
}

func sendWebhookMessage(ctx context.Context, text, webhookURL, proxy string, fallbackDirect bool) NotifyResult {
	var payload map[string]any
	if strings.Contains(webhookURL, "feishu.cn") || strings.Contains(webhookURL, "larksuite.com") {
		payload = map[string]any{"msg_type": "text", "content": map[string]string{"text": text}}
	} else {
		payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": text}}
	}
	resp, err := postJSONWithProxy(ctx, webhookURL, payload, "", proxy, fallbackDirect)
	if err != nil {
		return NotifyResult{Delivered: false, Detail: fmt.Sprintf("Webhook 发送异常: %v", err), Channel: "webhook"}
	}
	raw, _ := json.Marshal(resp)
	return NotifyResult{Delivered: true, Detail: "webhook sent: " + clipRunes(string(raw), 120), Channel: "webhook"}
}

func NotifyFeishu(ctx context.Context, cfg AppConfig, text, extraWebhook string) NotifyResult {
	if !cfg.Feishu.Enabled {
		return NotifyResult{Delivered: false, Detail: "飞书通知已在配置中关闭", Channel: "disabled"}
	}
	proxy := strings.TrimSpace(cfg.Feishu.Proxy)
	credsPath := strings.TrimSpace(cfg.Feishu.CredentialsPath)
	chatID := strings.TrimSpace(cfg.Feishu.ChatID)
	webhook := strings.TrimSpace(cfg.Feishu.WebhookURL)
	if webhook == "" {
		webhook = strings.TrimSpace(extraWebhook)
	}

	if credsPath != "" && chatID != "" && fileExists(credsPath) {
		res := sendFeishuAppMessage(ctx, text, credsPath, chatID, proxy, cfg.Feishu.FallbackDirect)
		if res.Delivered || webhook == "" {
			return res
		}
	}
	if webhook != "" {
		return sendWebhookMessage(ctx, text, webhook, proxy, cfg.Feishu.FallbackDirect)
	}
	return NotifyResult{Delivered: false, Detail: "未配置有效的飞书应用凭据或 Webhook", Channel: "unconfigured"}
}
