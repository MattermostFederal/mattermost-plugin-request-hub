package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const tokenPostRegistryKey = "token_post_registry"

type tokenPostEntry struct {
	PostID    string `json:"post_id"`
	ExpiresAt int64  `json:"expires_at"` // Unix timestamp
	// RequestID is the bot request the post delivered secrets for.
	RequestID string `json:"request_id,omitempty"`
}

// createBotToken creates a personal access token for botUserID through the
// plugin API, so it doesn't depend on the final approver's permissions (a
// system approver need not be a System Admin). The token lasts for the
// configured Bot token lifetime on servers that support token expiry. The
// token, with its value, is returned to the caller and never stored: the
// value exists only in the approval DM, which auto-deletes.
func (p *Plugin) createBotToken(botUserID, description string) (*model.UserAccessToken, error) {
	token, appErr := p.API.CreateUserAccessToken(&model.UserAccessToken{
		UserId:      botUserID,
		Description: description,
		ExpiresAt:   time.Now().AddDate(0, p.getConfiguration().TokenLifetimeMonths(), 0).UnixMilli(),
	})
	if appErr != nil {
		return nil, fmt.Errorf("create token: %w", appErr)
	}
	return token, nil
}

// addBotToChannel puts the new bot on the channel's team and in the
// channel: its home channel, or an incoming webhook's channel, which the
// hook's owner has to be able to read. A new bot starts on no team.
func (p *Plugin) addBotToChannel(botUserID, channelID string) error {
	channel, appErr := p.API.GetChannel(channelID)
	if appErr != nil {
		return fmt.Errorf("load channel: %s", appErr.Error())
	}
	if err := p.ensureTeamMember(channel.TeamId, botUserID); err != nil {
		return fmt.Errorf("add bot to team: %w", err)
	}
	if _, appErr := p.API.AddChannelMember(channel.Id, botUserID); appErr != nil {
		return fmt.Errorf("add bot to channel: %s", appErr.Error())
	}
	return nil
}

// createdBotWebhook is one webhook provisioned for a bot on final approval.
type createdBotWebhook struct {
	Spec        botWebhookSpec
	HookID      string // Mattermost webhook id
	IncomingURL string // public URL for incoming hooks only
}

// createIncomingWebhookForBot creates an incoming webhook for the bot using the
// approving admin's session token. The hook posts as the bot and only to its
// channel. Returns the full webhook URL on success.
// Legacy path: uses the request's first incoming webhook fields.
func (p *Plugin) createIncomingWebhookForBot(authToken, botUserID string, req *botRequest) (string, error) {
	spec := botWebhookSpec{
		Type:        webhookTypeIncoming,
		ChannelID:   req.IncomingWebhookChannelID,
		DisplayName: req.IncomingWebhookDisplayName,
	}
	return p.createIncomingWebhookFromSpec(authToken, botUserID, req.Username, spec)
}

func (p *Plugin) createIncomingWebhookFromSpec(authToken, botUserID, username string, spec botWebhookSpec) (string, error) {
	client := model.NewAPIv4Client(p.internalBaseURL())
	client.SetToken(authToken)

	name := strings.TrimSpace(spec.DisplayName)
	if name == "" {
		name = fmt.Sprintf("Incoming webhook for @%s", username)
	}
	desc := strings.TrimSpace(spec.Description)
	if desc == "" {
		desc = fmt.Sprintf("Incoming webhook for bot @%s", username)
	}
	postAs := strings.TrimSpace(spec.Username)
	if postAs == "" {
		postAs = username
	}

	channel, appErr := p.API.GetChannel(spec.ChannelID)
	if appErr != nil {
		return "", fmt.Errorf("load channel: %s", appErr.Error())
	}

	hook, _, err := client.CreateIncomingWebhook(context.Background(), &model.IncomingWebhook{
		ChannelId:     spec.ChannelID,
		TeamId:        channel.TeamId,
		UserId:        botUserID,
		ChannelLocked: true,
		DisplayName:   name,
		Description:   desc,
		Username:      postAs,
		IconURL:       p.botUserIconURL(botUserID),
	})
	if err != nil {
		return "", fmt.Errorf("create incoming webhook: %w", err)
	}
	// Use the public SiteURL for the hook URL — this is what the user will paste
	// into their service, so it must be the externally reachable address.
	return fmt.Sprintf("%s/hooks/%s", p.siteURL(), hook.Id), nil
}

