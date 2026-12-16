package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	kvBotManageRequestPrefix = "bot_manage_request_"

	botManageRequestsDisabledMsg = "Bot account requests are currently disabled by an administrator."
)

// botManageRequest is an owner-only update to an RH-indexed bot: issue a
// token, add webhooks, change membership/home, or disable the bot. Same
// two-step bot approval channel as create.
type botManageRequest struct {
	ID          string `json:"id"`
	RequesterID string `json:"requester_id"`
	BotUserID   string `json:"bot_user_id"`
	BotUsername string `json:"bot_username"`

	IssueToken         bool             `json:"issue_token,omitempty"`
	Webhooks           []botWebhookSpec `json:"webhooks,omitempty"`
	JoinTeamIDs        []string         `json:"join_team_ids,omitempty"`
	JoinChannelIDs     []string         `json:"join_channel_ids,omitempty"`
	RemoveChannelIDs   []string         `json:"remove_channel_ids,omitempty"`
	HomeTeamID         string           `json:"home_team_id,omitempty"`
	HomeChannelID      string           `json:"home_channel_id,omitempty"`
	DisableBot         bool             `json:"disable_bot,omitempty"`
	WebhooksOriginally int              `json:"webhooks_originally,omitempty"`
	// MembershipApplied / TokenIssued / DisableApplied skip steps on remainder retry.
	MembershipApplied bool `json:"membership_applied,omitempty"`
	TokenIssued       bool `json:"token_issued,omitempty"`
	DisableApplied    bool `json:"disable_applied,omitempty"`

	CreatedAt int64 `json:"created_at,omitempty"`
	Exercise  bool  `json:"exercise,omitempty"`

	ApprovalPostID    string `json:"approval_post_id,omitempty"`
	ApprovalChannelID string `json:"approval_channel_id,omitempty"`
	DMRootPostID      string `json:"dm_root_post_id,omitempty"`
	DMChannelID       string `json:"dm_channel_id,omitempty"`

	twoStepState
}

// botManageInput is the webapp payload for submit_bot_manage_request.
type botManageInput struct {
	BotUserID        string
	IssueToken       bool
	Webhooks         []botWebhookSpec
	JoinTeamIDs      []string
	JoinChannelIDs   []string
	RemoveChannelIDs []string
	HomeTeamID       string
	HomeChannelID    string
	DisableBot       bool
}

type ownedBotDTO struct {
	BotUserID     string `json:"bot_user_id"`
	Username      string `json:"username"`
	DisplayName   string `json:"display_name"`
	HasToken      bool   `json:"has_token"`
	HomeTeamID    string `json:"home_team_id,omitempty"`
	HomeChannelID string `json:"home_channel_id,omitempty"`
}

func (r *botManageRequest) pendingFields() (string, string, *int64) {
	return r.ID, r.RequesterID, &r.CreatedAt
}

// pendingKey is the bot id so one bot has one open manage ticket at a time.
func (r *botManageRequest) pendingKey() string { return r.BotUserID }

func (p *Plugin) storeBotManageRequest(req *botManageRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return errors.Wrap(err, "failed to marshal bot manage request")
	}
	if appErr := p.API.KVSet(kvBotManageRequestPrefix+req.ID, data); appErr != nil {
		return errors.Wrap(appErr, "failed to store bot manage request")
	}
	return nil
}

func mustMarshalBotManageRequest(req *botManageRequest) []byte {
	data, err := json.Marshal(req)
	if err != nil {
		panic(err)
	}
	return data
}

// listOwnedBotsForUser returns RH-indexed bots the user both owns in the
// index and owns live in Mattermost (OwnerId). Index/live skew hides the bot
// from the picker so manage cannot be opened by a former owner.
func (p *Plugin) listOwnedBotsForUser(userID string) ([]ownedBotDTO, error) {
	bots, err := p.listBotIndex()
	if err != nil {
		return nil, err
	}
	out := make([]ownedBotDTO, 0)
	for _, e := range bots {
		if e.RetiredAt != 0 {
			continue
		}
		if botIndexOwner(e) != userID {
			continue
		}
		liveOwner, liveErr := p.liveBotOwnerID(e.BotUserID, botIndexOwner(e))
		if liveErr != nil || liveOwner != userID {
			continue
		}
		username, display := e.Username, e.DisplayName
		if bot, botErr := p.API.GetBot(e.BotUserID, true); botErr == nil && bot != nil {
			if bot.DeleteAt != 0 {
				continue
			}
			if bot.Username != "" {
				username = bot.Username
			}
			if bot.DisplayName != "" {
				display = bot.DisplayName
			}
		}
		out = append(out, ownedBotDTO{
			BotUserID: e.BotUserID, Username: username, DisplayName: display,
			HasToken: e.HasToken, HomeTeamID: e.HomeTeamID, HomeChannelID: e.HomeChannelID,
		})
	}
	return out, nil
}

// liveBotMembershipChannels lists public/private channels the bot is in.
func (p *Plugin) liveBotMembershipChannels(botUserID string) ([]*model.Channel, error) {
	teams, appErr := p.API.GetTeamsForUser(botUserID)
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to load the bot's teams")
	}
	var out []*model.Channel
	seen := map[string]bool{}
	for _, team := range teams {
		if team == nil {
			continue
		}
		channels, chErr := p.API.GetChannelsForTeamForUser(team.Id, botUserID, true)
		if chErr != nil {
			return nil, errors.Wrap(chErr, "failed to load the bot's channels")
		}
		for _, ch := range channels {
			if ch == nil || ch.IsGroupOrDirect() {
				continue
			}
			if ch.Type != model.ChannelTypeOpen && ch.Type != model.ChannelTypePrivate {
				continue
			}
			if seen[ch.Id] {
				continue
			}
			seen[ch.Id] = true
			out = append(out, ch)
		}
	}
	return out, nil
}

