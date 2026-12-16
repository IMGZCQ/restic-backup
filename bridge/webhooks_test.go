package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWebhookSignaturesMatchVendorAlgorithm(t *testing.T) {
	// 期望值用独立实现（Python hmac + base64）按官方文档算好后固定在这里，
	// 防止后续重构悄悄改掉钉钉 / 飞书的加签算法。
	cases := []struct {
		name      string
		got       func(string, string) string
		timestamp string
		secret    string
		want      string
	}{
		{
			// 钉钉：key=secret，msg=timestamp+"\n"+secret
			name:      "dingtalk",
			got:       dingTalkSign,
			timestamp: "1700000000000",
			secret:    "SECdingtest",
			want:      "zPIrJiQGZgUbABSJZjjhefSfaMkHoV99JUBkNJHB3Lo=",
		},
		{
			// 飞书：key=timestamp+"\n"+secret，msg=""
			name:      "feishu",
			got:       feishuSign,
			timestamp: "1700000000",
			secret:    "feishutest",
			want:      "haBruccblxZRGfQ+rs6Ecglg9ZfbZEqTZYjCVhgR66E=",
		},
	}
	for _, testCase := range cases {
		if got := testCase.got(testCase.timestamp, testCase.secret); got != testCase.want {
			t.Fatalf("%s sign mismatch: got %q want %q", testCase.name, got, testCase.want)
		}
	}
	// 两个平台的算法方向相反，绝不能共用同一个实现（曾因此导致钉钉 310000）。
	if dingTalkSign("1700000000000", "SECdingtest") == feishuSign("1700000000000", "SECdingtest") {
		t.Fatal("dingtalk and feishu must not share the same signing formula")
	}
}

func TestDingTalkBuildTrimsSecretWhitespace(t *testing.T) {
	provider, err := channelProviderFor(notificationChannelDingTalk)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, _, err := provider.build(
		notificationChannelCredential{
			URL:    "https://oapi.dingtalk.com/robot/send?access_token=abc",
			Secret: "  SECcopy-paste\r\n",
		},
		webhookTestPayload(time.Now()),
	)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if got, want := query.Get("sign"), dingTalkSign(query.Get("timestamp"), "SECcopy-paste"); got != want {
		t.Fatalf("leading/trailing whitespace in the secret changed the signature: got %q want %q", got, want)
	}
}

func TestChannelBuildRendersVendorPayload(t *testing.T) {
	payload := webhookPayload{
		Event:      "backup_failed",
		Title:      "备份失败",
		Message:    "仓库「Docs」备份失败：repository is offline。",
		Severity:   "error",
		OccurredAt: time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC),
		TaskName:   "Nightly",
		Repository: map[string]any{"id": "repo-1", "name": "Docs"},
	}

	dingtalk, err := channelProviderFor(notificationChannelDingTalk)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, body, err := dingtalk.build(
		notificationChannelCredential{
			URL:    "https://oapi.dingtalk.com/robot/send?access_token=abc",
			Secret: "SECtest",
		},
		payload,
	)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if query.Get("access_token") != "abc" {
		t.Fatalf("access_token was lost: %s", endpoint)
	}
	if query.Get("timestamp") == "" || query.Get("sign") == "" {
		t.Fatalf("dingtalk signature missing from URL: %s", endpoint)
	}
	timestamp := query.Get("timestamp")
	if len(timestamp) != 13 || strings.Trim(timestamp, "0123456789") != "" {
		t.Fatalf("dingtalk timestamp must be a 13-digit millisecond value: %q", timestamp)
	}
	if query.Get("sign") != dingTalkSign(timestamp, "SECtest") {
		t.Fatalf("dingtalk sign does not match the timestamp actually sent: %s", endpoint)
	}
	var dingtalkBody map[string]any
	if err := json.Unmarshal(body, &dingtalkBody); err != nil {
		t.Fatal(err)
	}
	if dingtalkBody["msgtype"] != "text" {
		t.Fatalf("unexpected dingtalk body: %s", body)
	}
	content := dingtalkBody["text"].(map[string]any)["content"].(string)
	if !strings.Contains(content, "[错误] 备份失败") || !strings.Contains(content, "Docs") {
		t.Fatalf("dingtalk content lost fields: %q", content)
	}
	if strings.Contains(content, "仓库：") || strings.Contains(content, "任务：") {
		t.Fatalf("dingtalk content still repeats repository/task lines: %q", content)
	}
	wanted := "Restic Backup\n[错误] 备份失败\n仓库「Docs」备份失败：repository is offline。\n2026-12-12T08:00:00Z"
	if content != wanted {
		t.Fatalf("unexpected dingtalk text layout:\n got %q\nwant %q", content, wanted)
	}

	wecom, err := channelProviderFor(notificationChannelWeCom)
	if err != nil {
		t.Fatal(err)
	}
	_, body, err = wecom.build(notificationChannelCredential{URL: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=k"}, payload)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"msgtype":"text"`) {
		t.Fatalf("unexpected wecom body: %s", body)
	}

	feishu, err := channelProviderFor(notificationChannelFeishu)
	if err != nil {
		t.Fatal(err)
	}
	_, body, err = feishu.build(
		notificationChannelCredential{URL: "https://open.feishu.cn/open-apis/bot/v2/hook/x", Secret: "feishutest"},
		payload,
	)
	if err != nil {
		t.Fatal(err)
	}
	var feishuBody map[string]any
	if err := json.Unmarshal(body, &feishuBody); err != nil {
		t.Fatal(err)
	}
	if feishuBody["msg_type"] != "text" {
		t.Fatalf("unexpected feishu body: %s", body)
	}
	if feishuBody["timestamp"] == "" || feishuBody["sign"] == "" {
		t.Fatalf("feishu signature missing from body: %s", body)
	}

	custom, err := channelProviderFor(notificationChannelCustom)
	if err != nil {
		t.Fatal(err)
	}
	_, body, err = custom.build(notificationChannelCredential{URL: "http://127.0.0.1:1/hook"}, payload)
	if err != nil {
		t.Fatal(err)
	}
	var customBody webhookPayload
	if err := json.Unmarshal(body, &customBody); err != nil {
		t.Fatal(err)
	}
	if customBody.Event != payload.Event || customBody.Title != payload.Title ||
		customBody.Severity != payload.Severity || customBody.TaskName != payload.TaskName {
		t.Fatalf("custom payload changed: %s", body)
	}
	if customBody.Repository["name"] != "Docs" {
		t.Fatalf("custom payload lost repository: %s", body)
	}
}

