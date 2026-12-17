package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	// kvDMRootPrefix namespaces the reverse-lookup from a DM root post ID to a
	// threadAnchor JSON blob. Stored as dm_root_{postID} → JSON.
	kvDMRootPrefix = "dm_root_"

	// kvApprovalPostPrefix namespaces the reverse-lookup from an approval post ID
	// to a threadAnchor JSON blob. Stored as approval_post_{postID} → JSON.
	kvApprovalPostPrefix = "approval_post_"

	// kvRelayMirrorPrefix maps a human ticket-thread post ID to the bot mirror
	// post created on the other side. Stored as relay_mirror_{sourcePostID} →
	// mirrorPostID. Used by MessageHasBeenUpdated so edits (typo fixes, etc.)
	// update the already-relayed copy. Posts relayed before this key existed
	// have no mapping and cannot sync edits. Keys expire after
	// relayMirrorTTLSeconds so abandoned mirrors do not grow KV forever.
	kvRelayMirrorPrefix = "relay_mirror_"

	// relayMirrorTTLSeconds is how long a source→mirror mapping is kept.
	// Longer than the default request expiry so follow-up edits still sync
	// after approval; 90 days balances that against unbounded KV growth.
	relayMirrorTTLSeconds = 90 * 24 * 60 * 60

	// colorPending is the sidebar color for the initial "ticket submitted" DM card.
	// colorApproved and colorDenied are used when the root DM card is updated on outcome.
	// colorExpired marks requests closed unreviewed after the expiry period.
	colorPending   = "#E8A838"
	colorWithdrawn = "#6C757D"
	colorApproved  = "#2DB887"
	colorDenied    = "#D9534F"
	colorExpired   = "#8B8F97"
)

// threadAnchor holds all four post IDs needed to relay messages between a
// requester's DM thread and the admin's approval thread. Stored as JSON in two
// KV entries (keyed by approvalPostID and dmRootPostID) so the relay works
// without loading the full request record. KV entries are never deleted —
// threads remain active after approval or denial for follow-up conversation.
type threadAnchor struct {
	ApprovalPostID    string `json:"ap"`
	ApprovalChannelID string `json:"ac"`
	DMRootPostID      string `json:"dp"`
	DMChannelID       string `json:"dc"`
	// Kind is the request type constant (channel, bot, …). Empty on legacy
	// anchors written before this field existed.
	Kind string `json:"k,omitempty"`
	// ScopeID is the channel ID for channel-admin tickets so Team Admins of
	// that channel's team can relay. Unused for other kinds.
	ScopeID string `json:"s,omitempty"`
	// RequestID is the request the thread belongs to, so relayed messages
	// are audited against it. Empty on anchors written before auditing.
	RequestID string `json:"r,omitempty"`
}

// storeTicketLookups writes the two reverse-lookup KV entries that let
// MessageHasBeenPosted route replies between the requester's DM thread and the
// admin's approval thread. Best-effort — failures are logged but don't block
// ticket creation.
func (p *Plugin) storeTicketLookups(anchor threadAnchor) {
	data, err := json.Marshal(anchor)
	if err != nil {
		p.API.LogWarn("failed to marshal thread anchor", "error", err.Error())
		return
	}
	if anchor.ApprovalPostID != "" {
		if appErr := p.API.KVSet(kvApprovalPostPrefix+anchor.ApprovalPostID, data); appErr != nil {
			p.API.LogWarn("failed to store approval-post lookup", "post_id", anchor.ApprovalPostID, "error", appErr.Error())
		}
	}
	if anchor.DMRootPostID != "" {
		if appErr := p.API.KVSet(kvDMRootPrefix+anchor.DMRootPostID, data); appErr != nil {
			p.API.LogWarn("failed to store DM-root lookup", "post_id", anchor.DMRootPostID, "error", appErr.Error())
		}
	}
}