func (p *Plugin) liveBotMembershipSet(botUserID string) (map[string]struct{}, error) {
	channels, err := p.liveBotMembershipChannels(botUserID)
	if err != nil {
		return nil, err
	}
	set := make(map[string]struct{}, len(channels))
	for _, ch := range channels {
		set[ch.Id] = struct{}{}
	}
	return set, nil
}

// submitBotManageRequest validates owner-only manage input and queues two-step approval.
func (p *Plugin) submitBotManageRequest(requesterID string, in botManageInput) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindBotManage, requesterID)
	defer sa.done(&submitErr)

	if !p.getConfiguration().RequestEnabled(requestTypeBotManage) {
		return "", errors.New(botManageRequestsDisabledMsg)
	}
	requester, appErr := p.API.GetUser(requesterID)
	if appErr != nil || requester == nil {
		return "", errors.New("could not load your account; try again")
	}

	botUserID := strings.TrimSpace(in.BotUserID)
	if !model.IsValidId(botUserID) {
		return "", errors.New("pick a bot you own")
	}
	index, err := p.loadBotIndex(botUserID)
	if err != nil {
		p.API.LogWarn("failed to load bot index for manage", "bot_user_id", botUserID, "error", err.Error())
		return "", errors.New("could not look up that bot; try again")
	}
	if index == nil {
		return "", errors.New("that bot isn't managed by Request Hub, so it can't be updated here")
	}
	if index.RetiredAt != 0 {
		return "", errors.New("that bot has already been retired")
	}
	indexOwner := botIndexOwner(*index)
	if indexOwner != requesterID {
		return "", errors.New("only the bot's owner can update it here")
	}
	// Index and live OwnerId must both match; fail closed on lookup errors so
	// a transfer/Console reassignment can't leave a former owner managing.
	liveOwner, liveErr := p.liveBotOwnerID(botUserID, indexOwner)
	if errors.Is(liveErr, errBotGone) {
		return "", errors.New("that bot no longer exists")
	}
	if liveErr != nil {
		p.API.LogWarn("failed to load live bot owner for manage", "bot_user_id", botUserID, "error", liveErr.Error())
		return "", errors.New("could not verify the bot's current owner; try again")
	}
	if liveOwner != requesterID {
		return "", errors.New("only the bot's owner can update it here")
	}
	if bot, botErr := p.API.GetBot(botUserID, true); botErr == nil && bot != nil && bot.DeleteAt != 0 {
		return "", errors.New("that bot is disabled; enable it in the System Console before updating it here")
	}

	disable := in.DisableBot
	issueToken := in.IssueToken && !disable
	homeTeamID := strings.TrimSpace(in.HomeTeamID)
	homeChannelID := strings.TrimSpace(in.HomeChannelID)
	if disable {
		// Legacy index rows may only have Has* flags (no hook IDs). Refuse
		// those so we do not leave live RH webhooks after disable.
		if (index.HasIncomingWebhook || index.HasOutgoingWebhook) && len(index.Webhooks) == 0 {
			return "", errors.New("Disable bot: Transfer or Retire the bot's Request Hub webhooks first (hook IDs are not on this bot's index), then disable.")
		}
		in.Webhooks = nil
		in.JoinTeamIDs = nil
		in.JoinChannelIDs = nil
		in.RemoveChannelIDs = nil
		homeTeamID, homeChannelID = "", ""
		issueToken = false
	}

	webhooks, err := normalizeManageWebhooks(in.Webhooks)
	if err != nil {
		return "", err
	}
	joinTeams, err := p.normalizeBotJoinTeams(requester, "", in.JoinTeamIDs)
	if err != nil {
		return "", err
	}
	joinChannels, err := p.normalizeBotJoinChannels(requester, homeTeamIDOr(index.HomeTeamID, homeTeamID), homeChannelIDOr(index.HomeChannelID, homeChannelID), joinTeams, in.JoinChannelIDs)
	if err != nil {
		return "", err
	}
	removeChannels, err := normalizeIDList(in.RemoveChannelIDs, maxBotJoinChannels, "channels to remove")
	if err != nil {
		return "", err
	}

	changingHome := homeTeamID != "" || homeChannelID != ""
	if changingHome {
		if homeTeamID == "" || homeChannelID == "" {
			return "", errors.New("Change home: pick both a team and a channel.")
		}
		if homeErr := p.requireBotHome(requester, homeTeamID, homeChannelID); homeErr != nil {
			return "", homeErr
		}
	} else {
		homeTeamID, homeChannelID = "", ""
	}

	if !disable && !issueToken && len(webhooks) == 0 && len(joinTeams) == 0 && len(joinChannels) == 0 && len(removeChannels) == 0 && !changingHome {
		return "", errors.New("pick at least one change: issue a token, add webhooks, change membership or home, or disable the bot")
	}

	if len(webhooks) > 0 {
		live, liveErr := p.liveBotMembershipSet(botUserID)
		if liveErr != nil {
			p.API.LogWarn("failed to load bot membership for manage webhooks", "bot_user_id", botUserID, "error", liveErr.Error())
			return "", errors.New("could not verify the bot's channels; try again")
		}
		eligible := map[string]struct{}{}
		for id := range live {
			eligible[id] = struct{}{}
		}
		for _, id := range joinChannels {
			eligible[id] = struct{}{}
		}
		if changingHome {
			eligible[homeChannelID] = struct{}{}
		}
		for _, id := range removeChannels {
			delete(eligible, id)
		}
		for i, w := range webhooks {
			if _, ok := eligible[w.ChannelID]; !ok {
				return "", errors.Errorf("Webhook %d: the bot must be a member of that channel (add it on this ticket first if needed).", i+1)
			}
			if _, targetErr := p.requireWebhookTargetChannel(requester, w.ChannelID, w.Type); targetErr != nil {
				return "", errors.Wrapf(targetErr, "webhook %d channel", i+1)
			}
		}
	}

	effectiveHome := index.HomeChannelID
	if changingHome {
		effectiveHome = homeChannelID
	}
	if len(removeChannels) > 0 && (index.HasIncomingWebhook || index.HasOutgoingWebhook) && len(index.Webhooks) == 0 {
		return "", errors.New("Remove membership: Transfer or Retire the bot's Request Hub webhooks first (hook IDs are not on this bot's index), then remove channels.")
	}
	for _, id := range removeChannels {
		if id == effectiveHome {
			return "", errors.New("Remove membership: the home channel can't be removed unless you also change home away from it.")
		}
		if _, memErr := p.API.GetChannelMember(id, botUserID); memErr != nil {
			return "", errors.New("Remove membership: the bot is not a member of one of the selected channels.")
		}
	}

	botUsername := index.Username
	if bot, botErr := p.API.GetBot(botUserID, true); botErr == nil && bot != nil && bot.Username != "" {
		botUsername = bot.Username
	}

	req := &botManageRequest{
		ID:                 model.NewId(),
		RequesterID:        requesterID,
		BotUserID:          botUserID,
		BotUsername:        botUsername,
		IssueToken:         issueToken,
		Webhooks:           webhooks,
		JoinTeamIDs:        joinTeams,
		JoinChannelIDs:     joinChannels,
		RemoveChannelIDs:   removeChannels,
		HomeTeamID:         homeTeamID,
		HomeChannelID:      homeChannelID,
		DisableBot:         disable,
		WebhooksOriginally: len(webhooks),
		CreatedAt:          model.GetMillis(),
	}
	sa.built(req, requester)

	if err = p.reservePending(pendingKindBotManage, req.RequesterID, newPendingEntry(req), p.getConfiguration()); err != nil {
		return "", err
	}
	if err = p.storeBotManageRequest(req); err != nil {
		p.releasePending(pendingKindBotManage, req.RequesterID, req.ID)
		p.API.LogError("failed to store bot manage request", "error", err.Error())
		return "", errors.New("could not save your request; try again")
	}
	sa.markStored()
	rawBefore, snapErr := json.Marshal(req)
	if snapErr != nil {
		p.deletePendingRequestKV(kvBotManageRequestPrefix + req.ID)
		p.releasePending(pendingKindBotManage, req.RequesterID, req.ID)
		return "", errors.Wrap(snapErr, "failed to snapshot bot manage request")
	}

	approvalPostID, approvalChannelID, err := p.postBotManageApprovalRequest(req, requester)
	if err != nil {
		p.deletePendingRequestKV(kvBotManageRequestPrefix + req.ID)
		p.releasePending(pendingKindBotManage, req.RequesterID, req.ID)
		p.API.LogError("failed to post bot manage request", "error", err.Error())
		return "", errors.New("could not send your request to the approvers; try again or contact a System Admin")
	}
	if approvalPostID == "" {
		p.resolveCardsIfHandled(pendingKindBotManage, req.ID)
	}
	req.ApprovalPostID = approvalPostID
	req.ApprovalChannelID = approvalChannelID

	req.DMRootPostID, req.DMChannelID = p.postTicketCreatedDM(req.RequesterID,
		p.botManageApprovalAttachment(req, requester), ticketSubmittedIntro("bot update request"), req.ID)

	p.persistTicketPosts(ticketPersist{
		KVKey: kvBotManageRequestPrefix + req.ID, RawBefore: rawBefore, Record: req,
		RequestID: req.ID, Label: "bot manage request",
		Thread: ticketThread{
			ApprovalPostID: approvalPostID, ApprovalChannelID: approvalChannelID,
			DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Kind: requestTypeBotManage,
		},
	})

	return "Your bot update request has been submitted for approval. It needs a security approval and a system approval. You'll be notified as each step completes.", nil
}