// createOutgoingWebhookForBot creates an outgoing webhook owned by the bot using
// the approving admin's session token. Returns the hook's ID on success.
// Legacy path: uses the request's first outgoing webhook fields.
func (p *Plugin) createOutgoingWebhookForBot(authToken, botUserID string, req *botRequest) (string, error) {
	spec := botWebhookSpec{
		Type:        webhookTypeOutgoing,
		ChannelID:   req.OutgoingWebhookChannelID,
		DisplayName: req.OutgoingWebhookDisplayName,
		CallbackURL: req.OutgoingWebhookCallbackURL,
	}
	return p.createOutgoingWebhookFromSpec(authToken, botUserID, req.Username, spec)
}

func (p *Plugin) createOutgoingWebhookFromSpec(authToken, botUserID, username string, spec botWebhookSpec) (string, error) {
	client := model.NewAPIv4Client(p.internalBaseURL())
	client.SetToken(authToken)

	name := strings.TrimSpace(spec.DisplayName)
	if name == "" {
		name = fmt.Sprintf("Outgoing webhook for @%s", username)
	}
	desc := strings.TrimSpace(spec.Description)
	if desc == "" {
		desc = fmt.Sprintf("Outgoing webhook for bot @%s", username)
	}
	postAs := strings.TrimSpace(spec.Username)
	if postAs == "" {
		postAs = username
	}

	channel, appErr := p.API.GetChannel(spec.ChannelID)
	if appErr != nil {
		return "", fmt.Errorf("load channel: %s", appErr.Error())
	}

	hook, _, err := client.CreateOutgoingWebhook(context.Background(), &model.OutgoingWebhook{
		TeamId:       channel.TeamId,
		ChannelId:    spec.ChannelID,
		CreatorId:    botUserID,
		DisplayName:  name,
		Description:  desc,
		Username:     postAs,
		IconURL:      p.botUserIconURL(botUserID),
		CallbackURLs: []string{spec.CallbackURL},
		ContentType:  "application/json",
	})
	if err != nil {
		return "", fmt.Errorf("create outgoing webhook: %w", err)
	}
	return hook.Id, nil
}

// botUserIconURL is the Mattermost profile-image URL for a bot account. Used as
// the webhook IconURL so bot-attached hooks inherit the bot's avatar.
func (p *Plugin) botUserIconURL(botUserID string) string {
	base := strings.TrimRight(p.siteURL(), "/")
	botUserID = strings.TrimSpace(botUserID)
	if base == "" || botUserID == "" {
		return ""
	}
	return fmt.Sprintf("%s/api/v4/users/%s/image", base, botUserID)
}

// provisionBotWebhooks creates hooks in order. On the first failure it stops
// (keeps earlier successes). The caller parks a pending remainder for retry.
func (p *Plugin) provisionBotWebhooks(
	authToken, botUserID string,
	req *botRequest,
	recordHook func(exerciseWebhook) bool,
) (created []createdBotWebhook, stopErr error) {
	specs := effectiveBotWebhooks(req)
	for i, spec := range specs {
		label := webhookSpecLabel(spec)
		switch spec.Type {
		case webhookTypeIncoming:
			if joinErr := p.addBotToChannel(botUserID, spec.ChannelID); joinErr != nil {
				return created, fmt.Errorf("webhook %d (%s): %w", i+1, label, joinErr)
			}
			url, whErr := p.createIncomingWebhookFromSpec(authToken, botUserID, req.Username, spec)
			if whErr != nil {
				return created, fmt.Errorf("webhook %d (%s): %w", i+1, label, whErr)
			}
			hookID := hookIDFromPublicURL(url)
			if !recordHook(exerciseWebhook{ID: hookID, Type: webhookTypeIncoming}) {
				continue
			}
			created = append(created, createdBotWebhook{Spec: spec, HookID: hookID, IncomingURL: url})
		case webhookTypeOutgoing:
			hookID, outErr := p.createOutgoingWebhookFromSpec(authToken, botUserID, req.Username, spec)
			if outErr != nil {
				return created, fmt.Errorf("webhook %d (%s): %w", i+1, label, outErr)
			}
			if !recordHook(exerciseWebhook{ID: hookID, Type: webhookTypeOutgoing}) {
				continue
			}
			created = append(created, createdBotWebhook{Spec: spec, HookID: hookID})
		default:
			return created, fmt.Errorf("webhook %d: unknown type %q", i+1, spec.Type)
		}
	}
	return created, nil
}