// MessageHasBeenPosted intercepts every new post and:
//   - Forwards DM thread replies from requesters to their ticket's approval thread.
//   - Forwards approval thread replies from reviewers to the requester's DM thread.
//   - Prompts users who DM the bot outside of any ticket thread.
//
// Hot path: almost every post on the server hits this hook. Approval-anchor
// KV is checked first (ticket replies in approval channels). For other thread
// replies, GetChannel (server-cached) gates the DM-root KV so busy non-DM
// channels do not pay a second uncached KVGet on every message.
func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	// Never react to our own posts — would create an infinite forwarding loop.
	if post.UserId == p.botUserID {
		return
	}

	if post.RootId != "" {
		raw, appErr := p.API.KVGet(kvApprovalPostPrefix + post.RootId)
		if appErr == nil && raw != nil {
			p.forwardThreadReplyToRequesterDM(post, raw)
			return
		}
		// Approval miss: only DMs can be requester ticket threads.
		channel, chErr := p.API.GetChannel(post.ChannelId)
		if chErr != nil || channel == nil || channel.Type != model.ChannelTypeDirect {
			return
		}
		if raw, dmErr := p.API.KVGet(kvDMRootPrefix + post.RootId); dmErr == nil && raw != nil {
			p.forwardDMReplyToTicketThread(post, raw)
			return
		}
		return
	}

	// Root-level posts: only DMs with the bot get a help nudge.
	channel, appErr := p.API.GetChannel(post.ChannelId)
	if appErr != nil {
		return
	}
	if channel.Type == model.ChannelTypeDirect {
		p.handleIncomingDMPost(post)
	}
}

// MessageHasBeenUpdated syncs edits of previously relayed ticket-thread
// replies onto their bot mirror. Only human posts with a stored relay_mirror_
// mapping are updated; bot posts (including our own mirror UpdatePost) are
// ignored to avoid loops. Posts relayed before the mapping existed are a no-op.
func (p *Plugin) MessageHasBeenUpdated(_ *plugin.Context, post, oldPost *model.Post) {
	if post == nil || post.UserId == p.botUserID || post.Id == "" || post.RootId == "" {
		return
	}
	if oldPost != nil && oldPost.Message == post.Message {
		return
	}

	mirrorID := p.relayMirrorID(post.Id)
	if mirrorID == "" {
		return
	}

	rawApproval, appErr := p.API.KVGet(kvApprovalPostPrefix + post.RootId)
	if appErr == nil && rawApproval != nil {
		p.syncEditedApprovalReplyToDM(post, rawApproval, mirrorID)
		return
	}

	channel, chErr := p.API.GetChannel(post.ChannelId)
	if chErr != nil || channel == nil || channel.Type != model.ChannelTypeDirect {
		return
	}
	rawDM, dmErr := p.API.KVGet(kvDMRootPrefix + post.RootId)
	if dmErr != nil || rawDM == nil {
		return
	}
	p.syncEditedDMReplyToApproval(post, rawDM, mirrorID)
}

// handleIncomingDMPost handles a post that arrived in a DM channel.
//   - Ignores DMs that don't involve the bot.
//   - Root-level DMs (not a reply to any ticket thread) → help nudge.
//   - Thread replies to a known ticket DM thread → forwarded to the approval thread.
func (p *Plugin) handleIncomingDMPost(post *model.Post) {
	// Only act on DMs where our bot is a member.
	if _, appErr := p.API.GetChannelMember(post.ChannelId, p.botUserID); appErr != nil {
		return
	}

	// Root-level DM (not a reply to a ticket thread) → helpful nudge.
	if post.RootId == "" {
		_, _ = p.API.CreatePost(&model.Post{
			UserId:    p.botUserID,
			ChannelId: post.ChannelId,
			Message:   "Please reply to a specific ticket thread above to add information to that request.",
		})
		return
	}

	// Check whether this is a reply inside a known ticket DM thread.
	rawAnchor, appErr := p.API.KVGet(kvDMRootPrefix + post.RootId)
	if appErr != nil || rawAnchor == nil {
		return
	}

	p.forwardDMReplyToTicketThread(post, rawAnchor)
}

