package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	webhookDeliveryTimeout = 10 * time.Second
	webhookResponseLimit   = 512
	maxWebhookSecretLength = 256
)

// webhookRetryDelay 首次失败后等待多久再重试一次；测试中会调小。
var webhookRetryDelay = time.Second

// webhookURLPattern 用于日志脱敏：把地址里的查询串（access_token / key 等）全部抹掉。
var webhookURLPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// notificationChannelView 回传给浏览器的渠道状态，只包含可公开信息。
type notificationChannelView struct {
	Type         string `json:"type"`
	Configured   bool   `json:"configured"`
	HasSecret    bool   `json:"hasSecret"`
	EndpointHost string `json:"endpointHost,omitempty"`
}

// deliveryResult 一次投递的真实结果：能区分网络失败、HTTP 失败与厂商业务失败。
type deliveryResult struct {
	Type       string `json:"type"`
	OK         bool   `json:"ok"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
	VendorCode int    `json:"vendorCode,omitempty"`
	Message    string `json:"message,omitempty"`
}

// channelRequest 保存或测试单个渠道时的请求体。
type channelRequest struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

// channelProvider 按渠道组装请求并解析响应体。check 返回厂商业务码，0 表示成功。
type channelProvider interface {
	build(cred notificationChannelCredential, payload webhookPayload) (string, []byte, error)
	check(raw []byte) (int, string)
	retryable(code int) bool
}

func isNotificationChannelType(channelType string) bool {
	for _, known := range notificationChannelOrder {
		if known == channelType {
			return true
		}
	}
	return false
}

func channelProviderFor(channelType string) (channelProvider, error) {
	switch channelType {
	case notificationChannelDingTalk, notificationChannelWeCom, notificationChannelFeishu:
		return textChannelProvider{channelType: channelType}, nil
	case notificationChannelCustom:
		return customChannelProvider{}, nil
	}
	return nil, errors.New("notification channel type is invalid")
}

// validateNotificationChannel 校验并规范化单个渠道配置。密钥只对钉钉与飞书有效。
func validateNotificationChannel(channelType, urlValue, secret string) (notificationChannelCredential, error) {
	if !isNotificationChannelType(channelType) {
		return notificationChannelCredential{}, errors.New("notification channel type is invalid")
	}
	cleanURL, err := validateWebhookURL(urlValue)
	if err != nil {
		return notificationChannelCredential{}, err
	}
	cleanSecret := strings.TrimSpace(secret)
	if cleanSecret != "" {
		if channelType != notificationChannelDingTalk && channelType != notificationChannelFeishu {
			return notificationChannelCredential{}, errors.New("webhook secret is only supported by dingtalk and feishu channels")
		}
		if len(cleanSecret) > maxWebhookSecretLength || strings.ContainsAny(cleanSecret, "\x00\r\n") {
			return notificationChannelCredential{}, errors.New("webhook secret is invalid")
		}
	}
	return notificationChannelCredential{URL: cleanURL, Secret: cleanSecret}, nil
}

// webhookEndpointHost 只取主机名，用于在界面上帮用户确认地址填的是哪个服务。
func webhookEndpointHost(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return ""
	}
	return parsed.Host
}

// textChannelProvider 钉钉 / 企业微信 / 飞书群机器人都走纯文本消息，差异只在字段名与加签方式。
type textChannelProvider struct {
	channelType string
}

func (p textChannelProvider) build(
	cred notificationChannelCredential,
	payload webhookPayload,
) (string, []byte, error) {
	text := channelText(payload)
	endpoint := strings.TrimSpace(cred.URL)
	secret := strings.TrimSpace(cred.Secret)
	body := map[string]any{}
	switch p.channelType {
	case notificationChannelDingTalk:
		body["msgtype"] = "text"
		body["text"] = map[string]string{"content": text}
		// 钉钉开启「加签」时，timestamp 与 sign 必须挂在 URL 上（毫秒 + HMAC）。
		if secret != "" {
			timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
			endpoint = appendQuery(endpoint, "timestamp", timestamp)
			endpoint = appendQuery(endpoint, "sign", dingTalkSign(timestamp, secret))
		}
	case notificationChannelWeCom:
		body["msgtype"] = "text"
		body["text"] = map[string]string{"content": text}
	case notificationChannelFeishu:
		body["msg_type"] = "text"
		body["content"] = map[string]string{"text": text}
		// 飞书开启「签名校验」时，timestamp 与 sign 放在请求体里（秒 + HMAC）。
		if secret != "" {
			timestamp := strconv.FormatInt(time.Now().Unix(), 10)
			body["timestamp"] = timestamp
			body["sign"] = feishuSign(timestamp, secret)
		}
	default:
		return "", nil, errors.New("notification channel type is invalid")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", nil, errors.New("prepare webhook payload")
	}
	return endpoint, raw, nil
}

func (p textChannelProvider) check(raw []byte) (int, string) {
	if p.channelType == notificationChannelFeishu {
		// 飞书新旧两套字段：code/msg 与 StatusCode/StatusMessage，任一处非 0 都算失败。
		var response struct {
			Code          int    `json:"code"`
			Msg           string `json:"msg"`
			StatusCode    int    `json:"StatusCode"`
			StatusMessage string `json:"StatusMessage"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return 0, ""
		}
		if response.Code != 0 {
			return response.Code, response.Msg
		}
		if response.StatusCode != 0 {
			return response.StatusCode, response.StatusMessage
		}
		return 0, ""
	}
	var response struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return 0, ""
	}
	return response.ErrCode, response.ErrMsg
}

