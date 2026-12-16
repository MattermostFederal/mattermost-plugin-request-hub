package main

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	// kvWebhookIconPrefix stages an optional icon under the webhook request id
	// until approval.
	kvWebhookIconPrefix = "webhook_icon_"
	// kvWebhookIconPublicPrefix holds the icon served by routeWebhookIcon. It is
	// keyed by a random opaque id, never a hook id: an incoming hook's id is
	// the secret in /hooks/<id> and the icon URL is readable by anyone who can
	// see the hook.
	kvWebhookIconPublicPrefix = "webhook_icon_pub_"
	routeWebhookIcon          = "/api/v1/webhook_icon"
)

func webhookIconKVKey(id string) string {
	return kvWebhookIconPrefix + id
}

func webhookPublicIconKVKey(iconID string) string {
	return kvWebhookIconPublicPrefix + iconID
}

func (p *Plugin) storeWebhookIcon(id string, data []byte) error {
	if id == "" || len(data) == 0 {
		return nil
	}
	if appErr := p.API.KVSet(webhookIconKVKey(id), data); appErr != nil {
		return errors.Errorf("store webhook icon: %s", appErr.Error())
	}
	return nil
}

func (p *Plugin) loadWebhookIcon(id string) ([]byte, error) {
	if id == "" {
		return nil, nil
	}
	data, appErr := p.API.KVGet(webhookIconKVKey(id))
	if appErr != nil {
		return nil, errors.Errorf("load webhook icon: %s", appErr.Error())
	}
	return data, nil
}

func (p *Plugin) deleteWebhookIcon(id string) {
	if id == "" {
		return
	}
	if appErr := p.API.KVDelete(webhookIconKVKey(id)); appErr != nil {
		p.API.LogWarn("failed to delete webhook icon", "id", id, "error", appErr.Error())
	}
}

// publishWebhookIcon moves the icon staged for requestID under a new random
// id and returns that id, or "" when nothing was staged.
func (p *Plugin) publishWebhookIcon(requestID string) (string, error) {
	data, err := p.loadWebhookIcon(requestID)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", nil
	}
	iconID := model.NewId()
	if appErr := p.API.KVSet(webhookPublicIconKVKey(iconID), data); appErr != nil {
		return "", errors.Errorf("store webhook icon: %s", appErr.Error())
	}
	p.deleteWebhookIcon(requestID)
	return iconID, nil
}

// publishedWebhookIconURL publishes the icon staged for requestID and returns
// its public URL, or "" when there is no icon or it could not be published.
func (p *Plugin) publishedWebhookIconURL(requestID string) string {
	iconID, err := p.publishWebhookIcon(requestID)
	if err != nil {
		p.API.LogWarn("failed to publish webhook icon", "request_id", requestID, "error", err.Error())
		return ""
	}
	return p.webhookIconURL(iconID)
}

func (p *Plugin) webhookIconURL(iconID string) string {
	base := strings.TrimRight(p.siteURL(), "/")
	iconID = strings.TrimSpace(iconID)
	if base == "" || iconID == "" {
		return ""
	}
	return fmt.Sprintf("%s/plugins/%s%s/%s", base, manifest.Id, routeWebhookIcon, iconID)
}

// handleWebhookIcon serves a stored webhook icon (public URL used as IconURL).
func (p *Plugin) handleWebhookIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, routeWebhookIcon+"/")
	id = strings.Trim(id, "/")
	if !model.IsValidId(id) {
		http.NotFound(w, r)
		return
	}
	data, appErr := p.API.KVGet(webhookPublicIconKVKey(id))
	if appErr != nil || len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	ctype := "application/octet-stream"
	if sniffed, ok := sniffBotProfileImage(data); ok {
		ctype = string(sniffed)
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	// #nosec G705 -- binary image response; Content-Type is sniffed/fixed above
	_, _ = w.Write(data)
}