// forwardDMReplyToTicketThread posts the requester's DM reply as a bot message
// in the approval thread, attributed to the requester by name.
func (p *Plugin) forwardDMReplyToTicketThread(post *model.Post, rawAnchor []byte) {
	var anchor threadAnchor
	if err := json.Unmarshal(rawAnchor, &anchor); err != nil || anchor.ApprovalPostID == "" {
		return
	}
	if anchor.DMChannelID != "" && post.ChannelId != anchor.DMChannelID {
		return
	}

	poster, appErr := p.API.GetUser(post.UserId)
	if appErr != nil {
		return
	}

	created, relayErr := p.API.CreatePost(&model.Post{
		UserId:    p.botUserID,
		ChannelId: anchor.ApprovalChannelID,
		RootId:    anchor.ApprovalPostID,
		Message:   requesterRelayMessage(poster.Username, post.Message),
	})
	if relayErr == nil && created != nil {
		p.storeRelayMirror(post.Id, created.Id)
	}
	p.auditRelay(anchor, post, poster, "requester_to_approvers", relayErr, "", false)
}

// syncEditedDMReplyToApproval updates the approval-thread mirror when the
// requester edits their DM reply.
func (p *Plugin) syncEditedDMReplyToApproval(post *model.Post, rawAnchor []byte, mirrorID string) {
	var anchor threadAnchor
	if err := json.Unmarshal(rawAnchor, &anchor); err != nil || anchor.ApprovalPostID == "" {
		return
	}
	if anchor.DMChannelID != "" && post.ChannelId != anchor.DMChannelID {
		return
	}

	poster, appErr := p.API.GetUser(post.UserId)
	if appErr != nil {
		return
	}
	p.updateRelayMirror(mirrorID, requesterRelayMessage(poster.Username, post.Message), anchor, post, poster, "requester_to_approvers")
}

// quotedText renders a requester's message as typed, as a blockquote, so it
// reads as their words and not as the plugin's own status lines.
func quotedText(msg string) string {
	return "> " + strings.ReplaceAll(escapeMarkdown(msg), "\n", "\n> ")
}

func requesterRelayMessage(username, message string) string {
	return fmt.Sprintf("**Reply from @%s:**\n%s", username, quotedText(message))
}

func approverRelayMessage(username, message string) string {
	return fmt.Sprintf("**Message from @%s:** %s", username, message)
}

// forwardThreadReplyToRequesterDM posts the reviewer's approval thread reply
// as a bot message in the requester's DM ticket thread. Only eligible
// approvers/reviewers for that ticket kind are relayed — other posts in the
// approval channel stay local so non-approvers cannot impersonate reviewers.
func (p *Plugin) forwardThreadReplyToRequesterDM(post *model.Post, rawAnchor []byte) {
	var anchor threadAnchor
	if err := json.Unmarshal(rawAnchor, &anchor); err != nil || anchor.DMRootPostID == "" {
		return
	}
	if anchor.ApprovalChannelID != "" && post.ChannelId != anchor.ApprovalChannelID {
		return
	}

	poster, appErr := p.API.GetUser(post.UserId)
	if appErr != nil {
		return
	}
	if !p.canRelayApprovalThreadReply(poster, anchor) {
		p.auditRelay(anchor, post, poster, "approvers_to_requester", nil, "the poster isn't an approver of this request, so it stayed in the approval thread", false)
		return
	}

	created, relayErr := p.API.CreatePost(&model.Post{
		UserId:    p.botUserID,
		ChannelId: anchor.DMChannelID,
		RootId:    anchor.DMRootPostID,
		Message:   approverRelayMessage(poster.Username, post.Message),
	})
	if relayErr == nil && created != nil {
		p.storeRelayMirror(post.Id, created.Id)
	}
	p.auditRelay(anchor, post, poster, "approvers_to_requester", relayErr, "", false)
}