func TestDeliveryRejectsBusinessFailureOnHTTP200(t *testing.T) {
	cases := []struct {
		name        string
		channelType string
		status      int
		body        string
		wantOK      bool
		wantCode    int
		wantMessage string
	}{
		{
			name:        "dingtalk success",
			channelType: notificationChannelDingTalk,
			status:      http.StatusOK,
			body:        `{"errcode":0,"errmsg":"ok"}`,
			wantOK:      true,
		},
		{
			name:        "dingtalk signature failure",
			channelType: notificationChannelDingTalk,
			status:      http.StatusOK,
			body:        `{"errcode":310000,"errmsg":"sign not match"}`,
			wantCode:    310000,
			wantMessage: "加签校验失败",
		},
		{
			name:        "dingtalk token removed from group",
			channelType: notificationChannelDingTalk,
			status:      http.StatusOK,
			body:        `{"errcode":300005,"errmsg":"token is not exist"}`,
			wantCode:    300005,
			wantMessage: "已被移出群",
		},
		{
			name:        "dingtalk invalid token",
			channelType: notificationChannelDingTalk,
			status:      http.StatusOK,
			body:        `{"errcode":300001,"errmsg":"invalid token"}`,
			wantCode:    300001,
			wantMessage: "已被移出群",
		},
		{
			name:        "wecom invalid webhook",
			channelType: notificationChannelWeCom,
			status:      http.StatusOK,
			body:        `{"errcode":93000,"errmsg":"invalid webhook url"}`,
			wantCode:    93000,
			wantMessage: "Webhook 无效",
		},
		{
			name:        "wecom rate limited",
			channelType: notificationChannelWeCom,
			status:      http.StatusOK,
			body:        `{"errcode":45009,"errmsg":"api freq out of limit"}`,
			wantCode:    45009,
			wantMessage: "推送频率超限",
		},
		{
			name:        "feishu signature failure",
			channelType: notificationChannelFeishu,
			status:      http.StatusOK,
			body:        `{"code":19021,"msg":"sign match fail"}`,
			wantCode:    19021,
			wantMessage: "签名校验失败",
		},
		{
			name:        "feishu legacy status field",
			channelType: notificationChannelFeishu,
			status:      http.StatusOK,
			body:        `{"StatusCode":19021,"StatusMessage":"sign match fail"}`,
			wantCode:    19021,
			wantMessage: "签名校验失败",
		},
		{
			name:        "feishu invalid webhook token",
			channelType: notificationChannelFeishu,
			status:      http.StatusOK,
			body:        `{"code":19001,"msg":"param invalid: incoming webhook access token invalid"}`,
			wantCode:    19001,
			wantMessage: "Webhook 地址无效",
		},
		{
			name:        "feishu bad request",
			channelType: notificationChannelFeishu,
			status:      http.StatusOK,
			body:        `{"code":9499,"msg":"Bad Request"}`,
			wantCode:    9499,
			wantMessage: "飞书拒绝了本次请求",
		},
		{
			name:        "feishu success",
			channelType: notificationChannelFeishu,
			status:      http.StatusOK,
			body:        `{"StatusCode":0,"StatusMessage":"success","code":0,"msg":"success"}`,
			wantOK:      true,
		},
		{
			name:        "custom accepts 204",
			channelType: notificationChannelCustom,
			status:      http.StatusNoContent,
			wantOK:      true,
		},
		{
			name:        "custom rejects server error",
			channelType: notificationChannelCustom,
			status:      http.StatusInternalServerError,
			body:        `{"error":"boom"}`,
			wantMessage: "HTTP 500",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.WriteHeader(testCase.status)
				_, _ = io.WriteString(w, testCase.body)
			}))
			defer server.Close()

			svc := &service{httpClient: server.Client(), clock: time.Now}
			result := svc.deliverChannel(
				context.Background(),
				testCase.channelType,
				notificationChannelCredential{URL: server.URL},
				webhookTestPayload(time.Now()),
			)
			if result.OK != testCase.wantOK {
				t.Fatalf("unexpected result: %+v", result)
			}
			if result.VendorCode != testCase.wantCode {
				t.Fatalf("unexpected vendor code: %+v", result)
			}
			if testCase.wantMessage != "" && !strings.Contains(result.Message, testCase.wantMessage) {
				t.Fatalf("unexpected message: %+v", result)
			}
			if testCase.channelType == notificationChannelCustom && !testCase.wantOK {
				if strings.Contains(result.Message, "boom") {
					t.Fatalf("custom channel must not echo the receiver body: %+v", result)
				}
			}
		})
	}
}

