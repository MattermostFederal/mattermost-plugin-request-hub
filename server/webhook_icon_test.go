package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const testIconID = "iconidiconidiconidiconid12"

func TestWebhookIconURL(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	stubSiteURL(api, "https://chat.example.com")

	require.Equal(t, "https://chat.example.com/plugins/"+manifest.Id+routeWebhookIcon+"/"+testIconID, p.webhookIconURL(testIconID))
	require.Empty(t, p.webhookIconURL(""))
}

func TestHandleWebhookIcon_ServesStoredPNG(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	pngBytes := testPNGBytes(t)
	api.On("KVGet", webhookPublicIconKVKey(testIconID)).Return(pngBytes, nil)

	r := httptest.NewRequest(http.MethodGet, routeWebhookIcon+"/"+testIconID, nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "image/png", w.Header().Get("Content-Type"))
	require.Equal(t, pngBytes, w.Body.Bytes())
}

func TestHandleWebhookIcon_MissingIsNotFound(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	api.On("KVGet", webhookPublicIconKVKey(testIconID)).Return(nil, nil)

	r := httptest.NewRequest(http.MethodGet, routeWebhookIcon+"/"+testIconID, nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)

	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestHandleWebhookIcon_MalformedIDIsNotFoundWithoutLookup(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	r := httptest.NewRequest(http.MethodGet, routeWebhookIcon+"/not-an-id", nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)

	require.Equal(t, http.StatusNotFound, w.Code)
	api.AssertNotCalled(t, "KVGet", mock.Anything)
}

// An incoming hook's id is its secret. Even when an icon is staged for the
// request that made it, the icon route can't be reached with the hook id or
// the request id.
func TestHandleWebhookIcon_RejectsHookAndRequestIDs(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	pngBytes := testPNGBytes(t)
	hookID, requestID := model.NewId(), model.NewId()
	api.On("KVGet", webhookPublicIconKVKey(hookID)).Return(nil, nil)
	api.On("KVGet", webhookPublicIconKVKey(requestID)).Return(nil, nil)
	api.On("KVGet", webhookIconKVKey(requestID)).Return(pngBytes, nil).Maybe()
	api.On("KVGet", webhookIconKVKey(hookID)).Return(pngBytes, nil).Maybe()

	for _, id := range []string{hookID, requestID} {
		r := httptest.NewRequest(http.MethodGet, routeWebhookIcon+"/"+id, nil)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		require.Equal(t, http.StatusNotFound, w.Code)
	}
	api.AssertNotCalled(t, "KVGet", webhookIconKVKey(requestID))
	api.AssertNotCalled(t, "KVGet", webhookIconKVKey(hookID))
}

func TestPublishWebhookIcon(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	pngBytes := testPNGBytes(t)

	api.On("KVGet", webhookIconKVKey("req1")).Return(pngBytes, nil)
	api.On("KVSet", mock.MatchedBy(func(key string) bool {
		return strings.HasPrefix(key, kvWebhookIconPublicPrefix)
	}), pngBytes).Return(nil)
	api.On("KVDelete", webhookIconKVKey("req1")).Return(nil)

	iconID, err := p.publishWebhookIcon("req1")

	require.NoError(t, err)
	require.True(t, model.IsValidId(iconID))
	require.NotEqual(t, "req1", iconID)
}

func TestPublishWebhookIcon_NothingStaged(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	api.On("KVGet", webhookIconKVKey("req1")).Return(nil, nil)

	iconID, err := p.publishWebhookIcon("req1")

	require.NoError(t, err)
	require.Empty(t, iconID)
}

func TestCreateWebhookForRequest_IncomingIconURLIsNotTheSecretHookID(t *testing.T) {
	capture := &hookCapture{}
	ts := capture.server(t)
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	stubSiteURL(api, ts.URL)
	stubApproverSession(api)

	pngBytes := testPNGBytes(t)
	var publishedKey string
	api.On("KVGet", webhookIconKVKey("req-icon")).Return(pngBytes, nil)
	api.On("KVSet", mock.MatchedBy(func(key string) bool {
		return strings.HasPrefix(key, kvWebhookIconPublicPrefix)
	}), pngBytes).Run(func(args mock.Arguments) { publishedKey = args.String(0) }).Return(nil)
	api.On("KVDelete", webhookIconKVKey("req-icon")).Return(nil)

	_, hookID, err := p.createWebhookForRequest(&webhookRequest{
		ID: "req-icon", RequesterID: "u_req", WebhookType: webhookTypeIncoming,
		ChannelID: "ch1", TeamID: "team1", DisplayName: "Alerts", Username: "poster", HasIcon: true,
	}, "admin1")

	require.NoError(t, err)
	require.Equal(t, "in-hook-id", hookID)
	require.NotNil(t, capture.incoming)
	require.True(t, capture.incoming.ChannelLocked)
	require.Equal(t, "poster", capture.incoming.Username)
	require.NotNil(t, capture.incomingUpdate)
	iconID := strings.TrimPrefix(publishedKey, kvWebhookIconPublicPrefix)
	require.Contains(t, capture.incomingUpdate.IconURL, routeWebhookIcon+"/"+iconID)
	require.NotContains(t, capture.incomingUpdate.IconURL, hookID)
	api.AssertNotCalled(t, "KVSet", webhookIconKVKey(hookID), mock.Anything)
}