// syncEditedApprovalReplyToDM updates the requester DM mirror when a reviewer
// edits their approval-thread reply. Re-checks relay authz so a demoted
// reviewer cannot keep pushing edits into the DM.
func (p *Plugin) syncEditedApprovalReplyToDM(post *model.Post, rawAnchor []byte, mirrorID string) {
	var anchor threadAnchor
	if err := json.Unmarshal(rawAnchor, &anchor); err != nil || anchor.DMRootPostID == "" {
		return
	}
	if anchor.ApprovalChannelID != "" && post.ChannelId != anchor.ApprovalChannelID {
		return
	}

	poster, appErr := p.API.GetUser(post.UserId)
	if appErr != nil {
		return
	}
	if !p.canRelayApprovalThreadReply(poster, anchor) {
		p.auditRelay(anchor, post, poster, "approvers_to_requester", nil, "the poster isn't an approver of this request, so the edit stayed in the approval thread", true)
		return
	}
	p.updateRelayMirror(mirrorID, approverRelayMessage(poster.Username, post.Message), anchor, post, poster, "approvers_to_requester")
}

// storeRelayMirror records sourcePostID → mirrorPostID so later edits of the
// human post can UpdatePost the bot copy. Best-effort.
func (p *Plugin) storeRelayMirror(sourcePostID, mirrorPostID string) {
	if sourcePostID == "" || mirrorPostID == "" {
		return
	}
	opts := model.PluginKVSetOptions{ExpireInSeconds: relayMirrorTTLSeconds}
	if _, appErr := p.API.KVSetWithOptions(kvRelayMirrorPrefix+sourcePostID, []byte(mirrorPostID), opts); appErr != nil {
		p.API.LogWarn("failed to store relay mirror lookup", "post_id", sourcePostID, "mirror_post_id", mirrorPostID, "error", appErr.Error())
	}
}

func (p *Plugin) relayMirrorID(sourcePostID string) string {
	if sourcePostID == "" {
		return ""
	}
	raw, appErr := p.API.KVGet(kvRelayMirrorPrefix + sourcePostID)
	if appErr != nil || len(raw) == 0 {
		return ""
	}
	return string(raw)
}

// updateRelayMirror fetches the bot mirror and rewrites its message. Audits
// success or failure the same way as a fresh relay.
func (p *Plugin) updateRelayMirror(mirrorID, message string, anchor threadAnchor, post *model.Post, poster *model.User, direction string) {
	mirror, appErr := p.API.GetPost(mirrorID)
	if appErr != nil || mirror == nil {
		reason := "the mirrored post could not be loaded"
		if appErr != nil {
			reason = "the mirrored post could not be loaded: " + appErr.Error()
		}
		p.auditRelay(anchor, post, poster, direction, nil, reason, true)
		return
	}
	// Defense in depth: only rewrite posts the plugin bot authored. A stale or
	// tampered mirror mapping must not UpdatePost another user's message.
	if mirror.UserId != p.botUserID {
		p.API.LogWarn("channel-requests: refusing to update relay mirror owned by another user",
			"mirror_id", mirrorID, "mirror_user_id", mirror.UserId, "bot_user_id", p.botUserID,
			"direction", direction)
		p.auditRelay(anchor, post, poster, direction, nil, "the mirrored post is not owned by the plugin bot", true)
		return
	}
	mirror.Message = message
	_, updateErr := p.API.UpdatePost(mirror)
	p.auditRelay(anchor, post, poster, direction, updateErr, "", true)
}