func webhookSpecLabel(spec botWebhookSpec) string {
	name := strings.TrimSpace(spec.DisplayName)
	if name == "" {
		if spec.Type == webhookTypeOutgoing {
			name = "outgoing webhook"
		} else {
			name = "incoming webhook"
		}
	}
	return name
}

// botWebhookApprovalLine is one webhook row on a create/manage approval card:
// name, type, channel, plus callback / posts-as when set so approvers see
// destination and OverrideUsername before approving.
func (p *Plugin) botWebhookApprovalLine(n int, w botWebhookSpec) string {
	line := fmt.Sprintf("%d. **%s** (%s) → %s", n, escapeMarkdown(webhookSpecLabel(w)), w.Type, p.channelDisplayRef(w.ChannelID))
	if w.Type == webhookTypeOutgoing && w.CallbackURL != "" {
		callback := escapeMarkdown(w.CallbackURL)
		if checkSecureHTTPSURL("URL", w.CallbackURL, maxBotURLLen) == nil {
			callback = markdownHTTPSLink(w.CallbackURL)
		}
		line += "\nCallback: " + callback
	}
	if uname := strings.TrimSpace(w.Username); uname != "" {
		line += "\nPosts as: @" + escapeMarkdown(uname)
	}
	return line
}

// sendBotExtrasReply posts a thread reply with the token, webhook URLs, and any
// partial errors that came out of bot approval. It only posts if there is
// something to show — if all fields are empty it is a no-op.
// The approval confirmation itself is handled by notifyRequesterInThreadCard.
// If the reply contains a token it is scheduled for auto-deletion after 72 hours.
// Returns an error when a non-empty reply could not be posted (empty or failed DM).
func (p *Plugin) sendBotExtrasReply(req *botRequest, tokenValue string, tokenExpiresAt int64, created []createdBotWebhook, partialErrors []string) error {
	var lines []string

	if tokenValue != "" {
		lines = append(lines,
			"🔑 **Access Token**",
			fmt.Sprintf("`%s`", tokenValue),
			"⚠️ **Save this now.** This message auto-deletes in ~72 hours and the token cannot be retrieved again.",
		)
		if tokenExpiresAt > 0 {
			lines = append(lines, fmt.Sprintf("⏳ The token expires on **%s**. Ask for a new one before then.",
				time.UnixMilli(tokenExpiresAt).UTC().Format("January 2, 2006")+" (UTC)"))
		}
	}
	hasSecretURL := false
	listedHook := false
	for _, c := range created {
		name := escapeMarkdown(webhookSpecLabel(c.Spec))
		switch c.Spec.Type {
		case webhookTypeIncoming:
			if c.IncomingURL != "" {
				hasSecretURL = true
				listedHook = true
				chRef := p.channelDisplayRef(c.Spec.ChannelID)
				lines = append(lines, fmt.Sprintf("🔗 **Incoming webhook** *%s* → %s\nURL: `%s`", name, chRef, c.IncomingURL))
			}
		case webhookTypeOutgoing:
			listedHook = true
			chRef := p.channelDisplayRef(c.Spec.ChannelID)
			lines = append(lines, fmt.Sprintf("📤 **Outgoing webhook** *%s* → %s is now active.", name, chRef))
		}
	}
	if listedHook {
		lines = append(lines, fmt.Sprintf("Webhook owner: %s", p.botWebhookOwnerLabel(req)))
	}
	for _, e := range partialErrors {
		lines = append(lines, fmt.Sprintf("⚠️ %s", e))
	}

	if len(lines) == 0 {
		return nil
	}

	if strings.TrimSpace(req.DMChannelID) == "" {
		return fmt.Errorf("no DM channel to deliver bot extras")
	}

	post, appErr := p.API.CreatePost(&model.Post{
		UserId:    p.botUserID,
		ChannelId: req.DMChannelID,
		RootId:    req.DMRootPostID,
		Message:   strings.Join(lines, "\n"),
	})
	if appErr != nil {
		p.API.LogError("failed to send bot extras reply", "user_id", req.RequesterID, "error", appErr.Error())
		return fmt.Errorf("send bot extras reply: %s", appErr.Error())
	}

	// Incoming webhook URLs are Mattermost-generated credentials and get the
	// same 72-hour auto-delete treatment as access tokens.
	if tokenValue != "" || hasSecretURL {
		p.scheduleTokenPostDeletion(post.Id, req.ID)
	}
	return nil
}

