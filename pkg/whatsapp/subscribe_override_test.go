package whatsapp_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/shridarpatil/whatomate/pkg/whatsapp"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// subscribeRecorder is a fake Meta that records each POST to subscribed_apps.
type subscribeRecorder struct {
	mu       sync.Mutex
	requests []recordedSubscribe
	status   int
	body     string
}

type recordedSubscribe struct {
	path        string
	contentType string
	auth        string
	form        url.Values
	rawBody     string
}

func newSubscribeRecorder(t *testing.T) (*subscribeRecorder, *httptest.Server) {
	t.Helper()
	rec := &subscribeRecorder{status: http.StatusOK, body: `{"success": true}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(raw))
		rec.mu.Lock()
		rec.requests = append(rec.requests, recordedSubscribe{
			path: r.URL.Path, contentType: r.Header.Get("Content-Type"), auth: r.Header.Get("Authorization"),
			form: form, rawBody: string(raw),
		})
		status, body := rec.status, rec.body
		rec.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return rec, srv
}

var subscribeAccount = &whatsapp.Account{PhoneID: "111", BusinessID: "waba-42", APIVersion: "v26.0", AccessToken: "tok"}

func TestClient_SubscribeApp_SendsOverrideWhenConfigured(t *testing.T) {
	rec, srv := newSubscribeRecorder(t)
	client := whatsapp.NewWithBaseURL(testutil.NopLogger(), srv.URL)
	client.WebhookOverrideURL = "https://inbox.example.com/api/webhook"
	client.WebhookVerifyToken = "verify-me"

	require.NoError(t, client.SubscribeApp(t.Context(), subscribeAccount))

	require.Len(t, rec.requests, 1)
	got := rec.requests[0]
	assert.Equal(t, "/v26.0/waba-42/subscribed_apps", got.path)
	assert.Equal(t, "application/x-www-form-urlencoded", got.contentType)
	assert.Equal(t, "Bearer tok", got.auth)
	assert.Equal(t, "https://inbox.example.com/api/webhook", got.form.Get("override_callback_uri"))
	assert.Equal(t, "verify-me", got.form.Get("verify_token"))
}

func TestClient_SubscribeApp_NoOverrideByDefault(t *testing.T) {
	rec, srv := newSubscribeRecorder(t)
	client := whatsapp.NewWithBaseURL(testutil.NopLogger(), srv.URL)

	require.NoError(t, client.SubscribeApp(t.Context(), subscribeAccount))

	require.Len(t, rec.requests, 1)
	got := rec.requests[0]
	assert.Equal(t, "/v26.0/waba-42/subscribed_apps", got.path)
	assert.Empty(t, got.rawBody, "today's behaviour: no body, the app's default webhook is used")
	assert.NotContains(t, got.rawBody, "override_callback_uri")
	assert.NotContains(t, got.rawBody, "verify_token")
}

func TestClient_SubscribeApp_OverrideRejected_ReturnsErrorAndNeverFallsBack(t *testing.T) {
	rec, srv := newSubscribeRecorder(t)
	rec.status = http.StatusBadRequest
	rec.body = `{"error":{"message":"(#2200) Callback verification failed","code":2200}}`
	client := whatsapp.NewWithBaseURL(testutil.NopLogger(), srv.URL)
	client.WebhookOverrideURL = "https://inbox.example.com/api/webhook"
	client.WebhookVerifyToken = "verify-me"

	err := client.SubscribeApp(t.Context(), subscribeAccount)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "https://inbox.example.com/api/webhook")
	assert.Contains(t, err.Error(), "Callback verification failed")
	require.Len(t, rec.requests, 1, "no second attempt without the override")
	assert.NotEmpty(t, rec.requests[0].form.Get("override_callback_uri"))
}

func TestClient_SubscribeApp_OverrideWithoutVerifyToken_FailsBeforeCallingMeta(t *testing.T) {
	rec, srv := newSubscribeRecorder(t)
	client := whatsapp.NewWithBaseURL(testutil.NopLogger(), srv.URL)
	client.WebhookOverrideURL = "https://inbox.example.com/api/webhook"

	err := client.SubscribeApp(t.Context(), subscribeAccount)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "verify token")
	assert.Empty(t, rec.requests)
}