func (p textChannelProvider) retryable(code int) bool {
	// 企业微信 45009 是每分钟 20 条的频率限制，稍后重试有意义。
	return p.channelType == notificationChannelWeCom && code == 45009
}

// customChannelProvider 保留旧版自有 JSON 载荷，成功与否只看 HTTP 状态码。
type customChannelProvider struct{}

func (customChannelProvider) build(
	cred notificationChannelCredential,
	payload webhookPayload,
) (string, []byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", nil, errors.New("prepare webhook payload")
	}
	return strings.TrimSpace(cred.URL), raw, nil
}

func (customChannelProvider) check([]byte) (int, string) { return 0, "" }

func (customChannelProvider) retryable(int) bool { return false }

// channelText 生成三个群机器人共用的纯文本消息。首行固定为 Restic Backup，
// 方便在机器人「自定义关键词」里统一填同一个关键词。
func channelText(payload webhookPayload) string {
	var builder strings.Builder
	builder.WriteString("Restic Backup\n")
	builder.WriteString("[" + payload.Severity + "] " + payload.Title)
	if name := repositoryDisplayName(payload); name != "" {
		builder.WriteString("\n仓库：" + name)
	}
	if taskName := strings.TrimSpace(payload.TaskName); taskName != "" {
		builder.WriteString("\n任务：" + taskName)
	}
	if message := strings.TrimSpace(payload.Message); message != "" {
		builder.WriteString("\n" + message)
	}
	if !payload.OccurredAt.IsZero() {
		builder.WriteString("\n" + payload.OccurredAt.UTC().Format(time.RFC3339))
	}
	return builder.String()
}

func repositoryDisplayName(payload webhookPayload) string {
	for _, key := range []string{"name", "id"} {
		if value, ok := payload.Repository[key].(string); ok {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

// appendQuery 在已有查询串后追加参数；钉钉的机器人地址本来带 access_token，
// 必须用 & 追加，否则会破坏 access_token。
func appendQuery(endpoint, key, value string) string {
	separator := "?"
	if strings.Contains(endpoint, "?") {
		separator = "&"
	}
	return endpoint + separator + key + "=" + url.QueryEscape(value)
}

// signWithSecret 钉钉与飞书共用同一套算法：以 "timestamp\nsecret" 为密钥，
// 对空串做 HMAC-SHA256 后取标准 base64。差异只有时间戳单位与放的位置。
func signWithSecret(timestamp, secret string) string {
	mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
	mac.Write(nil)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func dingTalkSign(timestamp, secret string) string {
	return signWithSecret(timestamp, secret)
}

func feishuSign(timestamp, secret string) string {
	return signWithSecret(timestamp, secret)
}

// webhookTestPayload 测试通知使用的固定载荷。
func webhookTestPayload(now time.Time) webhookPayload {
	return webhookPayload{
		Event:      "webhook_test",
		Title:      "Restic Backup webhook test",
		Message:    "Webhook delivery is configured correctly.",
		Severity:   "info",
		OccurredAt: now.UTC(),
	}
}

// deliverChannel 投递一次通知。网络错误、HTTP 5xx 与可重试的厂商错误码会再试一次，
// 签名错误、4xx 等确定性失败不重试。
func (s *service) deliverChannel(
	ctx context.Context,
	channelType string,
	cred notificationChannelCredential,
	payload webhookPayload,
) deliveryResult {
	result := deliveryResult{Type: channelType}
	provider, err := channelProviderFor(channelType)
	if err != nil {
		result.Message = err.Error()
		return result
	}
	endpoint, body, err := provider.build(cred, payload)
	if err != nil {
		result.Message = err.Error()
		return result
	}
	client := s.httpClient
	if client == nil {
		client = &http.Client{Timeout: webhookDeliveryTimeout}
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return result
			case <-time.After(webhookRetryDelay):
			}
		}
		retry := false
		result, retry = s.postChannel(ctx, client, provider, channelType, endpoint, body)
		if result.OK || !retry {
			return result
		}
	}
	return result
}

func (s *service) postChannel(
	ctx context.Context,
	client *http.Client,
	provider channelProvider,
	channelType, endpoint string,
	body []byte,
) (deliveryResult, bool) {
	result := deliveryResult{Type: channelType}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		result.Message = "prepare webhook request"
		return result, false
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "Restic-Backup-Webhook/1")

	response, err := client.Do(request)
	if err != nil {
		// 不拼接 err.Error()：Go 的错误串包含完整 URL，会把 access_token 写进日志。
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			result.Message = "webhook delivery timed out"
			return result, false
		}
		result.Message = "webhook delivery failed"
		return result, true
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, webhookResponseLimit))
	result.HTTPStatus = response.StatusCode
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		result.Message = "webhook returned HTTP " + strconv.Itoa(response.StatusCode)
		// 自定义接收端的响应体可能回显请求方信息，因此只在厂商渠道上附带原文。
		if channelType != notificationChannelCustom {
			if brief := sanitizeWebhookText(string(raw)); brief != "" {
				result.Message += ": " + brief
			}
		}
		return result, response.StatusCode >= 500
	}
	code, vendorMessage := provider.check(raw)
	result.VendorCode = code
	if code != 0 {
		result.Message = channelErrorMessage(channelType, code, vendorMessage)
		return result, provider.retryable(code)
	}
	result.OK = true
	return result, false
}