func TestDeliveryRetriesServerErrorOnce(t *testing.T) {
	previous := webhookRetryDelay
	webhookRetryDelay = time.Millisecond
	defer func() { webhookRetryDelay = previous }()

	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	svc := &service{httpClient: server.Client(), clock: time.Now}
	result := svc.deliverChannel(
		context.Background(),
		notificationChannelCustom,
		notificationChannelCredential{URL: server.URL},
		webhookTestPayload(time.Now()),
	)
	if !result.OK {
		t.Fatalf("expected retry to succeed: %+v", result)
	}
	if attempts != 2 {
		t.Fatalf("expected exactly 2 attempts, got %d", attempts)
	}
}

func TestDeliveryDoesNotRetrySignatureFailure(t *testing.T) {
	previous := webhookRetryDelay
	webhookRetryDelay = time.Millisecond
	defer func() { webhookRetryDelay = previous }()

	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		_, _ = io.WriteString(w, `{"errcode":310000,"errmsg":"sign not match"}`)
	}))
	defer server.Close()

	svc := &service{httpClient: server.Client(), clock: time.Now}
	result := svc.deliverChannel(
		context.Background(),
		notificationChannelDingTalk,
		notificationChannelCredential{URL: server.URL},
		webhookTestPayload(time.Now()),
	)
	if result.OK {
		t.Fatalf("expected failure: %+v", result)
	}
	if attempts != 1 {
		t.Fatalf("signature failures must not be retried, got %d attempts", attempts)
	}
}