func homeTeamIDOr(indexHome, changeHome string) string {
	if changeHome != "" {
		return changeHome
	}
	return indexHome
}

func homeChannelIDOr(indexHome, changeHome string) string {
	if changeHome != "" {
		return changeHome
	}
	return indexHome
}

func normalizeManageWebhooks(webhooks []botWebhookSpec) ([]botWebhookSpec, error) {
	if len(webhooks) == 0 {
		return nil, nil
	}
	out := make([]botWebhookSpec, 0, len(webhooks))
	for i, w := range webhooks {
		spec, err := cleanBotWebhookSpec(w, i+1)
		if err != nil {
			return nil, err
		}
		out = append(out, spec)
	}
	if len(out) > maxBotWebhooksPerTicket {
		return nil, errors.Errorf("At most %d webhooks can be requested with one bot ticket.", maxBotWebhooksPerTicket)
	}
	return out, nil
}

func normalizeIDList(ids []string, max int, label string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if !model.IsValidId(id) {
			return nil, errors.Errorf("Pick valid %s.", label)
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > max {
			return nil, errors.Errorf("Pick at most %d %s.", max, label)
		}
	}
	return out, nil
}

func (p *Plugin) postBotManageApprovalRequest(req *botManageRequest, requester *model.User) (postID, channelID string, err error) {
	ch := p.ensureBotApprovalChannel()
	go func() {
		defer p.logRecoveredPanic("two-step approver channel reconcile")
		p.reconcileTwoStepApproverChannels()
	}()
	return p.postApprovalAttachment(
		req.ID,
		p.botManageApprovalAttachment(req, requester),
		p.botManageApprovalHeader(req.Exercise),
		ch,
	)
}

