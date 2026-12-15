package main

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/pkg/errors"
)

const (
	// kvWebhookIconPrefix stores optional icons for standalone webhook requests
	// until approval, then for the created hook id after fulfill.
	kvWebhookIconPrefix = "webhook_icon_"
	routeWebhookIcon    = "/api/v1/webhook_icon"
)

func webhookIconKVKey(id string) string {
	return kvWebhookIconPrefix + id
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

// moveWebhookIcon copies a staged request icon onto the created hook id and
// drops the request key.
func (p *Plugin) moveWebhookIcon(fromRequestID, toHookID string) error {
	data, err := p.loadWebhookIcon(fromRequestID)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	if err := p.storeWebhookIcon(toHookID, data); err != nil {
		return err
	}
	p.deleteWebhookIcon(fromRequestID)
	return nil
}

func (p *Plugin) webhookIconURL(hookID string) string {
	base := strings.TrimRight(p.siteURL(), "/")
	hookID = strings.TrimSpace(hookID)
	if base == "" || hookID == "" {
		return ""
	}
	return fmt.Sprintf("%s/plugins/%s%s/%s", base, manifest.Id, routeWebhookIcon, hookID)
}

// handleWebhookIcon serves a stored webhook icon (public URL used as IconURL).
func (p *Plugin) handleWebhookIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, routeWebhookIcon+"/")
	id = strings.Trim(id, "/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	data, err := p.loadWebhookIcon(id)
	if err != nil || len(data) == 0 {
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