func TestNotificationDeliversToEveryConfiguredChannel(t *testing.T) {
	customPayloads := make(chan webhookPayload, 4)
	dingtalkBodies := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(r.URL.Path, "custom") {
			var payload webhookPayload
			if err := json.Unmarshal(raw, &payload); err != nil {
				http.Error(w, "invalid payload", http.StatusBadRequest)
				return
			}
			customPayloads <- payload
			w.WriteHeader(http.StatusNoContent)
			return
		}
		dingtalkBodies <- string(raw)
		_, _ = io.WriteString(w, `{"errcode":310000,"errmsg":"sign not match"}`)
	}))
	defer server.Close()

	store, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.setNotificationChannel(notificationChannelCustom, server.URL+"/custom", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.setNotificationChannel(notificationChannelDingTalk, server.URL+"/ding", "SECwrong"); err != nil {
		t.Fatal(err)
	}

	svc := &service{
		store:      store,
		httpClient: server.Client(),
		clock:      func() time.Time { return time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC) },
	}
	record, err := store.createRepository("fans", filepath.Join(t.TempDir(), "repo"), "password", false, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	svc.notifyEvent(
		record.repositoryRecord,
		"fan-out",
		"value",
		"backup_failed",
		"Backup failed",
		"boom",
		"error",
		webhookMetadata{},
	)

	select {
	case payload := <-customPayloads:
		if payload.Event != "backup_failed" {
			t.Fatalf("unexpected custom payload: %+v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("custom channel did not receive the notification")
	}
	select {
	case body := <-dingtalkBodies:
		if !strings.Contains(body, `"msgtype":"text"`) {
			t.Fatalf("unexpected dingtalk body: %s", body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("dingtalk channel did not receive the notification")
	}
}

func TestLegacyWebhookURLMigratesToCustomChannel(t *testing.T) {
	dataDir := t.TempDir()
	config := []byte(`{"schema":3,"defaultHost":"legacy","repositories":[]}`)
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	secrets := []byte(`{"backends":{},"webhookUrl":"https://example.test/hook?token=abc"}`)
	if err := os.WriteFile(filepath.Join(dataDir, "secrets.json"), secrets, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if store.config.Schema != currentConfigSchema {
		t.Fatalf("schema was not bumped: %d", store.config.Schema)
	}
	custom := store.notificationChannel(notificationChannelCustom)
	if custom.URL != "https://example.test/hook?token=abc" {
		t.Fatalf("legacy webhook was not migrated: %+v", custom)
	}
	if store.secrets.WebhookURL != custom.URL {
		t.Fatalf("legacy mirror was not kept: %+v", store.secrets)
	}
	settings := store.settings()
	configured := 0
	for _, channel := range settings.Channels {
		if channel.Configured {
			configured++
		}
		if channel.Type == notificationChannelCustom && channel.EndpointHost != "example.test" {
			t.Fatalf("unexpected endpoint host: %+v", channel)
		}
	}
	if configured != 1 || !settings.WebhookConfigured {
		t.Fatalf("unexpected settings: %+v", settings)
	}

	raw, err := os.ReadFile(filepath.Join(dataDir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var persisted secretStore
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.WebhookURL != custom.URL ||
		persisted.NotificationChannels[notificationChannelCustom].URL != custom.URL {
		t.Fatalf("migration was not persisted: %s", raw)
	}

	// 再次打开不应重复迁移，也不应覆盖用户后续修改。
	if err := store.setNotificationChannel(notificationChannelCustom, "https://example.test/hook2", ""); err != nil {
		t.Fatal(err)
	}
	reopened, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.notificationChannel(notificationChannelCustom).URL; got != "https://example.test/hook2" {
		t.Fatalf("second open overwrote the channel: %q", got)
	}
	if reopened.secrets.WebhookURL != "https://example.test/hook2" {
		t.Fatalf("legacy mirror was not updated: %+v", reopened.secrets)
	}
}

func TestSetNotificationChannelKeepsSavedSecretWhenOmitted(t *testing.T) {
	dataDir := t.TempDir()
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.setNotificationChannel(notificationChannelDingTalk, "https://oapi.dingtalk.com/robot/send?access_token=old", "SECkeep"); err != nil {
		t.Fatal(err)
	}
	// 设置页不回显已保存密钥，改地址后留空保存不应丢掉加签配置。
	if err := store.setNotificationChannel(notificationChannelDingTalk, "https://oapi.dingtalk.com/robot/send?access_token=new", ""); err != nil {
		t.Fatal(err)
	}
	got := store.notificationChannel(notificationChannelDingTalk)
	if !strings.Contains(got.URL, "access_token=new") || got.Secret != "SECkeep" {
		t.Fatalf("saved secret was not kept: %+v", got)
	}
	reopened, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if persisted := reopened.notificationChannel(notificationChannelDingTalk); persisted.Secret != "SECkeep" {
		t.Fatalf("kept secret was not persisted: %+v", persisted)
	}
}

func TestChannelValidationRejectsUnsupportedSecret(t *testing.T) {
	if _, err := validateNotificationChannel(notificationChannelCustom, "https://example.test/hook", "secret"); err == nil {
		t.Fatal("custom channel must reject a secret")
	}
	if _, err := validateNotificationChannel(notificationChannelWeCom, "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=k", "secret"); err == nil {
		t.Fatal("wecom channel must reject a secret")
	}
	cred, err := validateNotificationChannel(notificationChannelDingTalk, " https://oapi.dingtalk.com/robot/send?access_token=a ", " SECabc ")
	if err != nil {
		t.Fatal(err)
	}
	if cred.URL != "https://oapi.dingtalk.com/robot/send?access_token=a" || cred.Secret != "SECabc" {
		t.Fatalf("credentials were not normalized: %+v", cred)
	}
	if _, err := validateNotificationChannel("slack", "https://example.test", ""); err == nil {
		t.Fatal("unknown channel type must be rejected")
	}
}