func (p *Plugin) botManageApprovalHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, true) + "a bot update request needs review (requires a security approval and a system approval)."
}

func (p *Plugin) botManageProgressHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, false) + "a bot update request needs review (requires a security approval and a system approval)."
}

func (p *Plugin) botManageRetryHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, false) + "a bot update request needs review (a previous approval attempt failed)."
}

func (p *Plugin) botManageApprovalActions(requestID, siteURL string) []*model.PostAction {
	return []*model.PostAction{
		{
			Id: "approve", Name: approveButtonLabel, Type: model.PostActionTypeButton, Style: "primary",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeApproveBotManage,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
		{
			Id: "deny", Name: "Deny", Type: model.PostActionTypeButton, Style: "danger",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeDenyBotManage,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
	}
}

func (p *Plugin) botManageApprovalAttachment(req *botManageRequest, requester *model.User) *model.MessageAttachment {
	fields := []*model.MessageAttachmentField{
		{Title: "Requested by", Value: fmt.Sprintf("@%s", requester.Username), Short: true},
		{Title: "Bot", Value: fmt.Sprintf("@%s", req.BotUsername), Short: true},
	}
	var actions []string
	if req.DisableBot {
		actions = append(actions, "Disable bot")
	}
	if req.IssueToken {
		actions = append(actions, "Issue / rotate access token (previous token left valid)")
	}
	if len(req.Webhooks) > 0 {
		var lines []string
		for i, w := range req.Webhooks {
			lines = append(lines, p.botWebhookApprovalLine(i+1, w))
		}
		fields = append(fields, &model.MessageAttachmentField{
			Title: fmt.Sprintf("Add webhooks (%d)", len(req.Webhooks)),
			Value: strings.Join(lines, "\n"), Short: false,
		})
		actions = append(actions, fmt.Sprintf("Add %d webhook(s)", len(req.Webhooks)))
	}
	if len(req.JoinTeamIDs) > 0 {
		fields = append(fields, &model.MessageAttachmentField{Title: "Add teams", Value: p.teamBulletList(req.JoinTeamIDs), Short: false})
		actions = append(actions, "Add team membership")
	}
	if len(req.JoinChannelIDs) > 0 {
		fields = append(fields, &model.MessageAttachmentField{Title: "Add channels", Value: p.channelBulletList(req.JoinChannelIDs), Short: false})
		actions = append(actions, "Add channel membership")
	}
	if len(req.RemoveChannelIDs) > 0 {
		fields = append(fields, &model.MessageAttachmentField{Title: "Remove channels", Value: p.channelBulletList(req.RemoveChannelIDs), Short: false})
		actions = append(actions, "Remove channel membership")
	}
	if req.HomeChannelID != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "New home", Value: p.channelDisplayRef(req.HomeChannelID), Short: false,
		})
		actions = append(actions, "Change home")
	}
	if len(actions) > 0 {
		changeList := "• " + strings.Join(actions, "\n• ")
		fields = append([]*model.MessageAttachmentField{
			{Title: "Changes", Value: changeList, Short: false},
		}, fields...)
	}
	fields = append(fields, &model.MessageAttachmentField{
		Title: "Approvals", Value: p.twoStepStatusValue(req.twoStepState), Short: false,
	})
	siteURL := "/plugins/" + manifest.Id
	return &model.MessageAttachment{
		Title:   exerciseLabel(req.Exercise) + "Bot update request",
		Color:   "#8B008B",
		Fields:  fields,
		Footer:  requestIDFooter(req.ID),
		Actions: p.botManageApprovalActions(req.ID, siteURL),
	}
}

func (p *Plugin) botManageApprovalAttachmentWithNotice(req *botManageRequest, requester *model.User, notice string) *model.MessageAttachment {
	att := p.botManageApprovalAttachment(req, requester)
	att.Color = "#D24B4E"
	att.Fields = append([]*model.MessageAttachmentField{
		{Title: "⚠️ Action needed", Value: notice, Short: false},
	}, att.Fields...)
	return att
}

