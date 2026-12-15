package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/require"
)

func TestWebhookIconURL(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	stubSiteURL(api, "https://chat.example.com")

	require.Equal(t, "https://chat.example.com/plugins/"+manifest.Id+routeWebhookIcon+"/hook1", p.webhookIconURL("hook1"))
	require.Empty(t, p.webhookIconURL(""))
}

func TestHandleWebhookIcon_ServesStoredPNG(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	pngBytes := testPNGBytes(t)
	api.On("KVGet", webhookIconKVKey("hook1")).Return(pngBytes, nil)

	r := httptest.NewRequest(http.MethodGet, routeWebhookIcon+"/hook1", nil)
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
	api.On("KVGet", webhookIconKVKey("gone")).Return(nil, nil)

	r := httptest.NewRequest(http.MethodGet, routeWebhookIcon+"/gone", nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)

	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestMoveWebhookIcon(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	pngBytes := testPNGBytes(t)

	api.On("KVGet", webhookIconKVKey("req1")).Return(pngBytes, nil)
	api.On("KVSet", webhookIconKVKey("hook1"), pngBytes).Return(nil)
	api.On("KVDelete", webhookIconKVKey("req1")).Return(nil)

	require.NoError(t, p.moveWebhookIcon("req1", "hook1"))
}

func TestCreateWebhookForRequest_IncomingMovesIconAndSetsURL(t *testing.T) {
	capture := &hookCapture{}
	ts := capture.server(t)
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	stubSiteURL(api, ts.URL)
	stubApproverSession(api)

	pngBytes := testPNGBytes(t)
	api.On("KVGet", webhookIconKVKey("req-icon")).Return(pngBytes, nil)
	api.On("KVSet", webhookIconKVKey("in-hook-id"), pngBytes).Return(nil)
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
	require.Contains(t, capture.incomingUpdate.IconURL, routeWebhookIcon+"/in-hook-id")
}