// auditRelay records a ticket thread message with its full text: relayed
// in direction, or dropped because relayErr is set or for dropped's reason.
// edited is true when this is syncing an UpdatePost of an existing mirror.
func (p *Plugin) auditRelay(anchor threadAnchor, post *model.Post, poster *model.User, direction string, relayErr *model.AppError, dropped string, edited bool) {
	kind := anchor.Kind
	if kind == requestTypeChannelAdmin {
		kind = pendingKindAdmin
	}
	if relayErr != nil {
		dropped = "it could not be relayed: " + relayErr.Error()
	}
	e := auditEntry{
		Event:        eventMessageRelayed,
		Kind:         kind,
		RequestID:    anchor.RequestID,
		ActorID:      poster.Id,
		ActorName:    poster.Username,
		ThreadPostID: anchor.ApprovalPostID,
		Detail: map[string]any{
			"direction": direction,
			"post_id":   post.Id,
			"thread_id": post.RootId,
			"message":   post.Message,
		},
		// The text is kept once, in Detail; the card quotes it.
		Note: fmt.Sprintf("@%s wrote in %s ticket thread", poster.Username, aKind(kind)),
	}
	if edited {
		e.Detail["edited"] = true
		e.Note = fmt.Sprintf("@%s edited a message in %s ticket thread", poster.Username, aKind(kind))
	}
	if dropped != "" {
		e.Event = eventMessageDropped
		e.Detail["reason"] = dropped
		if edited {
			e.Note = fmt.Sprintf("An edit from @%s in %s ticket thread was not relayed (%s)", poster.Username, aKind(kind), dropped)
		} else {
			e.Note = fmt.Sprintf("A message from @%s in %s ticket thread was not relayed (%s)", poster.Username, aKind(kind), dropped)
		}
	}
	e.CardText = e.Note + ":\n" + quotedText(post.Message)
	p.recordEvent(e)
}

// canRelayApprovalThreadReply mirrors Approve-button authz for the ticket kind
// stored on the anchor. Legacy anchors without Kind fall back to any reviewer
// pool (channel approvers, System Admin, or two-step attribute holders).
func (p *Plugin) canRelayApprovalThreadReply(user *model.User, anchor threadAnchor) bool {
	if user == nil {
		return false
	}
	switch anchor.Kind {
	case requestTypeChannel:
		// ScopeID holds the team the channel will be created in (per-team cards).
		if anchor.ScopeID != "" {
			return p.canApproveChannelRequest(user, anchor.ScopeID)
		}
		return p.canApprove(user)
	case requestTypeChannelAdmin:
		return p.canApproveAdminRequest(user, anchor.ScopeID)
	case requestTypeTeam, requestTypeTeamAdmin, requestTypeTeamMember, requestTypeTeamGuest, requestTypeBugReport:
		return user.IsSystemAdmin()
	case requestTypeUserGroup, requestTypeUserGroupManage:
		return p.canApprove(user)
	case requestTypeBot, requestTypeBotManage, requestTypeWebhook, requestTypeBotTransfer, requestTypeWebhookTransfer:
		// System Admins can always ask clarifying questions in the thread,
		// even when they aren't in the security-attribute pool (they still
		// can't fake a security Approve click — that's gated separately).
		if user.IsSystemAdmin() {
			return true
		}
		return p.canRelayTwoStepApprover(user)
	default:
		if user.IsSystemAdmin() || p.canApprove(user) {
			return true
		}
		return p.canRelayTwoStepApprover(user)
	}
}

// canRelayTwoStepApprover is true when the user is eligible for either
// security or system approval. A lookup error on one step must not block
// the other — otherwise a misconfigured security attribute would silence
// System / attribute-based system approvers in the thread.
func (p *Plugin) canRelayTwoStepApprover(user *model.User) bool {
	canSec, errSec := p.canApproveStep(user, stepSecurity)
	if errSec == nil && canSec {
		return true
	}
	canSys, errSys := p.canApproveStep(user, stepSystem)
	return errSys == nil && canSys
}

// notifyRequesterInThreadCard updates the root DM post (the yellow "pending" card)
// in-place: swaps color, title, and text to reflect the outcome while preserving
// the original request detail fields (Requested by, Channel name, etc.).
// Falls back to a thread reply if the update fails, or a new root DM when no
// thread was created (e.g. no approval channel configured).
func (p *Plugin) notifyRequesterInThreadCard(requesterID, dmRootPostID, dmChannelID string, outcome *model.MessageAttachment) {
	if dmRootPostID != "" {
		if p.updateDMRootCard(dmRootPostID, outcome) {
			return
		}
		// UpdatePost failed — fall back to a thread reply so the requester still
		// sees the outcome.
		if dmChannelID != "" {
			post := &model.Post{UserId: p.botUserID, ChannelId: dmChannelID, RootId: dmRootPostID}
			model.ParseMessageAttachment(post, []*model.MessageAttachment{outcome})
			if _, appErr := p.API.CreatePost(post); appErr != nil {
				p.API.LogWarn("failed to send fallback outcome reply", "user_id", requesterID, "error", appErr.Error())
			}
			return
		}
	}
	p.notifyRequesterCard(requesterID, outcome)
}