// decideBotManageRequest approves or denies an owner bot-update ticket.
func (p *Plugin) decideBotManageRequest(actingUserID, requestID, clickedPostID string, approve bool) decisionResult {
	actingUser, appErr := p.API.GetUser(actingUserID)
	if appErr != nil {
		return decisionResult{Reply: "Could not verify your identity."}
	}

	key := kvBotManageRequestPrefix + requestID
	rawReq, kvErr := p.API.KVGet(key)
	if kvErr != nil {
		p.API.LogError("failed to load bot manage request", "error", kvErr.Error())
		return decisionResult{Reply: "Could not load that request."}
	}
	if rawReq == nil {
		return decisionResult{Reply: alreadyHandledText}
	}
	var req botManageRequest
	if err := json.Unmarshal(rawReq, &req); err != nil {
		p.API.LogError("failed to unmarshal bot manage request", "error", err.Error())
		return decisionResult{Reply: "Could not load that request."}
	}
	if msg := p.decisionRefusal(clickedPostID, req.ApprovalPostID, req.ID, requestTypeBotManage, approve); msg != "" {
		return decisionResult{Reply: msg}
	}

	p.refreshTicketThread(ticketThread{
		RequestID: req.ID, ApprovalPostID: req.ApprovalPostID, ApprovalChannelID: req.ApprovalChannelID,
		DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID, Kind: requestTypeBotManage,
	})

	canSec, canSys := p.twoStepPools(actingUser, "bot update")
	requester, requesterErr := p.API.GetUser(req.RequesterID)
	cards := newDecisionCards(req.ID, clickedPostID, req.ApprovalPostID).
		withSubject(pendingKindBotManage, req.RequesterID, actingUser, &req, req.Exercise)

	if days := p.getConfiguration().ExpiryDays(); (canSec || canSys) && requestExpired(req.CreatedAt, days, model.GetMillis()) {
		return p.expireRequest(cards, expiredRequest{
			kvKey: key, raw: rawReq, kind: pendingKindBotManage, requestID: req.ID, requesterID: req.RequesterID,
			dmRootID: req.DMRootPostID, dmChannelID: req.DMChannelID, days: days,
		})
	}

	if !approve {
		if !canSec && !canSys {
			return decisionResult{Reply: "You don't have permission to deny this request."}
		}
		if res, ok := p.claimRecord(key, rawReq, cards, "bot manage request"); !ok {
			return res
		}
		p.releasePending(pendingKindBotManage, req.RequesterID, req.ID)
		outcome := fmt.Sprintf("❌ Denied by @%s for %s. Bot update for **@%s**.", actingUser.Username, requesterUsername(requester, req.RequesterID), req.BotUsername)
		p.decisionEvent(cards, eventDenied, fmt.Sprintf("@%s denied a bot update for @%s", actingUser.Username, req.BotUsername), nil)
		return p.finish(cards, "", outcome, ticketClose{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Approved: false, ApproverUsername: actingUser.Username,
			CardTitle:  exerciseLabel(req.Exercise) + "Bot Update Request Denied",
			CardText:   fmt.Sprintf("Denied by @%s. Your update for bot **@%s** was not approved.", actingUser.Username, req.BotUsername),
			StatusLine: outcome,
		})
	}

	// Remainder retry: both approvals and membership/token are done; only
	// webhooks are left. Only a parked record has MembershipApplied set.
	if req.MembershipApplied && len(req.Webhooks) > 0 {
		if !canSec && !canSys {
			return decisionResult{Reply: "You don't have permission to approve this request."}
		}
		if req.RequesterID != "" && actingUser.Id == req.RequesterID {
			return decisionResult{Reply: "You created this request — you cannot approve it. Another security or system approver must review this ticket."}
		}
		if msg := p.botManageApprovalBlocker(&req, requester, requesterErr); msg != "" {
			return decisionResult{Reply: msg}
		}
		if msg := p.webhookSpecsCreatorBlocker(req.Webhooks, actingUser.Id); msg != "" {
			return decisionResult{Reply: msg}
		}
		if res, ok := p.claimRecord(key, rawReq, cards, "bot manage request"); !ok {
			return res
		}
		return p.fulfillBotManageRequest(&req, actingUser, requester, cards, key, clickedPostID)
	}

	step, fill, reason := planApproval(req.twoStepState, canSec, canSys, actingUser.Id, req.RequesterID)
	if !fill {
		return twoStepBlocked(cards, actingUser.Username, reason, p.botManageProgressHeader(req.Exercise), func(title, notice string) *model.MessageAttachment {
			return p.botManageApprovalAttachmentWithNotice(&req, requester, notice)
		})
	}

	// Re-check what submit checked, before either step, so neither step is
	// filled on a ticket that can no longer be carried out.
	if msg := p.botManageApprovalBlocker(&req, requester, requesterErr); msg != "" {
		return decisionResult{Reply: msg}
	}

	newState := p.applyTwoStepApproval(req.twoStepState, step, actingUser, model.GetMillis())
	if !newState.complete() {
		newReq := req
		newReq.twoStepState = newState
		return p.recordFirstApproval(cards, key, rawReq, &newReq, step, ticketProgress{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Title: "Bot Update Request Update",
			Text:  fmt.Sprintf("Your bot update for **@%s** received the %s approval; awaiting the other approval.", req.BotUsername, step),
		}, p.botManageProgressHeader(req.Exercise), func() *model.MessageAttachment {
			return p.botManageApprovalAttachment(&newReq, requester)
		})
	}

	if msg := p.webhookSpecsCreatorBlocker(req.Webhooks, actingUser.Id); msg != "" {
		return decisionResult{Reply: msg}
	}
	if res, ok := p.claimRecord(key, rawReq, cards, "bot manage request"); !ok {
		return res
	}
	req.twoStepState = newState
	return p.fulfillBotManageRequest(&req, actingUser, requester, cards, key, clickedPostID)
}

