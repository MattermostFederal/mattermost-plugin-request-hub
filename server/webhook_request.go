package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	kvWebhookRequestPrefix = "webhook_request_"

	webhookTypeIncoming = "incoming"
	webhookTypeOutgoing = "outgoing"

	fieldCallbackURL = "callback_url"
)

// webhookRequest is a pending request to create an incoming or outgoing webhook.
// Webhooks cross the network boundary, so all requests — including those from
// System Admins — go through two-step approval. Creation uses the final
// approver's session (no stored credentials).
type webhookRequest struct {
	ID          string `json:"id"`
	RequesterID string `json:"requester_id"`
	WebhookType string `json:"webhook_type"` // "incoming" or "outgoing"
	ChannelID   string `json:"channel_id"`
	TeamID      string `json:"team_id"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	Username    string `json:"username,omitempty"`     // posts-as override
	CallbackURL string `json:"callback_url,omitempty"` // outgoing only
	// HasIcon is true when PNG/JPEG bytes were staged under webhook_icon_<id>.
	HasIcon bool `json:"has_icon,omitempty"`
	// CreatedAt is when the request was submitted, in milliseconds.
	// Requests saved by older versions get it from migratePendingRequests.
	CreatedAt int64 `json:"created_at,omitempty"`
	// Exercise marks a request seeded by exercise mode.
	Exercise bool `json:"exercise,omitempty"`

	ApprovalPostID    string `json:"approval_post_id,omitempty"`
	ApprovalChannelID string `json:"approval_channel_id,omitempty"`
	DMRootPostID      string `json:"dm_root_post_id,omitempty"`
	DMChannelID       string `json:"dm_channel_id,omitempty"`

	twoStepState
}

// requireWebhookTargetChannel loads channelID and ensures it is a channel the
// requester may target with a webhookType hook: a public or private team
// channel for incoming, a public one for outgoing. System Admins don't need
// to be members. Used by standalone webhook requests and bot webhook extras.
func (p *Plugin) requireWebhookTargetChannel(requester *model.User, channelID, webhookType string) (*model.Channel, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return nil, errors.New("a target channel is required")
	}
	channel, appErr := p.API.GetChannel(channelID)
	if appErr != nil {
		p.API.LogWarn("failed to load webhook target channel", "channel_id", channelID, "error", appErr.Error())
		return nil, errors.New("could not find the target channel")
	}
	if channel.Type != model.ChannelTypeOpen && channel.Type != model.ChannelTypePrivate {
		return nil, errors.New("webhooks can only target public or private channels")
	}
	if channel.DeleteAt != 0 {
		return nil, errors.New("webhooks can't target an archived channel")
	}
	if webhookType == webhookTypeOutgoing && channel.Type != model.ChannelTypeOpen {
		return nil, errors.New("outgoing webhooks can only use public channels")
	}
	if requester != nil && !requester.IsSystemAdmin() {
		if _, memErr := p.API.GetChannelMember(channelID, requester.Id); memErr != nil {
			return nil, errors.New("you must be a member of the channel to request a webhook for it")
		}
	}
	return channel, nil
}

// submitWebhookRequest validates input and queues a webhook request in the
// dedicated webhook approval channel. The webhook is created at approve time
// with the approving admin's session token.
func (p *Plugin) submitWebhookRequest(requesterID, webhookType, channelID, displayName, description, callbackURL, username, icon string) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindWebhook, requesterID)
	defer sa.done(&submitErr)

	if !p.getConfiguration().RequestEnabled(requestTypeWebhook) {
		return "", errors.New(webhookRequestsDisabledMsg)
	}
	if webhookType != webhookTypeIncoming && webhookType != webhookTypeOutgoing {
		return "", errors.Errorf("unknown webhook type %q", webhookType)
	}
	if strings.TrimSpace(channelID) == "" {
		return "", errors.New("a target channel is required")
	}
	if strings.TrimSpace(displayName) == "" {
		return "", errors.New("a display name is required")
	}
	if err := checkByteLen("display name", displayName, maxWebhookNameBytes); err != nil {
		return "", err
	}
	if err := checkByteLen("description", description, maxWebhookDescriptionBytes); err != nil {
		return "", err
	}
	username = strings.TrimSpace(username)
	if len(username) > 64 {
		return "", errors.New("username must be 64 characters or fewer")
	}
	if webhookType == webhookTypeIncoming && strings.TrimSpace(callbackURL) != "" {
		return "", errors.New("a callback URL is only for outgoing webhooks")
	}
	if webhookType == webhookTypeOutgoing {
		if strings.TrimSpace(callbackURL) == "" {
			return "", errors.New("a callback URL is required for outgoing webhooks")
		}
		if err := checkCallbackURL(callbackURL); err != nil {
			return "", err
		}
	}

	iconBytes, _, iconErr := decodeBotProfileImageInput(icon)
	if iconErr != nil {
		return "", iconErr
	}

	requester, appErr := p.API.GetUser(requesterID)
	if appErr != nil {
		p.API.LogWarn("failed to load requesting user", "user_id", requesterID, "error", appErr.Error())
		return "", errors.New("could not load your account; try again")
	}

	channel, err := p.requireWebhookTargetChannel(requester, channelID, webhookType)
	if err != nil {
		return "", err
	}

	req := &webhookRequest{
		ID:          model.NewId(),
		RequesterID: requesterID,
		WebhookType: webhookType,
		ChannelID:   channel.Id,
		TeamID:      channel.TeamId,
		DisplayName: strings.TrimSpace(displayName),
		Description: strings.TrimSpace(description),
		Username:    username,
		CallbackURL: strings.TrimSpace(callbackURL),
		HasIcon:     len(iconBytes) > 0,
		CreatedAt:   model.GetMillis(),
	}

	entry := newPendingEntry(req)
	sa.built(req, requester)
	if err = p.reservePending(pendingKindWebhook, req.RequesterID, entry, p.getConfiguration()); err != nil {
		return "", err
	}

	if len(iconBytes) > 0 {
		if err = p.storeWebhookIcon(req.ID, iconBytes); err != nil {
			p.releasePending(pendingKindWebhook, req.RequesterID, req.ID)
			p.API.LogError("failed to store webhook icon", "error", err.Error())
			return "", errors.New("could not save the profile picture; try a smaller PNG or JPEG")
		}
	}

	if err = p.storeWebhookRequest(req); err != nil {
		if req.HasIcon {
			p.deleteWebhookIcon(req.ID)
		}
		p.releasePending(pendingKindWebhook, req.RequesterID, req.ID)
		p.API.LogError("failed to store webhook request", "error", err.Error())
		return "", errors.New("could not save your request; try again")
	}
	sa.markStored()
	rawBefore, snapErr := json.Marshal(req)
	if snapErr != nil {
		p.deletePendingRequestKV(kvWebhookRequestPrefix + req.ID)
		if req.HasIcon {
			p.deleteWebhookIcon(req.ID)
		}
		p.releasePending(pendingKindWebhook, req.RequesterID, req.ID)
		return "", errors.Wrap(snapErr, "failed to snapshot webhook request")
	}

	approvalPostID, approvalChannelID, err := p.postWebhookApprovalRequest(req, requester, channel)
	if err != nil {
		p.deletePendingRequestKV(kvWebhookRequestPrefix + req.ID)
		if req.HasIcon {
			p.deleteWebhookIcon(req.ID)
		}
		p.releasePending(pendingKindWebhook, req.RequesterID, req.ID)
		p.API.LogError("failed to post webhook request for approval", "error", err.Error())
		return "", errors.New("could not send your request to the approvers; try again or contact a System Admin")
	}
	if approvalPostID == "" {
		// The card went to System Admins as direct-message copies.
		p.resolveCardsIfHandled(pendingKindWebhook, req.ID)
	}
	req.ApprovalPostID = approvalPostID
	req.ApprovalChannelID = approvalChannelID

	dmRootPostID, dmChannelID := p.sendWebhookTicketCreatedDM(req, requester, channel)
	req.DMRootPostID = dmRootPostID
	req.DMChannelID = dmChannelID

	p.persistTicketPosts(ticketPersist{
		KVKey: kvWebhookRequestPrefix + req.ID, RawBefore: rawBefore, Record: req,
		RequestID: req.ID, Label: "webhook request",
		Thread: ticketThread{
			ApprovalPostID: approvalPostID, ApprovalChannelID: approvalChannelID,
			DMRootPostID: dmRootPostID, DMChannelID: dmChannelID,
			Kind: requestTypeWebhook,
		},
	})

	msg := "Your webhook request has been submitted for approval. It needs a security approval and a system approval."
	if requester.IsSystemAdmin() {
		msg = "Your webhook request has been posted for two-step approval. A security approver must sign off first, then another System Admin fills the system step."
	}
	return msg, nil
}

func (p *Plugin) sendWebhookTicketCreatedDM(req *webhookRequest, requester *model.User, channel *model.Channel) (dmRootPostID, dmChannelID string) {
	return p.postTicketCreatedDM(
		req.RequesterID,
		p.webhookApprovalAttachment(req, requester, channel),
		ticketSubmittedIntro("webhook request"),
		req.ID,
	)
}

// createWebhookForRequest creates the webhook via the Mattermost REST API using
// a short-lived session for the approving admin. Returns a user-facing DM
// message and the created hook ID (empty for outgoing) so callers can delete
// an undelivered incoming-hook secret.
func (p *Plugin) createWebhookForRequest(req *webhookRequest, adminUserID string) (dmMsg, hookID string, err error) {
	if strings.TrimSpace(adminUserID) == "" {
		return "", "", errors.New("admin session token is missing — cannot create webhook")
	}

	internalURL := p.internalBaseURL()
	publicURL := p.siteURL()
	if internalURL == "" || publicURL == "" {
		return "", "", errors.New("site URL is not configured — cannot create webhook")
	}

	if p.createWebhookFn != nil {
		return p.createWebhookFn(req, adminUserID)
	}

	session, sessErr := p.createUserSession(adminUserID)
	if sessErr != nil {
		return "", "", errors.Wrap(sessErr, "failed to create admin session for webhook creation")
	}
	defer func() {
		if revErr := p.API.RevokeSession(session.Id); revErr != nil {
			p.API.LogWarn("failed to revoke admin session after webhook op", "error", revErr.Error())
		}
	}()

	// Use the internal localhost URL to avoid the loopback routing issue in
	// cloud deployments where the public SiteURL routes through a load balancer
	// that may block traffic originating from inside the server process.
	client := model.NewAPIv4Client(internalURL)
	client.SetToken(session.Token)
	ctx := context.Background()

	switch req.WebhookType {
	case webhookTypeIncoming:
		incoming := &model.IncomingWebhook{
			ChannelId:     req.ChannelID,
			TeamId:        req.TeamID,
			UserId:        req.RequesterID,
			ChannelLocked: true,
			DisplayName:   req.DisplayName,
			Description:   req.Description,
			Username:      strings.TrimSpace(req.Username),
		}
		hook, _, apiErr := client.CreateIncomingWebhook(ctx, incoming)
		if apiErr != nil {
			return "", "", errors.Wrap(apiErr, "failed to create incoming webhook")
		}
		if req.HasIcon {
			if iconURL := p.publishedWebhookIconURL(req.ID); iconURL != "" {
				hook.IconURL = iconURL
				if _, _, updErr := client.UpdateIncomingWebhook(ctx, hook); updErr != nil {
					// An incoming hook's ID is its secret URL; keep it out of
					// logs, including the Client4 transport error that embeds it.
					p.API.LogWarn("failed to set incoming webhook icon URL", "request_id", req.ID, "channel_id", req.ChannelID, "error", redactHookID(updErr.Error(), hook.Id))
				}
			}
		}
		return fmt.Sprintf("Your incoming webhook **%s** was approved. Your webhook URL:\n`%s/hooks/%s`",
			escapeMarkdown(hook.DisplayName), publicURL, hook.Id), hook.Id, nil

	case webhookTypeOutgoing:
		outgoing := &model.OutgoingWebhook{
			TeamId:       req.TeamID,
			ChannelId:    req.ChannelID,
			CreatorId:    req.RequesterID,
			DisplayName:  req.DisplayName,
			Description:  req.Description,
			Username:     strings.TrimSpace(req.Username),
			CallbackURLs: []string{req.CallbackURL},
			ContentType:  "application/json",
		}
		hook, _, apiErr := client.CreateOutgoingWebhook(ctx, outgoing)
		if apiErr != nil {
			return "", "", errors.Wrap(apiErr, "failed to create outgoing webhook")
		}
		if req.HasIcon {
			if iconURL := p.publishedWebhookIconURL(req.ID); iconURL != "" {
				hook.IconURL = iconURL
				if _, _, updErr := client.UpdateOutgoingWebhook(ctx, hook); updErr != nil {
					p.API.LogWarn("failed to set outgoing webhook icon URL", "hook_id", hook.Id, "error", updErr.Error())
				}
			}
		}
		return fmt.Sprintf("Your outgoing webhook **%s** was approved and is now active.", escapeMarkdown(hook.DisplayName)), hook.Id, nil

	default:
		return "", "", errors.Errorf("unknown webhook type: %s", req.WebhookType)
	}
}

// redactHookID removes a secret incoming-hook ID from a message. Client4
// transport errors embed the ID in the request URL (/hooks/incoming/<id>),
// and an incoming hook's ID is its secret, so scrub it before the text
// reaches logs, cards, or DMs.
func redactHookID(msg, hookID string) string {
	hookID = strings.TrimSpace(hookID)
	if hookID == "" {
		return msg
	}
	return strings.ReplaceAll(msg, hookID, "[redacted]")
}

// hookIDFromPublicURL extracts the hook id from a SiteURL/hooks/<id> string.
func hookIDFromPublicURL(publicURL string) string {
	const marker = "/hooks/"
	_, id, found := strings.CutLast(publicURL, marker)
	if !found {
		return ""
	}
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/?#") {
		return ""
	}
	return id
}

// deleteWebhook removes a hook created by createWebhookForRequest. Used when
// the requester DM fails after creation so we don't leave an unowned secret.
// adminUserID is the approver whose session is used for the REST delete.
func (p *Plugin) deleteWebhook(webhookType, hookID, adminUserID string) error {
	if strings.TrimSpace(hookID) == "" {
		return nil
	}
	if p.deleteWebhookFn != nil {
		return p.deleteWebhookFn(webhookType, hookID)
	}

	internalURL := p.internalBaseURL()
	if internalURL == "" {
		return errors.New("site URL is not configured — cannot delete webhook")
	}
	session, sessErr := p.createUserSession(adminUserID)
	if sessErr != nil {
		return errors.Wrap(sessErr, "failed to create admin session for webhook deletion")
	}
	defer func() {
		if revErr := p.API.RevokeSession(session.Id); revErr != nil {
			p.API.LogWarn("failed to revoke admin session after webhook op", "error", revErr.Error())
		}
	}()

	client := model.NewAPIv4Client(internalURL)
	client.SetToken(session.Token)
	ctx := context.Background()

	switch webhookType {
	case webhookTypeIncoming:
		if _, err := client.DeleteIncomingWebhook(ctx, hookID); err != nil {
			if webhookDeleteAlreadyGone(err) {
				return err // callers may treat as success via webhookDeleteAlreadyGone
			}
			return errors.Wrap(err, "failed to delete incoming webhook")
		}
	case webhookTypeOutgoing:
		if _, err := client.DeleteOutgoingWebhook(ctx, hookID); err != nil {
			if webhookDeleteAlreadyGone(err) {
				return err
			}
			return errors.Wrap(err, "failed to delete outgoing webhook")
		}
	}
	return nil
}

// webhookDeleteAlreadyGone reports a delete that failed because the hook is
// already gone (404). Callers treat that as success for retire paths.
func webhookDeleteAlreadyGone(err error) bool {
	return isNotFoundErr(err)
}

// webhookStillExists reports whether the hook is still present in Mattermost.
func (p *Plugin) webhookStillExists(webhookType, hookID, adminUserID string) (bool, error) {
	if strings.TrimSpace(hookID) == "" {
		return false, nil
	}
	if p.getOutgoingWebhookForRecreateFn != nil && webhookType == webhookTypeOutgoing {
		_, err := p.getOutgoingWebhookForRecreateFn(hookID, adminUserID)
		if err != nil {
			if isNotFoundErr(err) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	if p.getOutgoingWebhookCallbackFn != nil && webhookType == webhookTypeOutgoing {
		_, err := p.getOutgoingWebhookCallbackFn(hookID, adminUserID)
		if err != nil {
			if isNotFoundErr(err) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	if p.incomingWebhookChannelFn != nil && webhookType == webhookTypeIncoming {
		_, err := p.incomingWebhookChannelFn(hookID, adminUserID)
		if err != nil {
			if isNotFoundErr(err) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	client, cleanup, err := p.transferClient(adminUserID)
	if err != nil {
		return false, err
	}
	defer cleanup()
	ctx := context.Background()
	switch webhookType {
	case webhookTypeIncoming:
		_, _, apiErr := client.GetIncomingWebhook(ctx, hookID, "")
		if apiErr != nil {
			if isNotFoundErr(apiErr) {
				return false, nil
			}
			return false, apiErr
		}
		return true, nil
	case webhookTypeOutgoing:
		_, _, apiErr := client.GetOutgoingWebhook(ctx, hookID)
		if apiErr != nil {
			if isNotFoundErr(apiErr) {
				return false, nil
			}
			return false, apiErr
		}
		return true, nil
	default:
		return false, errors.Errorf("unknown webhook type %q", webhookType)
	}
}

// siteURL returns the Mattermost instance's public site URL, used for
// user-facing links (e.g. webhook URLs sent in DMs).
func (p *Plugin) siteURL() string {
	cfg := p.API.GetConfig()
	if cfg == nil || cfg.ServiceSettings.SiteURL == nil {
		return ""
	}
	return *cfg.ServiceSettings.SiteURL
}

// internalBaseURL returns an HTTP base URL that reaches the Mattermost server
// on its listen address, bypassing the public SiteURL. Cloud deployments route
// the public hostname through a load balancer; a plugin calling its own public
// IP from inside the server process often times out due to egress filtering.
// Falls back to the public SiteURL when the listen address cannot be parsed,
// or when TLS is enabled on a loopback host (local cert verification fails).
func (p *Plugin) internalBaseURL() string {
	cfg := p.API.GetConfig()
	if cfg == nil || cfg.ServiceSettings.ListenAddress == nil {
		return p.siteURL()
	}
	host, port, err := net.SplitHostPort(*cfg.ServiceSettings.ListenAddress)
	if err != nil || port == "" {
		return p.siteURL()
	}
	scheme := "http"
	if cfg.ServiceSettings.ConnectionSecurity != nil &&
		*cfg.ServiceSettings.ConnectionSecurity == model.ConnSecurityTLS {
		scheme = "https"
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "localhost"
	}
	// TLS certs usually match SiteURL's hostname, not a raw listen IP / loopback.
	// Prefer SiteURL so webhook/guest/bot-extra API clients pass cert checks.
	if scheme == "https" {
		if host == "localhost" || host == "127.0.0.1" || host == "::1" || net.ParseIP(host) != nil {
			return p.siteURL()
		}
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

func (p *Plugin) postWebhookApprovalRequest(req *webhookRequest, requester *model.User, channel *model.Channel) (postID, channelID string, err error) {
	webhookCh := p.ensureWebhookApprovalChannel()
	go func() {
		defer p.logRecoveredPanic("two-step approver channel reconcile")
		p.reconcileTwoStepApproverChannels()
	}()
	return p.postApprovalAttachment(
		req.ID,
		p.webhookApprovalAttachment(req, requester, channel),
		p.webhookApprovalHeader(req.Exercise),
		webhookCh,
	)
}

// webhookApprovalHeader is the initial webhook card header. Live cards lead
// with the security pool so those reviewers are notified; exercise cards mention nobody.
func (p *Plugin) webhookApprovalHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, true) + "a webhook request needs review (requires a security approval and a system approval)."
}

// webhookProgressHeader is used when repainting a webhook card so pool members
// are not notified again on every partial approval.
func (p *Plugin) webhookProgressHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, false) + "a webhook request needs review (requires a security approval and a system approval)."
}

// webhookRetryHeader is the webhook card's header after a failed final approval.
func (p *Plugin) webhookRetryHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, false) + "a webhook request needs review (a previous approval attempt failed)."
}

func (p *Plugin) webhookApprovalAttachment(req *webhookRequest, requester *model.User, channel *model.Channel) *model.MessageAttachment {
	typeLabel := "Incoming webhook"
	if req.WebhookType == webhookTypeOutgoing {
		typeLabel = "Outgoing webhook"
	}

	fields := []*model.MessageAttachmentField{
		{Title: "Requested by", Value: fmt.Sprintf("@%s", requester.Username), Short: true},
		{Title: "Webhook owner", Value: fmt.Sprintf("@%s", requester.Username), Short: true},
		{Title: "Type", Value: typeLabel, Short: true},
		{Title: "Target channel", Value: fmt.Sprintf("~%s", channel.Name), Short: true},
		{Title: "Display name", Value: escapeMarkdown(req.DisplayName), Short: true},
		{Title: "Approvals", Value: p.twoStepStatusValue(req.twoStepState), Short: false},
	}

	var details []string
	if req.Description != "" {
		details = append(details, fmt.Sprintf("**Description:** %s", escapeMarkdown(req.Description)))
	}
	if req.CallbackURL != "" {
		details = append(details, fmt.Sprintf("**Callback URL:** %s", escapeMarkdown(req.CallbackURL)))
	}
	if uname := strings.TrimSpace(req.Username); uname != "" {
		details = append(details, fmt.Sprintf("**Posts as:** @%s", escapeMarkdown(uname)))
	}

	siteURL := "/plugins/" + manifest.Id
	return &model.MessageAttachment{
		Title:   exerciseLabel(req.Exercise) + "Webhook request",
		Color:   "#FF6B35",
		Fields:  fields,
		Footer:  requestIDFooter(req.ID),
		Text:    strings.Join(details, "\n"),
		Actions: p.webhookApprovalActions(req.ID, siteURL),
	}
}

func (p *Plugin) webhookApprovalAttachmentWithNotice(req *webhookRequest, requester *model.User, channel *model.Channel, notice string) *model.MessageAttachment {
	return p.webhookApprovalAttachmentWithTitledNotice(req, requester, channel, "⚠️ Action needed", notice)
}

func (p *Plugin) webhookApprovalAttachmentWithTitledNotice(req *webhookRequest, requester *model.User, channel *model.Channel, title, notice string) *model.MessageAttachment {
	att := p.webhookApprovalAttachment(req, requester, channel)
	att.Color = "#D24B4E"
	if title == "" {
		title = "⚠️ Action needed"
	}
	att.Fields = append([]*model.MessageAttachmentField{
		{Title: title, Value: notice, Short: false},
	}, att.Fields...)
	return att
}

func (p *Plugin) webhookApprovalActions(requestID, siteURL string) []*model.PostAction {
	return []*model.PostAction{
		{
			Id: "approve", Name: approveButtonLabel, Type: model.PostActionTypeButton, Style: "primary",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeApproveWebhook,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
		{
			Id: "deny", Name: "Deny", Type: model.PostActionTypeButton, Style: "danger",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeDenyWebhook,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
	}
}

func (p *Plugin) storeWebhookRequest(req *webhookRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return errors.Wrap(err, "failed to marshal webhook request")
	}
	if err := p.putPendingRequestKV(kvWebhookRequestPrefix+req.ID, data); err != nil {
		return errors.Wrap(err, "failed to store webhook request")
	}
	return nil
}

func (p *Plugin) loadWebhookRequest(id string) (*webhookRequest, []byte, error) {
	data, appErr := p.API.KVGet(kvWebhookRequestPrefix + id)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load webhook request")
	}
	if data == nil {
		return nil, nil, nil
	}
	var req webhookRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, nil, errors.Wrap(err, "failed to unmarshal webhook request")
	}
	return &req, data, nil
}

// openIncomingWebhookDialog opens the request dialog for an incoming webhook.
func (p *Plugin) openIncomingWebhookDialog(triggerID string) error {
	dialog := model.Dialog{
		CallbackId:       "incoming_webhook_request",
		Title:            "Request an Incoming Webhook",
		IntroductionText: "Incoming webhooks let external services post messages into a Mattermost channel. Requires a security approval and a system approval.",
		SubmitLabel:      "Submit request",
		Elements: []model.DialogElement{
			{
				DisplayName: "Target channel",
				Name:        fieldChannelID,
				Type:        "select",
				DataSource:  "channels",
				HelpText:    "The channel this webhook will post messages into.",
			},
			{
				DisplayName: "Display name",
				Name:        fieldDisplayName,
				Type:        "text",
				Placeholder: "e.g. Monitoring Alerts",
				MaxLength:   maxWebhookNameBytes,
			},
			{
				DisplayName: "Description / purpose",
				Name:        fieldPurpose,
				Type:        "textarea",
				Optional:    true,
				Placeholder: "What service is this for? What events does it send?",
				MaxLength:   maxWebhookDescriptionBytes,
			},
		},
	}
	if appErr := p.API.OpenInteractiveDialog(model.OpenDialogRequest{
		TriggerId: triggerID,
		URL:       fmt.Sprintf("/plugins/%s%s", manifest.Id, routeIncomingWebhookDialog),
		Dialog:    dialog,
	}); appErr != nil {
		return appErr
	}
	return nil
}

// openOutgoingWebhookDialog opens the request dialog for an outgoing webhook.
func (p *Plugin) openOutgoingWebhookDialog(triggerID string) error {
	dialog := model.Dialog{
		CallbackId:       "outgoing_webhook_request",
		Title:            "Request an Outgoing Webhook",
		IntroductionText: "Outgoing webhooks send channel messages to an external service. Requires a security approval and a system approval.",
		SubmitLabel:      "Submit request",
		Elements: []model.DialogElement{
			{
				DisplayName: "Target channel",
				Name:        fieldChannelID,
				Type:        "select",
				DataSource:  "channels",
				HelpText:    "The channel whose messages trigger this webhook.",
			},
			{
				DisplayName: "Display name",
				Name:        fieldDisplayName,
				Type:        "text",
				Placeholder: "e.g. Incident Relay",
				MaxLength:   maxWebhookNameBytes,
			},
			{
				DisplayName: "Description / purpose",
				Name:        fieldPurpose,
				Type:        "textarea",
				Optional:    true,
				Placeholder: "What does this webhook do? What service does it relay to?",
				MaxLength:   maxWebhookDescriptionBytes,
			},
			{
				DisplayName: "Callback URL",
				Name:        fieldCallbackURL,
				Type:        "text",
				Placeholder: "https://example.com/mattermost-hook",
				HelpText:    "The external URL Mattermost will POST to when messages are sent in the target channel.",
				MaxLength:   maxCallbackURLLen,
			},
		},
	}
	if appErr := p.API.OpenInteractiveDialog(model.OpenDialogRequest{
		TriggerId: triggerID,
		URL:       fmt.Sprintf("/plugins/%s%s", manifest.Id, routeOutgoingWebhookDialog),
		Dialog:    dialog,
	}); appErr != nil {
		return appErr
	}
	return nil
}
