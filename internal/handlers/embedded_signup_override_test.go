package handlers_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/pkg/whatsapp"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// overrideMeta is a fake Meta for the connect flow that records what the
// subscribed_apps call carried and can be told to reject it.
type overrideMeta struct {
	mu            sync.Mutex
	subscribeForm []url.Values
	rejectSub     bool
}

func (m *overrideMeta) server(t *testing.T, phoneID, wabaID string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.Contains(path, "/oauth/access_token"):
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "EAABtesttoken1234567890"})
		case strings.HasSuffix(path, "/"+wabaID+"/subscribed_apps"):
			raw, _ := io.ReadAll(r.Body)
			form, _ := url.ParseQuery(string(raw))
			m.mu.Lock()
			m.subscribeForm = append(m.subscribeForm, form)
			reject := m.rejectSub
			m.mu.Unlock()
			if reject {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"(#2200) Callback verification failed","code":2200}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]bool{"success": true})
		case strings.Contains(path, phoneID):
			if strings.HasSuffix(path, "/register") {
				_ = json.NewEncoder(w).Encode(map[string]bool{"success": true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"verified_name":        fmt.Sprintf("Client %d", time.Now().UnixNano()),
				"display_phone_number": "+1234567890",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A server that is not the Meta app's default webhook (webhook_override_url set):
// connecting a number points that number's webhooks here.
func TestApp_ExchangeToken_WebhookOverride_SentOnConnect(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	user := createAdminUser(t, app, org.ID)
	phoneID := fmt.Sprintf("5550001%d", time.Now().UnixNano()%1000000)
	wabaID := fmt.Sprintf("7770001%d", time.Now().UnixNano()%1000000)

	meta := &overrideMeta{}
	srv := meta.server(t, phoneID, wabaID)
	app.Config.WhatsApp.WebhookOverrideURL = "https://inbox.example.com/api/webhook"
	app.Config.WhatsApp.WebhookVerifyToken = "verify-me"
	client := whatsapp.NewWithBaseURL(app.Log, srv.URL)
	client.WebhookOverrideURL = app.Config.WhatsApp.WebhookOverrideURL
	client.WebhookVerifyToken = app.Config.WhatsApp.WebhookVerifyToken
	app.WhatsApp = client

	req := testutil.NewJSONRequest(t, map[string]interface{}{"code": "auth_code", "phone_id": phoneID, "waba_id": wabaID})
	testutil.SetAuthContext(req, org.ID, user.ID)
	require.NoError(t, app.ExchangeToken(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	require.Len(t, meta.subscribeForm, 1)
	assert.Equal(t, "https://inbox.example.com/api/webhook", meta.subscribeForm[0].Get("override_callback_uri"))
	assert.Equal(t, "verify-me", meta.subscribeForm[0].Get("verify_token"))

	var saved int64
	require.NoError(t, app.DB.Model(&models.WhatsAppAccount{}).Where("phone_id = ? AND organization_id = ?", phoneID, org.ID).Count(&saved).Error)
	assert.Equal(t, int64(1), saved)
}

// If Meta will not point the number at this server, the connect fails and says
// so: a saved account whose messages go elsewhere would look fine and be deaf.
func TestApp_ExchangeToken_WebhookOverride_RejectedFailsTheConnect(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	user := createAdminUser(t, app, org.ID)
	phoneID := fmt.Sprintf("5550002%d", time.Now().UnixNano()%1000000)
	wabaID := fmt.Sprintf("7770002%d", time.Now().UnixNano()%1000000)

	meta := &overrideMeta{rejectSub: true}
	srv := meta.server(t, phoneID, wabaID)
	app.Config.WhatsApp.WebhookOverrideURL = "https://inbox.example.com/api/webhook"
	app.Config.WhatsApp.WebhookVerifyToken = "verify-me"
	client := whatsapp.NewWithBaseURL(app.Log, srv.URL)
	client.WebhookOverrideURL = app.Config.WhatsApp.WebhookOverrideURL
	client.WebhookVerifyToken = app.Config.WhatsApp.WebhookVerifyToken
	app.WhatsApp = client

	req := testutil.NewJSONRequest(t, map[string]interface{}{"code": "auth_code", "phone_id": phoneID, "waba_id": wabaID})
	testutil.SetAuthContext(req, org.ID, user.ID)
	require.NoError(t, app.ExchangeToken(req))

	assert.Equal(t, fasthttp.StatusBadGateway, testutil.GetResponseStatusCode(req))
	body := string(testutil.GetResponseBody(req))
	assert.Contains(t, body, "did not accept this server as the number's webhook")
	assert.Contains(t, body, "Nothing was saved")
	require.Len(t, meta.subscribeForm, 1, "one attempt, with the override; never a fallback without it")
	assert.NotEmpty(t, meta.subscribeForm[0].Get("override_callback_uri"))

	var saved int64
	require.NoError(t, app.DB.Model(&models.WhatsAppAccount{}).Where("phone_id = ? AND organization_id = ?", phoneID, org.ID).Count(&saved).Error)
	assert.Equal(t, int64(0), saved, "no half-connected account is left behind")
}

// Without the setting (the Pi today): a failed subscribe still saves the
// account, as before, but the reply now carries a warning instead of nothing.
func TestApp_ExchangeToken_NoOverride_SubscribeFailureIsAWarning(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	user := createAdminUser(t, app, org.ID)
	phoneID := fmt.Sprintf("5550003%d", time.Now().UnixNano()%1000000)
	wabaID := fmt.Sprintf("7770003%d", time.Now().UnixNano()%1000000)

	meta := &overrideMeta{rejectSub: true}
	srv := meta.server(t, phoneID, wabaID)
	app.WhatsApp = whatsapp.NewWithBaseURL(app.Log, srv.URL)

	req := testutil.NewJSONRequest(t, map[string]interface{}{"code": "auth_code", "phone_id": phoneID, "waba_id": wabaID})
	testutil.SetAuthContext(req, org.ID, user.ID)
	require.NoError(t, app.ExchangeToken(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	var resp struct {
		Data map[string]interface{} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	assert.Contains(t, resp.Data["warning"], "Webhook subscription failed")
	require.NotEmpty(t, meta.subscribeForm)
	assert.Empty(t, meta.subscribeForm[0].Get("override_callback_uri"), "no override is sent when the setting is empty")

	var saved int64
	require.NoError(t, app.DB.Model(&models.WhatsAppAccount{}).Where("phone_id = ? AND organization_id = ?", phoneID, org.ID).Count(&saved).Error)
	assert.Equal(t, int64(1), saved)
}