func (p *Plugin) fulfillBotManageRequest(req *botManageRequest, actingUser, requester *model.User, cards decisionCards, key, clickedPostID string) decisionResult {
	var partialErrors []string

	authToken := ""
	if adminSession, sessErr := p.createUserSession(actingUser.Id); sessErr != nil {
		p.API.LogWarn("failed to create admin session for bot manage", "error", sessErr.Error())
	} else {
		authToken = adminSession.Token
		defer func() {
			if revErr := p.API.RevokeSession(adminSession.Id); revErr != nil {
				p.API.LogWarn("failed to revoke admin session after bot manage", "error", revErr.Error())
			}
		}()
	}

	if req.DisableBot && !req.DisableApplied {
		partialErrors = append(partialErrors, p.deleteBotIndexedWebhooks(req.BotUserID, actingUser.Id, nil)...)
		if disErr := p.disableBot(req.BotUserID, actingUser.Id); disErr != nil {
			partialErrors = append(partialErrors, "disable bot failed: "+disErr.Error())
		} else {
			req.DisableApplied = true
			if idxErr := p.retireBotIndex(req.BotUserID); idxErr != nil {
				partialErrors = append(partialErrors, "bot index retire failed: "+idxErr.Error())
			}
		}
	}

	if !req.DisableBot && !req.MembershipApplied {
		membershipOK := true
		for _, teamID := range req.JoinTeamIDs {
			if joinErr := p.ensureTeamMember(teamID, req.BotUserID); joinErr != nil {
				membershipOK = false
				partialErrors = append(partialErrors, fmt.Sprintf("adding the bot to a team failed: %s", joinErr.Error()))
			}
		}
		for _, channelID := range req.JoinChannelIDs {
			if joinErr := p.addBotToChannel(req.BotUserID, channelID); joinErr != nil {
				membershipOK = false
				partialErrors = append(partialErrors, fmt.Sprintf("adding the bot to a channel failed: %s", joinErr.Error()))
			}
		}
		homeOK := true
		if req.HomeChannelID != "" {
			if joinErr := p.addBotToChannel(req.BotUserID, req.HomeChannelID); joinErr != nil {
				homeOK = false
				membershipOK = false
				partialErrors = append(partialErrors, "adding the bot to its new home channel failed: "+joinErr.Error())
			} else if idxErr := p.mutateBotIndex(req.BotUserID, func(e *botIndexEntry) error {
				if e == nil {
					return errors.New("bot index entry missing")
				}
				e.HomeTeamID = req.HomeTeamID
				e.HomeChannelID = req.HomeChannelID
				return nil
			}); idxErr != nil {
				homeOK = false
				membershipOK = false
				partialErrors = append(partialErrors, "home update on index failed: "+idxErr.Error())
			}
		}
		// Removals run only after joins/home succeed so a failed home change
		// cannot leave the bot with no home while the old channel is gone.
		if homeOK {
			if len(req.RemoveChannelIDs) > 0 {
				filter := map[string]struct{}{}
				for _, id := range req.RemoveChannelIDs {
					filter[id] = struct{}{}
				}
				partialErrors = append(partialErrors, p.deleteBotIndexedWebhooks(req.BotUserID, actingUser.Id, filter)...)
			}
			for _, channelID := range req.RemoveChannelIDs {
				if remErr := p.API.DeleteChannelMember(channelID, req.BotUserID); remErr != nil {
					membershipOK = false
					partialErrors = append(partialErrors, fmt.Sprintf("removing the bot from a channel failed: %s", remErr.Error()))
				}
			}
		}
		if membershipOK {
			req.MembershipApplied = true
		}
	}

	var tokenValue string
	var tokenExpiresAt int64
	var issuedTokenID string
	if req.IssueToken && !req.TokenIssued && !req.DisableBot {
		tok, tokErr := p.createBotToken(req.BotUserID, fmt.Sprintf("Request Hub manage for @%s", req.BotUsername))
		if tokErr != nil {
			partialErrors = append(partialErrors, "token issue failed: "+tokErr.Error())
		} else if tok != nil {
			tokenValue = tok.Token
			tokenExpiresAt = tok.ExpiresAt
			issuedTokenID = tok.Id
			p.trackBotTokenExpiry(tok, req.BotUsername, req.RequesterID, req.ID)
			req.TokenIssued = true
			_ = p.mutateBotIndex(req.BotUserID, func(e *botIndexEntry) error {
				if e == nil {
					return nil
				}
				e.HasToken = true
				return nil
			})
		}
	}

	var createdHooks []createdBotWebhook
	var stopErr error
	wantedHooks := req.Webhooks
	if req.WebhooksOriginally == 0 && len(wantedHooks) > 0 {
		req.WebhooksOriginally = len(wantedHooks)
	}
	if len(wantedHooks) > 0 && !req.DisableBot {
		if authToken == "" {
			partialErrors = append(partialErrors, "webhook extras were skipped because an admin session could not be created")
		} else {
			// Refuse to create hooks into channels the bot is not in (e.g. after
			// a remove on this ticket or a concurrent leave).
			var membershipBlocked []botWebhookSpec
			var eligible []botWebhookSpec
			for _, w := range wantedHooks {
				if _, memErr := p.API.GetChannelMember(w.ChannelID, req.BotUserID); memErr != nil {
					membershipBlocked = append(membershipBlocked, w)
					continue
				}
				eligible = append(eligible, w)
			}
			for _, w := range membershipBlocked {
				partialErrors = append(partialErrors, fmt.Sprintf("skipped webhook %s: bot is not a member of that channel", webhookSpecLabel(w)))
			}
			wantedHooks = eligible
			req.Webhooks = eligible
			if len(eligible) > 0 {
				tmp := &botRequest{Username: req.BotUsername, Webhooks: eligible, RequesterID: req.RequesterID, OwnerUserID: req.RequesterID}
				createdHooks, stopErr = p.provisionBotWebhooks(authToken, req.BotUserID, tmp, func(exerciseWebhook) bool { return true })
				if stopErr != nil {
					orig := req.WebhooksOriginally
					if orig == 0 {
						orig = len(eligible) + len(membershipBlocked)
					}
					doneBefore := orig - len(eligible)
					k := doneBefore + len(createdHooks)
					partialErrors = append(partialErrors, fmt.Sprintf("created %d of %d webhooks; stopped: %s", k, orig, stopErr.Error()))
				}
				if recErr := p.recordBotIndexWebhooks(req.BotUserID, createdHooks); recErr != nil {
					partialErrors = append(partialErrors, "bot index webhook IDs could not be saved: "+recErr.Error())
				}
			}
		}
	}

	if stopErr != nil && len(createdHooks) < len(wantedHooks) {
		remainder := wantedHooks[len(createdHooks):]
		parked := *req
		parked.MembershipApplied = req.MembershipApplied
		parked.TokenIssued = req.TokenIssued || tokenValue != ""
		parked.Webhooks = remainder
		if parked.WebhooksOriginally == 0 {
			parked.WebhooksOriginally = len(wantedHooks)
		}
		if saveErr := p.putPendingRequestKV(key, mustMarshalBotManageRequest(&parked)); saveErr != nil {
			partialErrors = append(partialErrors, "could not save remaining webhooks for retry — open a new update ticket for the rest")
		} else {
			orig := parked.WebhooksOriginally
			done := orig - len(remainder)
			failLabel := webhookSpecLabel(remainder[0])
			notice := func(clicked bool) string {
				return fmt.Sprintf("Created %d of %d webhooks; failed on %s: %s. Click Approve to retry the remainder — %s.",
					done, orig, escapeMarkdown(failLabel), escapeMarkdown(stopErr.Error()), retryText(clicked))
			}
			p.approveFailed(cards, fmt.Sprintf("@%s gave final approval for bot update @%s; created %d of %d webhooks", actingUser.Username, req.BotUsername, done, orig), stopErr)
			tokenValue, issuedTokenID, req.TokenIssued = p.deliverManageExtrasOrRevoke(req, tokenValue, tokenExpiresAt, issuedTokenID, createdHooks, &partialErrors)
			result := p.repaintCards(cards, key, notice(clickedPostID != ""),
				p.botManageRetryHeader(req.Exercise),
				p.botManageApprovalAttachmentWithNotice(&parked, requester, notice(true)))
			result.audited = true
			return result
		}
	}

	tokenValue, issuedTokenID, req.TokenIssued = p.deliverManageExtrasOrRevoke(req, tokenValue, tokenExpiresAt, issuedTokenID, createdHooks, &partialErrors)
	_ = issuedTokenID

	p.releasePending(pendingKindBotManage, req.RequesterID, req.ID)

	outcome := fmt.Sprintf("✅ Fully approved (security + system) for %s. Bot **@%s** updated.", requesterUsername(requester, req.RequesterID), req.BotUsername)
	event, problems := eventApproved, ""
	if len(partialErrors) > 0 {
		event, problems = eventApprovedPartial, "; "+escapeMarkdown(strings.Join(partialErrors, "; "))
		outcome = "⚠️ Fully approved with issues for " + requesterUsername(requester, req.RequesterID) + ". Bot **@" + req.BotUsername + "** updated" + problems + "."
	}
	p.decisionEvent(cards, event, fmt.Sprintf("@%s gave final approval; bot @%s updated for %s%s",
		actingUser.Username, req.BotUsername, requesterUsername(requester, req.RequesterID), problems), map[string]any{
		"bot_user_id":      req.BotUserID,
		"token_issued":     tokenValue != "" || req.TokenIssued,
		"webhooks_created": len(createdHooks),
		"disable_bot":      req.DisableBot,
		"problems":         partialErrors,
	})
	cardText := fmt.Sprintf("Fully approved (security + system). Bot **@%s** has been updated.", req.BotUsername)
	if len(partialErrors) > 0 {
		cardText = fmt.Sprintf("Fully approved with issues. Bot **@%s** was updated, but: %s", req.BotUsername, escapeMarkdown(strings.Join(partialErrors, "; ")))
	}
	result := p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Approved: true, ApproverUsername: actingUser.Username,
		CardTitle:  exerciseLabel(req.Exercise) + "Bot Update Request Approved",
		CardText:   cardText,
		StatusLine: outcome,
	})
	return result
}