// updateDMRootCard fetches the root DM post and updates its attachment color,
// title, and text to reflect the request outcome, preserving the original
// detail fields. Returns true on success.
func (p *Plugin) updateDMRootCard(postID string, outcome *model.MessageAttachment) bool {
	post, appErr := p.API.GetPost(postID)
	if appErr != nil {
		p.API.LogWarn("failed to fetch DM root post for outcome update", "post_id", postID, "error", appErr.Error())
		return false
	}

	attachment := extractFirstAttachment(post)
	if attachment == nil {
		attachment = outcome
	} else {
		attachment.Color = outcome.Color
		attachment.Title = outcome.Title
		attachment.Text = outcome.Text
		attachment.Actions = nil
	}

	model.ParseMessageAttachment(post, []*model.MessageAttachment{attachment})
	if _, updateErr := p.API.UpdatePost(post); updateErr != nil {
		p.API.LogWarn("failed to update DM root post with outcome", "post_id", postID, "error", updateErr.Error())
		return false
	}
	return true
}

// extractFirstAttachment deserializes the first message attachment from a
// post's Props map. Returns nil if none is present.
func extractFirstAttachment(post *model.Post) *model.MessageAttachment {
	if post.Props == nil {
		return nil
	}
	raw, ok := post.Props["attachments"]
	if !ok {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var attachments []*model.MessageAttachment
	if err := json.Unmarshal(data, &attachments); err != nil || len(attachments) == 0 {
		return nil
	}
	return attachments[0]
}

// postOutcomeThreadReply posts a plain-text thread reply in the requester's DM
// ticket thread so the approver's identity is visible directly in the thread,
// in addition to the colour change on the root card. No-ops when the DM thread
// IDs are missing (e.g. no approval channel was configured).
func (p *Plugin) postOutcomeThreadReply(dmChannelID, dmRootPostID string, approved bool, approverUsername string) {
	msg := fmt.Sprintf("❌ **Denied** by @%s.", approverUsername)
	if approved {
		msg = fmt.Sprintf("✅ **Approved** by @%s.", approverUsername)
	}
	p.postTicketThreadReply(dmChannelID, dmRootPostID, msg)
}

// postTicketThreadReply posts msg under the requester's DM ticket root.
// No-op when the ticket thread was never created.
func (p *Plugin) postTicketThreadReply(dmChannelID, dmRootPostID, msg string) {
	if dmChannelID == "" || dmRootPostID == "" || msg == "" {
		return
	}
	if _, appErr := p.API.CreatePost(&model.Post{
		UserId:    p.botUserID,
		ChannelId: dmChannelID,
		RootId:    dmRootPostID,
		Message:   msg,
	}); appErr != nil {
		p.API.LogWarn("failed to post outcome thread reply", "channel_id", dmChannelID, "root_id", dmRootPostID, "error", appErr.Error())
	}
}

// notifyRequesterCard opens a fresh root DM with the given card attachment.
// Used as a fallback when no ticket thread was created.
func (p *Plugin) notifyRequesterCard(requesterID string, attachment *model.MessageAttachment) {
	channel, appErr := p.API.GetDirectChannel(requesterID, p.botUserID)
	if appErr != nil {
		p.API.LogWarn("failed to open DM for card notification", "user_id", requesterID, "error", appErr.Error())
		return
	}
	post := &model.Post{UserId: p.botUserID, ChannelId: channel.Id}
	model.ParseMessageAttachment(post, []*model.MessageAttachment{attachment})
	if _, appErr := p.API.CreatePost(post); appErr != nil {
		p.API.LogWarn("failed to send card DM to requester", "user_id", requesterID, "error", appErr.Error())
	}
}