// channelErrorMessage 把厂商错误码翻译成可操作的提示，并保留原始码与文案便于搜索。
func channelErrorMessage(channelType string, code int, vendorMessage string) string {
	hint := ""
	switch channelType {
	case notificationChannelDingTalk:
		switch code {
		case 310000:
			hint = "加签校验失败：请检查加签密钥；若机器人开启了自定义关键词，消息需包含该关键词，并确认出口 IP 在安全设置白名单内"
		case 300001, 300005:
			hint = "机器人 token 无效或已被移出群：请在群设置中重新添加机器人，复制新的 Webhook 地址（含 access_token=）后重新保存"
		}
	case notificationChannelFeishu:
		switch code {
		case 19021:
			hint = "签名校验失败：请检查飞书机器人「签名校验」密钥是否与机器人后台一致"
		case 19001:
			hint = "Webhook 地址无效或机器人已被删除：请重新复制飞书群机器人的 Webhook 地址后重试"
		case 9499:
			hint = "飞书拒绝了本次请求：请检查消息内容与请求格式，并确认机器人仍可用后重试"
		}
	case notificationChannelWeCom:
		switch code {
		case 93000:
			hint = "Webhook 无效：请重新复制企业微信机器人的完整地址（含 key=）"
		case 45009:
			hint = "推送频率超限：企业微信机器人每分钟最多 20 条，请稍后再试"
		}
	}
	detail := "返回错误 " + strconv.Itoa(code)
	if message := sanitizeWebhookText(vendorMessage); message != "" {
		detail += "：" + message
	}
	if hint != "" {
		return hint + "（" + detail + "）"
	}
	return detail
}

// sanitizeWebhookText 抹掉可能出现在响应体或错误串里的完整 Webhook 地址。
func sanitizeWebhookText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = strings.Join(strings.Fields(value), " ")
	if len(value) > 200 {
		value = value[:200] + "..."
	}
	return webhookURLPattern.ReplaceAllStringFunc(value, func(match string) string {
		if parsed, err := url.Parse(match); err == nil && parsed.Host != "" {
			return parsed.Scheme + "://" + parsed.Host + "/***"
		}
		return "***"
	})
}

// testNotificationChannel 发送一条测试通知。cred 里给了地址就用这份未保存的配置，
// 否则沿用已保存的配置，便于设置页先测后存。
func (s *service) testNotificationChannel(
	ctx context.Context,
	channelType string,
	cred notificationChannelCredential,
) (deliveryResult, error) {
	if !isNotificationChannelType(channelType) {
		return deliveryResult{}, errors.New("notification channel type is invalid")
	}
	target := cred
	if strings.TrimSpace(target.URL) == "" {
		target = s.store.notificationChannel(channelType)
	} else {
		if strings.TrimSpace(target.Secret) == "" {
			saved := s.store.notificationChannel(channelType)
			if strings.TrimSpace(saved.URL) == strings.TrimSpace(target.URL) {
				target.Secret = saved.Secret
			}
		}
		cleaned, err := validateNotificationChannel(channelType, target.URL, target.Secret)
		if err != nil {
			return deliveryResult{}, err
		}
		target = cleaned
	}
	if strings.TrimSpace(target.URL) == "" {
		return deliveryResult{}, errors.New("webhook is not configured")
	}
	result := s.deliverChannel(ctx, channelType, target, webhookTestPayload(s.clockNow()))
	return result, nil
}