// deliverManageExtrasOrRevoke opens the requester DM if needed and posts the
// token/webhook extras. When a newly issued token cannot be delivered, revoke
// only that token (leave prior tokens alone) and clear TokenIssued.
func (p *Plugin) deliverManageExtrasOrRevoke(
	req *botManageRequest,
	tokenValue string,
	tokenExpiresAt int64,
	issuedTokenID string,
	created []createdBotWebhook,
	partialErrors *[]string,
) (deliveredToken string, keptTokenID string, tokenIssued bool) {
	tokenIssued = req.TokenIssued
	deliveredToken = tokenValue
	keptTokenID = issuedTokenID
	if err := p.sendBotManageExtrasReply(req, tokenValue, tokenExpiresAt, created, *partialErrors); err != nil {
		*partialErrors = append(*partialErrors, "could not DM bot update details: "+err.Error())
		if tokenValue != "" && issuedTokenID != "" {
			if revErr := p.API.RevokeUserAccessToken(issuedTokenID); revErr != nil {
				*partialErrors = append(*partialErrors, "undelivered token could not be revoked: "+revErr.Error())
			} else {
				*partialErrors = append(*partialErrors, "undelivered access token was revoked; ask the requester to open a new update ticket for a token")
				deliveredToken = ""
				keptTokenID = ""
				tokenIssued = false
				req.TokenIssued = false
			}
		}
	}
	return deliveredToken, keptTokenID, tokenIssued
}