// recordBotIndexWebhooks appends provisioned hook IDs onto the bot index so
// later disable/remove/retire can delete them.
func (p *Plugin) recordBotIndexWebhooks(botUserID string, created []createdBotWebhook) error {
	if len(created) == 0 {
		return nil
	}
	return p.mutateBotIndex(botUserID, func(e *botIndexEntry) error {
		if e == nil {
			return nil
		}
		for _, c := range created {
			id := strings.TrimSpace(c.HookID)
			if id == "" {
				continue
			}
			dup := false
			for _, existing := range e.Webhooks {
				if existing.ID == id {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			e.Webhooks = append(e.Webhooks, botIndexedWebhook{
				Type: c.Spec.Type, ID: id, ChannelID: c.Spec.ChannelID,
			})
			switch c.Spec.Type {
			case webhookTypeIncoming:
				e.HasIncomingWebhook = true
			case webhookTypeOutgoing:
				e.HasOutgoingWebhook = true
			}
		}
		return nil
	})
}

// deleteBotIndexedWebhooks deletes Mattermost hooks listed on the index.
// When channelFilter is non-nil, only hooks whose ChannelID is in the set are
// removed. Clears matching index rows and refreshes the Has* flags.
func (p *Plugin) deleteBotIndexedWebhooks(botUserID, adminUserID string, channelFilter map[string]struct{}) []string {
	index, err := p.loadBotIndex(botUserID)
	if err != nil || index == nil || len(index.Webhooks) == 0 {
		return nil
	}
	var kept []botIndexedWebhook
	var partial []string
	for _, w := range index.Webhooks {
		if channelFilter != nil {
			if _, ok := channelFilter[w.ChannelID]; !ok {
				kept = append(kept, w)
				continue
			}
		}
		if delErr := p.deleteWebhook(w.Type, w.ID, adminUserID); delErr != nil {
			// Incoming hook IDs are secret URL path segments, and Client4
			// transport errors embed the ID in /hooks/incoming/<id>. Redact it
			// so it never reaches cards, DMs, or audit. Channel display is
			// enough for operators.
			detail := delErr.Error()
			if w.Type == webhookTypeIncoming {
				detail = redactHookID(detail, w.ID)
			}
			partial = append(partial, fmt.Sprintf("could not delete %s webhook for %s: %s",
				w.Type, p.channelDisplayRef(w.ChannelID), detail))
			kept = append(kept, w)
			continue
		}
	}
	_ = p.mutateBotIndex(botUserID, func(e *botIndexEntry) error {
		if e == nil {
			return nil
		}
		e.Webhooks = kept
		e.HasIncomingWebhook = false
		e.HasOutgoingWebhook = false
		for _, w := range kept {
			switch w.Type {
			case webhookTypeIncoming:
				e.HasIncomingWebhook = true
			case webhookTypeOutgoing:
				e.HasOutgoingWebhook = true
			}
		}
		return nil
	})
	return partial
}

// ensureRequesterDM opens (or reuses) the plugin DM with the requester and
// stores it on req when missing.
func (p *Plugin) ensureRequesterDM(req *botRequest) {
	if req == nil || strings.TrimSpace(req.DMChannelID) != "" || strings.TrimSpace(req.RequesterID) == "" {
		return
	}
	dm, dmErr := p.API.GetDirectChannel(req.RequesterID, p.botUserID)
	if dmErr != nil || dm == nil {
		p.API.LogWarn("failed to open DM for bot extras delivery", "user_id", req.RequesterID, "error", errString(dmErr))
		return
	}
	req.DMChannelID = dm.Id
}

func errString(appErr *model.AppError) string {
	if appErr == nil {
		return ""
	}
	return appErr.Error()
}

// scheduleTokenPostDeletion persists the post to a KV registry and fires a
// best-effort in-process timer to delete it 72 hours from now. The registry
// survives plugin restarts — cleanupExpiredTokenPosts re-arms timers on
// OnActivate.
func (p *Plugin) scheduleTokenPostDeletion(postID, requestID string) {
	expiresAt := time.Now().Add(72 * time.Hour).Unix()
	entry := tokenPostEntry{PostID: postID, ExpiresAt: expiresAt, RequestID: requestID}

	for range 3 {
		raw, _ := p.API.KVGet(tokenPostRegistryKey)
		var entries []tokenPostEntry
		if raw != nil {
			_ = json.Unmarshal(raw, &entries)
		}
		entries = append(entries, entry)
		data, err := json.Marshal(entries)
		if err != nil {
			break
		}
		ok, appErr := p.API.KVCompareAndSet(tokenPostRegistryKey, raw, data)
		if appErr != nil {
			continue
		}
		if ok {
			break
		}
	}

	time.AfterFunc(72*time.Hour, func() {
		p.deleteTokenPost(entry, "failed to delete expired token post")
		p.removeTokenPostFromRegistry(postID)
	})
}

// cleanupExpiredTokenPosts deletes any token DM posts whose 72-hour window
// elapsed while the plugin was not running. Called from OnActivate.
func (p *Plugin) cleanupExpiredTokenPosts() {
	armed := map[string]bool{}
	for range 3 {
		raw, appErr := p.API.KVGet(tokenPostRegistryKey)
		if appErr != nil || raw == nil {
			return
		}
		var entries []tokenPostEntry
		if err := json.Unmarshal(raw, &entries); err != nil {
			return
		}

		now := time.Now().Unix()
		var remaining []tokenPostEntry
		for _, e := range entries {
			if e.ExpiresAt <= now {
				p.deleteTokenPost(e, "cleanup: failed to delete expired token post")
				continue
			}
			remaining = append(remaining, e)
			if armed[e.PostID] {
				continue
			}
			armed[e.PostID] = true
			delay := time.Duration(e.ExpiresAt-now) * time.Second
			entry := e
			time.AfterFunc(delay, func() {
				p.deleteTokenPost(entry, "failed to delete expired token post")
				p.removeTokenPostFromRegistry(entry.PostID)
			})
		}

		data, err := json.Marshal(remaining)
		if err != nil {
			return
		}
		ok, casErr := p.API.KVCompareAndSet(tokenPostRegistryKey, raw, data)
		if casErr != nil {
			continue
		}
		if ok {
			return
		}
	}
}

func (p *Plugin) removeTokenPostFromRegistry(postID string) {
	for range 3 {
		raw, _ := p.API.KVGet(tokenPostRegistryKey)
		var entries []tokenPostEntry
		if raw != nil {
			_ = json.Unmarshal(raw, &entries)
		}
		filtered := make([]tokenPostEntry, 0, len(entries))
		for _, e := range entries {
			if e.PostID != postID {
				filtered = append(filtered, e)
			}
		}
		data, err := json.Marshal(filtered)
		if err != nil {
			return
		}
		ok, appErr := p.API.KVCompareAndSet(tokenPostRegistryKey, raw, data)
		if appErr != nil {
			continue
		}
		if ok {
			return
		}
	}
}

// deleteTokenPost deletes a post that carried a token or webhook URL once
// its 72 hours are up, recording it. failMsg is the warning when the
// delete fails.
func (p *Plugin) deleteTokenPost(e tokenPostEntry, failMsg string) {
	if delErr := p.API.DeletePost(e.PostID); delErr != nil {
		p.API.LogWarn(failMsg, "post_id", e.PostID, "error", delErr.Error())
		return
	}
	p.recordEvent(auditEntry{
		Event: eventTokenPostDeleted, Kind: pendingKindBot, RequestID: e.RequestID,
		Note:   "Deleted the message that delivered a bot access token or webhook URL, 72 hours after it was sent",
		Detail: map[string]any{"post_id": e.PostID},
	})
}
