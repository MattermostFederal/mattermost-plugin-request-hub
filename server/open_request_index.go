package main

import (
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

// kvOpenRequestIndex holds the KV keys of every currently pending request.
// listRequestKeys reads this one blob instead of scanning the whole plugin
// store (histories, anchors, bot index, …). Rebuilt from a full scan when
// missing or unreadable; store/claim paths keep it updated best-effort.
const kvOpenRequestIndex = "open_requests_v1"

// openRequestIndexCASAttempts kept as an alias so existing tests that loop
// on contention still compile against the shared CAS budget.
const openRequestIndexCASAttempts = keyIndexCASAttempts

func (p *Plugin) openRequestKeyIndex() keyIndex {
	return keyIndex{p: p, store: kvOpenRequestIndex, label: "open-request"}
}

// listRequestKeys returns the KV key of every stored pending request.
// Prefers the open-request index; rebuilds from a full KV scan when needed.
func (p *Plugin) listRequestKeys() ([]string, error) {
	return p.openRequestKeyIndex().list(p.scanAllRequestKeys)
}

// scanAllRequestKeys pages the entire plugin KV store for pending request
// keys. Expensive — used only to rebuild the index. Also deletes staged bot
// profile icon/thumb keys whose bot_request_<id> record is gone.
func (p *Plugin) scanAllRequestKeys() ([]string, error) {
	const perPage = 200
	var keys []string
	var iconKeys []string
	for page := 0; ; page++ {
		batch, appErr := p.API.KVList(page, perPage)
		if appErr != nil {
			return nil, errors.Wrap(appErr, "failed to list stored requests")
		}
		for _, key := range batch {
			if _, ok := pendingKindForKey(key); ok {
				keys = append(keys, key)
				continue
			}
			if isStagedBotProfileImageKey(key) {
				iconKeys = append(iconKeys, key)
			}
		}
		if len(batch) < perPage {
			p.deleteOrphanBotProfileImageKeys(keys, iconKeys)
			return keys, nil
		}
	}
}

func isStagedBotProfileImageKey(key string) bool {
	return strings.HasPrefix(key, kvBotProfileImagePrefix) ||
		strings.HasPrefix(key, kvBotProfileThumbPrefix)
}

func (p *Plugin) deleteOrphanBotProfileImageKeys(requestKeys, iconKeys []string) {
	if len(iconKeys) == 0 {
		return
	}
	// Fast path: IDs seen as bot_request_* in this same scan are live.
	live := map[string]struct{}{}
	for _, key := range requestKeys {
		if id, ok := strings.CutPrefix(key, kvBotRequestPrefix); ok {
			live[id] = struct{}{}
		}
	}
	seen := map[string]struct{}{}
	for _, key := range iconKeys {
		var requestID string
		for _, prefix := range []string{kvBotProfileImagePrefix, kvBotProfileThumbPrefix} {
			if id, ok := strings.CutPrefix(key, prefix); ok {
				requestID = id
				break
			}
		}
		if requestID == "" || !model.IsValidId(requestID) {
			continue
		}
		if _, ok := live[requestID]; ok {
			continue
		}
		if _, done := seen[requestID]; done {
			continue
		}
		seen[requestID] = struct{}{}
		// Confirm with KVGet: paging can skip a live request key, and claimRecord
		// deletes bot_request_<id> before bot create may rewrite it.
		raw, getErr := p.API.KVGet(kvBotRequestPrefix + requestID)
		if getErr != nil {
			p.API.LogWarn("orphan bot icon sweep: request lookup failed",
				"request_id", requestID, "error", getErr.Error())
			continue
		}
		if raw != nil {
			continue
		}
		p.deleteBotProfileImage(requestID)
	}
}

func (p *Plugin) loadOpenRequestIndex() ([]string, bool) {
	return p.openRequestKeyIndex().load()
}

func (p *Plugin) persistOpenRequestIndexFromScan(prev []byte, scanned []string) error {
	return p.openRequestKeyIndex().persistFromScan(prev, scanned)
}

func (p *Plugin) trackOpenRequestKey(kvKey string) {
	p.openRequestKeyIndex().track(kvKey)
}

func (p *Plugin) untrackOpenRequestKey(kvKey string) {
	p.openRequestKeyIndex().untrack(kvKey)
}

// rebuildOpenRequestIndex rescans the store and replaces the index. Used on
// activate and the periodic reconciler so rolling HA upgrades and older
// writers still get into the approval queue. The scan also drops staged bot
// profile icons whose request record is gone.
func (p *Plugin) rebuildOpenRequestIndex() {
	p.openRequestKeyIndex().rebuild(p.scanAllRequestKeys)
}

// putPendingRequestKV stores a pending request record and tracks it in the
// open-request index.
func (p *Plugin) putPendingRequestKV(key string, data []byte) error {
	if appErr := p.API.KVSet(key, data); appErr != nil {
		return appErr
	}
	p.trackOpenRequestKey(key)
	return nil
}

// deletePendingRequestKV deletes a pending request record and drops it from
// the open-request index. Used for submit rollbacks before a claim. Untrack
// only after a successful delete so a failed KVDelete cannot hide a live
// request from the approval queue until the next index rebuild.
func (p *Plugin) deletePendingRequestKV(key string) {
	if appErr := p.API.KVDelete(key); appErr != nil {
		p.API.LogWarn("failed to delete pending request", "key", key, "error", appErr.Error())
		return
	}
	p.untrackOpenRequestKey(key)
}