func (p *Plugin) sendBotManageExtrasReply(req *botManageRequest, tokenValue string, tokenExpiresAt int64, created []createdBotWebhook, partialErrors []string) error {
	tmp := &botRequest{
		ID: req.ID, RequesterID: req.RequesterID, Username: req.BotUsername,
		OwnerUserID: req.RequesterID, DMChannelID: req.DMChannelID, DMRootPostID: req.DMRootPostID,
	}
	p.ensureRequesterDM(tmp)
	if tmp.DMChannelID != "" {
		req.DMChannelID = tmp.DMChannelID
	}
	return p.sendBotExtrasReply(tmp, tokenValue, tokenExpiresAt, created, partialErrors)
}

// --- HTTP handlers ---

func (p *Plugin) handleOwnedBots(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if !p.getConfiguration().RequestEnabled(requestTypeBotManage) {
		writeJSON(w, []ownedBotDTO{})
		return
	}
	out, err := p.listOwnedBotsForUser(userID)
	if err != nil {
		p.API.LogError("failed to list owned bots", "error", err.Error())
		http.Error(w, "failed to list bots", http.StatusInternalServerError)
		return
	}
	if out == nil {
		out = []ownedBotDTO{}
	}
	writeJSON(w, out)
}

func (p *Plugin) handleBotMembershipChannels(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	botUserID := strings.TrimSpace(r.URL.Query().Get("bot_user_id"))
	if !model.IsValidId(botUserID) {
		http.Error(w, "bot_user_id required", http.StatusBadRequest)
		return
	}
	index, err := p.loadBotIndex(botUserID)
	if err != nil || index == nil || index.RetiredAt != 0 {
		http.Error(w, "bot not found", http.StatusNotFound)
		return
	}
	indexOwner := botIndexOwner(*index)
	if indexOwner != userID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	liveOwner, liveErr := p.liveBotOwnerID(botUserID, indexOwner)
	if liveErr != nil || liveOwner != userID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	channels, listErr := p.liveBotMembershipChannels(botUserID)
	if listErr != nil {
		p.API.LogWarn("failed to list bot membership channels", "bot_user_id", botUserID, "error", listErr.Error())
		http.Error(w, "failed to list channels", http.StatusInternalServerError)
		return
	}
	type channelDTO struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Type        string `json:"type"`
		TeamID      string `json:"team_id"`
	}
	out := make([]channelDTO, 0, len(channels))
	for _, c := range channels {
		out = append(out, channelDTO{
			ID: c.Id, Name: c.Name, DisplayName: c.DisplayName,
			Type: string(c.Type), TeamID: c.TeamId,
		})
	}
	writeJSON(w, out)
}

func (p *Plugin) handleSubmitBotManageWebapp(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if !p.getConfiguration().RequestEnabled(requestTypeBotManage) {
		writeJSON(w, map[string]string{"error": botManageRequestsDisabledMsg})
		return
	}
	var payload struct {
		BotUserID        string           `json:"bot_user_id"`
		IssueToken       bool             `json:"issue_token"`
		Webhooks         []botWebhookSpec `json:"webhooks"`
		JoinTeamIDs      []string         `json:"join_team_ids"`
		JoinChannelIDs   []string         `json:"join_channel_ids"`
		RemoveChannelIDs []string         `json:"remove_channel_ids"`
		HomeTeamID       string           `json:"home_team_id"`
		HomeChannelID    string           `json:"home_channel_id"`
		DisableBot       bool             `json:"disable_bot"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	msg, err := p.submitBotManageRequest(userID, botManageInput{
		BotUserID:        payload.BotUserID,
		IssueToken:       payload.IssueToken,
		Webhooks:         payload.Webhooks,
		JoinTeamIDs:      payload.JoinTeamIDs,
		JoinChannelIDs:   payload.JoinChannelIDs,
		RemoveChannelIDs: payload.RemoveChannelIDs,
		HomeTeamID:       payload.HomeTeamID,
		HomeChannelID:    payload.HomeChannelID,
		DisableBot:       payload.DisableBot,
	})
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, map[string]string{"message": msg})
}

func (p *Plugin) handleBotManageAction(w http.ResponseWriter, r *http.Request, approve bool) {
	p.handleTwoStepClick(w, r, approve, p.deciderFor(pendingKindBotManage))
}
