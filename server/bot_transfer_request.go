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
	kvBotTransferRequestPrefix = "bot_transfer_request_"

	botTransferRequestsDisabledMsg = "Bot transfer/retire requests are currently disabled by an administrator."

	// resumeAfterAssignBlockedMsg is shown to an approver who cannot close a
	// ticket whose approval already reached AssignBot. The record is the
	// only note that the bot may have moved, so Approve is the way out of
	// that state however old the ticket is — or a System Admin puts the bot
	// back by hand and Deny closes it as reconciled.
	resumeAfterAssignBlockedMsg = "An earlier approval may already have moved this bot, so the request can't be closed — click Approve to finish the handover. To abandon it instead, a System Admin has to put the ownership and the tokens back by hand (or delete the bot) and then Deny, which closes it as reconciled."

	// resumeAfterAssignWithdrawBlockedMsg is the same refusal for the
	// requester's Withdraw button, which has no Approve to offer.
	resumeAfterAssignWithdrawBlockedMsg = "An earlier approval may already have moved this bot, so this request can't be withdrawn — an approver has to finish the handover, or a System Admin has to put the bot back and close the request."
)

// botTransferRequest transfers an RH-managed bot to a new owner, or retires
// it. Because it changes integration ownership and credentials it routes to
// the bot approval channel and needs two-step approval (security + system),
// the same as a bot request. Bot-owned RH webhooks ride with the bot — there
// is no separate hook ownership change on transfer.
type botTransferRequest struct {
	ID          string `json:"id"`
	RequesterID string `json:"requester_id"`
	BotUserID   string `json:"bot_user_id"`
	BotUsername string `json:"bot_username"`
	// Action is transfer or retire.
	Action string `json:"action"`
	// NewOwnerUserID is required for transfer.
	NewOwnerUserID string `json:"new_owner_user_id,omitempty"`
	// Reason is voluntary / owner_deactivated / offboarding; free text in Note.
	Reason string `json:"reason,omitempty"`
	// RotateToken revokes tracked tokens and issues a fresh one to the new
	// owner (transfer) or just revokes them (retire).
	RotateToken bool   `json:"rotate_token,omitempty"`
	Note        string `json:"note,omitempty"`
	CreatedAt   int64  `json:"created_at,omitempty"`
	Exercise    bool   `json:"exercise,omitempty"`
	// ResumeAfterAssign marks a ticket whose approval already called
	// AssignBot and could not confirm the outcome. Ownership may have
	// moved, which makes every owner-based re-check refuse the retry, so
	// those checks are skipped and the remaining effects (index, rotation)
	// are picked up instead.
	ResumeAfterAssign bool `json:"resume_after_assign,omitempty"`
	// AssignAttempted marks a ticket whose AssignBot came back ambiguous —
	// a timeout, a 5xx, a dropped connection — while the owner read that
	// followed still showed the previous owner. Nothing says ownership
	// moved, so expiry, Deny and the nominate checks all stay in force;
	// but the call can still land afterwards, so an Approve that finds the
	// successor in place finishes the handover rather than refusing a
	// ticket that supposedly never started one.
	AssignAttempted bool `json:"assign_attempted,omitempty"`
	// PrevOwnerWasInactive is captured once before AssignBot: true when the
	// then-owner had DeleteAt != 0. Re-enable after transfer only when this
	// and BotDisabledAtCapture are both true. An admin-disabled bot with an
	// active owner stays disabled. Kept on the resume checkpoint so retries
	// use the same answer even after ownership has moved.
	PrevOwnerWasInactive bool `json:"prev_owner_was_inactive,omitempty"`
	// PrevOwnerInactiveRecorded marks that PrevOwnerWasInactive /
	// BotDisabledAtCapture were set. Absent on tickets filed before these
	// fields existed — those fail closed (no re-enable) rather than trusting
	// the requester-chosen Reason or the successor's status on resume.
	PrevOwnerInactiveRecorded bool `json:"prev_owner_inactive_recorded,omitempty"`
	// BotDisabledAtCapture is true when the bot already had DeleteAt != 0
	// at the same moment we recorded PrevOwnerWasInactive. A later disable
	// after AssignBot is not treated as owner-deactivation evidence.
	BotDisabledAtCapture bool `json:"bot_disabled_at_capture,omitempty"`
	// ReenableCompleted / ReenableRevokedCount survive a failed checkpoint
	// clear so a retry does not re-run EnableBot or mis-report token state.
	ReenableCompleted    bool `json:"reenable_completed,omitempty"`
	ReenableRevokedCount int  `json:"reenable_revoked_count,omitempty"`

	ApprovalPostID    string `json:"approval_post_id,omitempty"`
	ApprovalChannelID string `json:"approval_channel_id,omitempty"`
	DMRootPostID      string `json:"dm_root_post_id,omitempty"`
	DMChannelID       string `json:"dm_channel_id,omitempty"`

	twoStepState

	// attemptID names the fulfill attempt that holds the asset claim for
	// this run. It belongs to the attempt, not the ticket, so it is never
	// persisted.
	attemptID string
}

// botTransferInput carries the caller-supplied fields for a new bot
// transfer/retire request.
type botTransferInput struct {
	BotUserID      string
	Action         string
	NewOwnerUserID string
	Reason         string
	Note           string
	RotateToken    bool
	// RotateSet marks RotateToken as explicitly chosen, so the reason-based
	// default only applies when the caller left it unset.
	RotateSet bool
}

func transferActionLabel(action string) string {
	if action == transferActionRetire {
		return "Retire"
	}
	return "Transfer"
}

// transferActionPast is the past-tense verb for audit notes ("transferred",
// "retired"). Do not append "d" to transferActionLabel — that is not a valid
// past tense; use this helper instead.
func transferActionPast(action string) string {
	if action == transferActionRetire {
		return "retired"
	}
	return "transferred"
}

// submitBotTransferRequest validates the input and queues a bot
// transfer/retire for two-step approval.
func (p *Plugin) submitBotTransferRequest(requesterID string, in botTransferInput) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindBotTransfer, requesterID)
	defer sa.done(&submitErr)

	if !p.getConfiguration().RequestEnabled(requestTypeBotTransfer) {
		return "", errors.New(botTransferRequestsDisabledMsg)
	}
	requester, appErr := p.API.GetUser(requesterID)
	if appErr != nil || requester == nil {
		return "", errors.New("could not load your account; try again")
	}

	botUserID := strings.TrimSpace(in.BotUserID)
	index, err := p.loadBotIndex(botUserID)
	if err != nil {
		p.API.LogWarn("failed to load bot index for transfer", "bot_user_id", botUserID, "error", err.Error())
		return "", errors.New("could not look up that bot; try again")
	}
	if index == nil {
		return "", errors.New("that bot isn't managed by Request Hub, so it can't be transferred or retired here")
	}
	if index.RetiredAt != 0 {
		return "", errors.New("that bot has already been retired")
	}

	action := strings.TrimSpace(strings.ToLower(in.Action))
	switch action {
	case transferActionTransfer, transferActionRetire:
	default:
		return "", errors.New("pick Transfer or Retire")
	}

	indexOwner := botIndexOwner(*index)
	ownerID, liveErr := p.liveBotOwnerID(botUserID, indexOwner)
	if errors.Is(liveErr, errBotGone) {
		return "", errors.New("that bot no longer exists")
	}
	if liveErr != nil {
		p.API.LogWarn("failed to load live bot owner for transfer", "bot_user_id", botUserID, "error", liveErr.Error())
		return "", errors.New("could not verify the bot's current owner; try again")
	}
	asset := transferAsset{
		assetType: "bot", assetID: botUserID,
		ownerUserID: ownerID, requesterID: index.RequesterID, channelID: index.HomeChannelID,
	}
	if err = p.canNominateTransfer(requesterID, asset); err != nil {
		return "", err
	}

	ownerActive, ownerKnown := p.userActiveStatus(ownerID)
	if !ownerKnown {
		return "", errors.New("could not verify the current owner's account; try again")
	}
	reason, err := normalizeTransferReason(in.Reason, ownerActive)
	if err != nil {
		return "", err
	}
	note := strings.TrimSpace(in.Note)
	if err = checkTextLen("note", note, maxTransferNoteLen); err != nil {
		return "", err
	}

	newOwnerID := strings.TrimSpace(in.NewOwnerUserID)
	if action == transferActionTransfer {
		if err = p.checkTransferNewOwner(newOwnerID, transferNewOwnerOpts{
			currentOwnerID: ownerID, noun: "bot",
		}); err != nil {
			return "", err
		}
	} else {
		newOwnerID = ""
	}

	rotate := in.RotateToken
	if !in.RotateSet {
		rotate = rotateDefaultOn(reason)
	}
	if action == transferActionRetire {
		// Retire always revokes tracked tokens; model it as rotate-off so
		// no new token is issued.
		rotate = false
	}

	botUsername := index.Username
	if bot, botErr := p.API.GetBot(botUserID, true); botErr == nil && bot != nil && bot.Username != "" {
		botUsername = bot.Username
	}

	req := &botTransferRequest{
		ID:             model.NewId(),
		RequesterID:    requesterID,
		BotUserID:      botUserID,
		BotUsername:    botUsername,
		Action:         action,
		NewOwnerUserID: newOwnerID,
		Reason:         reason,
		RotateToken:    rotate,
		Note:           note,
		CreatedAt:      model.GetMillis(),
	}
	sa.built(req, requester)
	if held, holdErr := p.transferAssetPendingElsewhere(pendingKindBotTransfer, req.pendingKey(), ""); holdErr != nil {
		p.API.LogWarn("failed to check for existing bot transfer ticket", "bot_user_id", botUserID, "error", holdErr.Error())
		return "", errors.New("could not check for an existing transfer ticket; try again")
	} else if held {
		return "", duplicateRequestError(pendingKindBotTransfer, req.pendingKey())
	}
	// Store before claim so a concurrent submitter sees this request as live
	// and cannot treat an in-flight claim as stale.
	if err = p.reservePending(pendingKindBotTransfer, req.RequesterID, newPendingEntry(req), p.getConfiguration()); err != nil {
		return "", err
	}
	if err = p.storeBotTransferRequest(req); err != nil {
		p.releasePending(pendingKindBotTransfer, req.RequesterID, req.ID)
		p.API.LogError("failed to store bot transfer request", "error", err.Error())
		return "", errors.New("could not save your request; try again")
	}
	sa.markStored()
	if claimErr := p.claimTransferAsset(pendingKindBotTransfer, req.pendingKey(), req.ID); claimErr != nil {
		p.deletePendingRequestKV(kvBotTransferRequestPrefix + req.ID)
		p.releasePending(pendingKindBotTransfer, req.RequesterID, req.ID)
		return "", claimErr
	}
	rawBefore, snapErr := json.Marshal(req)
	if snapErr != nil {
		p.deletePendingRequestKV(kvBotTransferRequestPrefix + req.ID)
		p.releaseTransferTicketLease(req.transferLease(), req.RequesterID)
		return "", errors.Wrap(snapErr, "failed to snapshot bot transfer request")
	}

	approvalPostID, approvalChannelID, err := p.postBotTransferApprovalRequest(req, requester)
	if err != nil {
		p.deletePendingRequestKV(kvBotTransferRequestPrefix + req.ID)
		p.releaseTransferTicketLease(req.transferLease(), req.RequesterID)
		p.API.LogError("failed to post bot transfer request", "error", err.Error())
		return "", errors.New("could not send your request to the approvers; try again or contact a System Admin")
	}
	if approvalPostID == "" {
		p.resolveCardsIfHandled(pendingKindBotTransfer, req.ID)
	}
	req.ApprovalPostID = approvalPostID
	req.ApprovalChannelID = approvalChannelID

	req.DMRootPostID, req.DMChannelID = p.postTicketCreatedDM(req.RequesterID,
		p.botTransferApprovalAttachment(req, requester), ticketSubmittedIntro("bot "+strings.ToLower(transferActionLabel(action))+" request"), req.ID)

	p.persistTicketPosts(ticketPersist{
		KVKey: kvBotTransferRequestPrefix + req.ID, RawBefore: rawBefore, Record: req,
		RequestID: req.ID, Label: "bot transfer request",
		Thread: ticketThread{
			ApprovalPostID: approvalPostID, ApprovalChannelID: approvalChannelID,
			DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Kind: requestTypeBotTransfer,
		},
	})
	return fmt.Sprintf("Your request to %s bot @%s was submitted for approval. It needs a security approval and a system approval.",
		strings.ToLower(transferActionLabel(action)), req.BotUsername), nil
}

func (p *Plugin) postBotTransferApprovalRequest(req *botTransferRequest, requester *model.User) (postID, channelID string, err error) {
	ch := p.ensureBotApprovalChannel()
	go func() {
		defer p.logRecoveredPanic("two-step approver channel reconcile")
		p.reconcileTwoStepApproverChannels()
	}()
	return p.postApprovalAttachment(req.ID, p.botTransferApprovalAttachment(req, requester), p.botTransferApprovalHeader(req.Exercise), ch)
}

func (p *Plugin) botTransferApprovalHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, true) + "a bot transfer/retire request needs review (requires a security approval and a system approval)."
}

func (p *Plugin) botTransferProgressHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, false) + "a bot transfer/retire request needs review (requires a security approval and a system approval)."
}

func (p *Plugin) botTransferRetryHeader(exercise bool) string {
	return p.twoStepApprovalLead(exercise, false) + "a bot transfer/retire request needs review (a previous approval attempt failed)."
}

func (p *Plugin) botTransferApprovalAttachment(req *botTransferRequest, requester *model.User) *model.MessageAttachment {
	requester = requesterOrPlaceholder(requester, req.RequesterID)
	fields := []*model.MessageAttachmentField{
		{Title: "Requested by", Value: "@" + requester.Username, Short: true},
		{Title: "Action", Value: transferActionLabel(req.Action), Short: true},
		{Title: "Bot", Value: "@" + req.BotUsername, Short: true},
	}
	if req.Action == transferActionTransfer {
		fields = append(fields, &model.MessageAttachmentField{Title: "New owner", Value: p.mentionList([]string{req.NewOwnerUserID}), Short: true})
		rotate := "no"
		if req.RotateToken {
			rotate = "yes — a fresh token is issued to the new owner"
		}
		fields = append(fields, &model.MessageAttachmentField{Title: "Rotate token", Value: rotate, Short: true})
	}
	if req.Reason != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Reason", Value: escapeMarkdown(req.Reason), Short: true})
	}
	if req.Note != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Note", Value: escapeMarkdown(req.Note), Short: false})
	}
	fields = append(fields, &model.MessageAttachmentField{Title: "Approvals", Value: p.twoStepStatusValue(req.twoStepState), Short: false})

	text := "Bot-owned webhooks move with the bot; there's no separate hook ownership change."
	if req.Action == transferActionRetire {
		text = "Retire disables the bot and revokes its tracked tokens. Bot-owned webhooks may need manual cleanup when their IDs aren't recorded."
	}
	if req.Action == transferActionTransfer {
		if note := p.botTransferReenableCardNote(req); note != "" {
			text += "\n\n" + note
			fields = append(fields, &model.MessageAttachmentField{Title: "Disabled bot", Value: note, Short: false})
		}
	}
	siteURL := "/plugins/" + manifest.Id
	return &model.MessageAttachment{
		Title:   exerciseLabel(req.Exercise) + "Bot " + strings.ToLower(transferActionLabel(req.Action)) + " request",
		Color:   "#8B008B",
		Fields:  fields,
		Footer:  requestIDFooter(req.ID),
		Text:    text,
		Actions: p.botTransferApprovalActions(req.ID, siteURL),
	}
}

// recordBotTransferPrevOwnerInactive captures whether the current owner is
// inactive and whether the bot is already disabled, before AssignBot.
// Idempotent for resumes that already recorded it. Never infers from the
// successor after ownership has moved.
func (p *Plugin) recordBotTransferPrevOwnerInactive(req *botTransferRequest) {
	if req == nil || req.PrevOwnerInactiveRecorded {
		return
	}
	failClosed := func() {
		req.PrevOwnerWasInactive = false
		req.BotDisabledAtCapture = false
		req.PrevOwnerInactiveRecorded = true
	}
	// Resume / mid-handover: live owner may already be the successor.
	if req.ResumeAfterAssign {
		failClosed()
		return
	}
	ownerID, err := p.liveBotOwnerID(req.BotUserID, "")
	if err != nil || ownerID == "" {
		failClosed()
		return
	}
	if req.NewOwnerUserID != "" && ownerID == req.NewOwnerUserID {
		failClosed()
		return
	}
	active, known := p.userActiveStatus(ownerID)
	req.PrevOwnerWasInactive = known && !active
	bot, appErr := p.API.GetBot(req.BotUserID, true)
	req.BotDisabledAtCapture = appErr == nil && bot != nil && bot.DeleteAt != 0
	req.PrevOwnerInactiveRecorded = true
}

// botTransferReenableCardNote explains when approval will re-enable a disabled
// bot (previous owner inactive). Empty when the bot is active. Fail-closed
// wording when the previous owner cannot be confirmed — never claim
// "will re-enable" from an empty liveBotOwnerID (userActiveStatus("") is
// inactive+known).
func (p *Plugin) botTransferReenableCardNote(req *botTransferRequest) string {
	if req == nil || req.Action != transferActionTransfer {
		return ""
	}
	bot, appErr := p.API.GetBot(req.BotUserID, true)
	if appErr != nil || bot == nil || bot.DeleteAt == 0 {
		return ""
	}
	const leaveKnown = "This bot is disabled; approval will leave it disabled (it was not disabled by owner deactivation). A System Admin can enable it under Integrations → Bot Accounts if that is intentional."
	const leaveUnknown = "This bot is disabled; approval will leave it disabled because previous-owner activity could not be confirmed. A System Admin can revoke previous-owner tokens and enable it under Integrations → Bot Accounts if that is intentional."
	const willReenable = "This bot is disabled because its owner is inactive; approval will re-enable it after previous-owner tokens are revoked."

	if req.PrevOwnerInactiveRecorded {
		if req.PrevOwnerWasInactive && req.BotDisabledAtCapture {
			return willReenable
		}
		return leaveKnown
	}
	if req.ResumeAfterAssign {
		return leaveUnknown
	}
	// Not yet captured: infer from live previous owner for the card.
	ownerID, err := p.liveBotOwnerID(req.BotUserID, "")
	if err != nil || ownerID == "" || (req.NewOwnerUserID != "" && ownerID == req.NewOwnerUserID) {
		return leaveUnknown
	}
	active, known := p.userActiveStatus(ownerID)
	if known && !active {
		return willReenable
	}
	if !known {
		return leaveUnknown
	}
	return leaveKnown
}

func (p *Plugin) botTransferApprovalAttachmentWithTitledNotice(req *botTransferRequest, requester *model.User, title, notice string) *model.MessageAttachment {
	att := p.botTransferApprovalAttachment(req, requester)
	att.Color = "#D24B4E"
	if title == "" {
		title = "⚠️ Action needed"
	}
	att.Fields = append([]*model.MessageAttachmentField{{Title: title, Value: notice, Short: false}}, att.Fields...)
	return att
}

func (p *Plugin) botTransferApprovalActions(requestID, siteURL string) []*model.PostAction {
	return []*model.PostAction{
		{
			Id: "approve", Name: approveButtonLabel, Type: model.PostActionTypeButton, Style: "primary",
			Integration: &model.PostActionIntegration{URL: siteURL + routeApproveBotTransfer, Context: map[string]any{actionContextRequestID: requestID}},
		},
		{
			Id: "deny", Name: "Deny", Type: model.PostActionTypeButton, Style: "danger",
			Integration: &model.PostActionIntegration{URL: siteURL + routeDenyBotTransfer, Context: map[string]any{actionContextRequestID: requestID}},
		},
	}
}

func (p *Plugin) storeBotTransferRequest(req *botTransferRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return errors.Wrap(err, "failed to marshal bot transfer request")
	}
	if err := p.putPendingRequestKV(kvBotTransferRequestPrefix+req.ID, data); err != nil {
		return errors.Wrap(err, "failed to store bot transfer request")
	}
	return nil
}

func (p *Plugin) loadBotTransferRequest(id string) (*botTransferRequest, []byte, error) {
	data, appErr := p.API.KVGet(kvBotTransferRequestPrefix + id)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load bot transfer request")
	}
	if data == nil {
		return nil, nil, nil
	}
	var req botTransferRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, nil, errors.Wrap(err, "failed to unmarshal bot transfer request")
	}
	return &req, data, nil
}

// decideBotTransferRequest approves or denies a bot transfer/retire through
// the two-step engine. On final approval it carries out the transfer or
// retire with the approving admin's session.
func (p *Plugin) decideBotTransferRequest(actingUserID, requestID, clickedPostID string, approve bool) decisionResult {
	actingUser, appErr := p.API.GetUser(actingUserID)
	if appErr != nil {
		return decisionResult{Reply: "Could not verify your identity."}
	}
	key := kvBotTransferRequestPrefix + requestID
	req, rawReq, err := p.loadBotTransferRequest(requestID)
	if err != nil {
		p.API.LogError("failed to load bot transfer request", "error", err.Error())
		return decisionResult{Reply: "Could not load that request."}
	}
	if req == nil {
		return decisionResult{Reply: alreadyHandledText}
	}
	if msg := p.decisionRefusal(clickedPostID, req.ApprovalPostID, req.ID, requestTypeBotTransfer, approve); msg != "" {
		return decisionResult{Reply: msg}
	}

	p.refreshTicketThread(ticketThread{
		RequestID: req.ID, ApprovalPostID: req.ApprovalPostID, ApprovalChannelID: req.ApprovalChannelID,
		DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID, Kind: requestTypeBotTransfer,
	})

	canSec, canSys := p.twoStepPools(actingUser, "bot transfer")
	requester, _ := p.API.GetUser(req.RequesterID)
	cards := newDecisionCards(req.ID, clickedPostID, req.ApprovalPostID).
		withSubject(pendingKindBotTransfer, req.RequesterID, actingUser, req, req.Exercise)

	verb := strings.ToLower(transferActionLabel(req.Action))
	// Expiring deletes the record, which is the only note that an earlier
	// approval already called AssignBot. Approve is the way out of that
	// state, so it is let through however old the ticket is; Deny is
	// refused below, whatever the ticket's age.
	expired := (canSec || canSys) && requestExpired(req.CreatedAt, p.getConfiguration().ExpiryDays(), model.GetMillis())
	if expired && req.AssignAttempted {
		// Expiring deletes the only record of an ambiguous AssignBot. The
		// call can land after the owner read that followed it, so check
		// the bot before the record goes.
		if _, msg := p.checkBotTransferReconciled(req); msg != "" {
			return decisionResult{Reply: msg}
		}
	}
	if days := p.getConfiguration().ExpiryDays(); expired && !req.ResumeAfterAssign {
		return p.expireRequest(cards, expiredRequest{
			kvKey: key, raw: rawReq, kind: pendingKindBotTransfer, requestID: req.ID, requesterID: req.RequesterID,
			dmRootID: req.DMRootPostID, dmChannelID: req.DMChannelID, days: days,
			transferAssetKey: req.pendingKey(),
			cardTitle:        "Bot " + transferActionLabel(req.Action) + " Request Expired",
			cardText:         fmt.Sprintf("Your request to %s bot **@%s** expired before it was reviewed. Submit it again if you still need it.", verb, req.BotUsername),
			audit: fmt.Sprintf("@%s closed the request to %s bot @%s from %s, which was not reviewed within %d days",
				actingUser.Username, verb, req.BotUsername, requesterUsername(requester, req.RequesterID), days),
		})
	}

	if !approve {
		if !canSec && !canSys {
			return decisionResult{Reply: "You don't have permission to deny this request."}
		}
		// The ticket is the only record that an approval already reached
		// AssignBot, so denying it at any age loses track of a bot that may
		// already belong to the successor. A System Admin who has put the
		// bot back — or removed it — closes it through the reconcile path
		// instead; everyone else is sent to Approve.
		if req.ResumeAfterAssign {
			if !actingUser.IsSystemAdmin() {
				return decisionResult{Reply: resumeAfterAssignBlockedMsg}
			}
			state, msg := p.checkBotTransferReconciled(req)
			if msg != "" {
				return decisionResult{Reply: msg}
			}
			return p.closeReconciledBotTransfer(req, actingUser, requester, cards, rawReq, key, state)
		}
		// An ambiguous AssignBot can still land after the owner read that
		// followed it, so a Deny checks once more before it throws the only
		// record of the attempt away.
		if req.AssignAttempted {
			if _, msg := p.checkBotTransferReconciled(req); msg != "" {
				return decisionResult{Reply: msg}
			}
		}
		if res, ok := p.claimRecord(key, rawReq, cards, "bot transfer request"); !ok {
			return res
		}
		p.releaseTransferTicketLease(req.transferLease(), req.RequesterID)
		outcome := fmt.Sprintf("❌ Denied by @%s. Bot **@%s** %s.", actingUser.Username, req.BotUsername, verb)
		p.decisionEvent(cards, eventDenied, fmt.Sprintf("@%s denied the request to %s bot @%s", actingUser.Username, verb, req.BotUsername), nil)
		return p.finish(cards, "", outcome, ticketClose{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Approved: false, ApproverUsername: actingUser.Username,
			CardTitle:  "Bot " + transferActionLabel(req.Action) + " Request Denied",
			CardText:   fmt.Sprintf("Denied by @%s. The request to %s bot **@%s** was not approved.", actingUser.Username, verb, req.BotUsername),
			StatusLine: outcome,
		})
	}

	step, fill, reason := planApproval(req.twoStepState, canSec, canSys, actingUser.Id, req.RequesterID)
	if !fill {
		return twoStepBlocked(cards, actingUser.Username, reason, p.botTransferProgressHeader(req.Exercise), func(title, notice string) *model.MessageAttachment {
			cardRequester := requester
			if cardRequester == nil {
				cardRequester = &model.User{Username: requesterUsername(nil, req.RequesterID)}
			}
			return p.botTransferApprovalAttachmentWithTitledNotice(req, cardRequester, title, notice)
		})
	}

	if msg := p.botTransferApprovalBlockerFor(req, actingUser.Id); msg != "" {
		return decisionResult{Reply: msg}
	}

	newState := p.applyTwoStepApproval(req.twoStepState, step, actingUser, model.GetMillis())
	if !newState.complete() {
		newReq := *req
		newReq.twoStepState = newState
		return p.recordFirstApproval(cards, key, rawReq, &newReq, step, ticketProgress{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Title: "Bot " + transferActionLabel(req.Action) + " Request Update",
			Text:  fmt.Sprintf("Your request to %s bot **@%s** received the %s approval; awaiting the other approval.", verb, req.BotUsername, step),
		}, p.botTransferProgressHeader(req.Exercise), func() *model.MessageAttachment {
			return p.botTransferApprovalAttachment(&newReq, requesterOrPlaceholder(requester, req.RequesterID))
		})
	}

	res, attemptID, ok := p.claimTransferForFulfill(pendingKindBotTransfer, req.pendingKey(), req.ID, key, rawReq, cards, "bot transfer request")
	if !ok {
		return res
	}
	req.attemptID = attemptID
	// Keep the pending reservation until fulfill succeeds so MaxPending and
	// restore-after-failure stay consistent (release happens in fulfill*).
	return p.fulfillBotTransferRequest(req, actingUser, requester, cards, rawReq, key)
}

// botTransferReconcileState is the asset state behind a ticket whose
// approval may already have moved the bot.
type botTransferReconcileState struct {
	// botGone is true when the bot no longer exists at all.
	botGone bool
	// ownerUserID is the bot's live owner when it still exists.
	ownerUserID string
}

// checkBotTransferReconciled reads the bot a part-finished handover left
// behind. msg is the refusal when the ticket must not be closed yet: it is
// the only note that the bot may have moved, so it is thrown away only on
// evidence that nothing is left half-done — the bot is gone, or it does not
// belong to the successor.
func (p *Plugin) checkBotTransferReconciled(req *botTransferRequest) (state botTransferReconcileState, msg string) {
	owner, err := p.liveBotOwnerID(req.BotUserID, "")
	switch {
	case errors.Is(err, errBotGone):
		return botTransferReconcileState{botGone: true}, ""
	case err != nil:
		return state, fmt.Sprintf("Could not check who owns bot @%s now, so this request can't be closed yet — try again.", req.BotUsername)
	case req.Action == transferActionTransfer && owner != "" && owner == req.NewOwnerUserID:
		return state, fmt.Sprintf("Bot @%s already belongs to %s, so closing this request would lose track of the handover — click Approve to finish it, or move the bot back and revoke the tokens you don't want live, then Deny again.",
			req.BotUsername, p.mentionList([]string{req.NewOwnerUserID}))
	default:
		return botTransferReconcileState{ownerUserID: owner}, ""
	}
}

// closeReconciledBotTransfer closes a handover a System Admin has put right
// by hand. Nothing is left for Approve to finish, so the ticket and the
// asset claim go together — which is what lets a fresh request be filed
// against the bot.
func (p *Plugin) closeReconciledBotTransfer(req *botTransferRequest, actingUser, requester *model.User, cards decisionCards, rawReq []byte, key string, state botTransferReconcileState) decisionResult {
	if res, ok := p.claimRecord(key, rawReq, cards, "bot transfer request"); !ok {
		return res
	}
	p.releaseTransferTicketLease(req.transferLease(), req.RequesterID)
	verb := strings.ToLower(transferActionLabel(req.Action))
	found := fmt.Sprintf("bot @%s belongs to %s", req.BotUsername, p.mentionList([]string{state.ownerUserID}))
	if state.botGone {
		found = fmt.Sprintf("bot @%s no longer exists", req.BotUsername)
	}
	p.decisionEvent(cards, eventReconciled,
		fmt.Sprintf("@%s closed the request to %s bot @%s from %s after reconciling it by hand: %s",
			actingUser.Username, verb, req.BotUsername, requesterUsername(requester, req.RequesterID), found),
		map[string]any{
			"bot_user_id": req.BotUserID, "action": req.Action,
			"bot_gone": state.botGone, "live_owner_id": state.ownerUserID,
			"new_owner_id": req.NewOwnerUserID,
		})
	outcome := fmt.Sprintf("🧹 Closed by @%s after reconciling: %s.", actingUser.Username, found)
	return p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Reconciled: true, ApproverUsername: actingUser.Username,
		CardTitle:   "Bot " + transferActionLabel(req.Action) + " Request Closed",
		CardText:    fmt.Sprintf("A System Admin closed your request to %s bot **@%s** after putting the bot back by hand. Submit it again if you still need it.", verb, req.BotUsername),
		StatusLine:  outcome,
		ThreadReply: fmt.Sprintf("🧹 **Closed** by @%s after reconciling the bot by hand.", actingUser.Username),
	})
}

// botTransferApprovalBlocker re-checks before final approval that a transfer
// still has a valid new owner, that the bot still exists, and that the
// nominator ACL still holds against the live index owner.
//
// recovery is true when this approval is finishing a handover whose
// AssignBot already landed. Owner-based checks are skipped then — every one
// of them would refuse the attempt that has to finish the index row and the
// token rotation. A ticket only carrying AssignAttempted keeps every check
// unless the bot really is the successor's: nothing says ownership moved,
// so nothing may be waved through on the strength of the attempt alone.
func (p *Plugin) botTransferApprovalBlocker(req *botTransferRequest) (msg string, recovery bool) {
	if _, appErr := p.API.GetBot(req.BotUserID, true); appErr != nil {
		return fmt.Sprintf("Bot @%s no longer exists. Deny this request instead.", req.BotUsername), false
	}
	index, indexErr := p.loadBotIndex(req.BotUserID)
	if indexErr != nil {
		return "Could not re-check bot ownership; try Approve again.", false
	}
	if index == nil || index.RetiredAt != 0 {
		return fmt.Sprintf("Bot @%s is no longer managed (or was retired). Deny this request instead.", req.BotUsername), false
	}
	indexOwner := botIndexOwner(*index)
	ownerID, liveErr := p.liveBotOwnerID(req.BotUserID, indexOwner)
	if liveErr != nil {
		if !req.ResumeAfterAssign {
			return "Could not re-check the bot's current owner; try Approve again.", false
		}
		// A resume still has the index row and the rotation to finish, but
		// who owns the bot now is unknown — fall back to the index row so
		// the nominate ACL is re-checked rather than skipped.
		ownerID = indexOwner
	}
	if req.Action == transferActionTransfer && ownerID != "" && ownerID == req.NewOwnerUserID {
		// A retry of an approval that got as far as AssignBot: the bot
		// already belongs to the successor, so finish the rest. An
		// ambiguous AssignBot counts here too — the call landed after the
		// owner read that followed it.
		if req.ResumeAfterAssign || req.AssignAttempted {
			return "", true
		}
		// No approval of this ticket ever reached AssignBot, so the bot was
		// handed over outside Request Hub. Waving the ACL through here
		// would let a ticket nobody re-checked rotate the bot's tokens.
		return fmt.Sprintf("Bot @%s already belongs to the new owner, and this request never started the handover. Deny it, and submit a new request if the bot still needs changing.", req.BotUsername), false
	}
	asset := transferAsset{
		assetType: "bot", assetID: req.BotUserID,
		ownerUserID: ownerID, requesterID: index.RequesterID, channelID: index.HomeChannelID,
	}
	if err := p.canNominateTransfer(req.RequesterID, asset); err != nil {
		return "The requester can no longer transfer or retire this bot (" + err.Error() + "). Deny this request instead.", false
	}
	if req.Action == transferActionTransfer {
		if err := p.checkTransferNewOwner(req.NewOwnerUserID, transferNewOwnerOpts{
			currentOwnerID: ownerID, actingUserID: "", noun: "bot",
		}); err != nil {
			return err.Error() + " Deny this request, or ask for a new one with a valid owner.", false
		}
	}
	return "", false
}

// botTransferApprovalBlockerFor adds approve-time checks that need the actor
// (e.g. cannot approve a transfer that names yourself as the new owner).
func (p *Plugin) botTransferApprovalBlockerFor(req *botTransferRequest, actingUserID string) string {
	msg, recovery := p.botTransferApprovalBlocker(req)
	if msg != "" {
		return msg
	}
	if req.Action != transferActionTransfer {
		return ""
	}
	if recovery {
		// The bot is already the successor's. Refusing now because they
		// have been deactivated since would leave the previous owner's
		// tokens live on a bot they no longer own, so this approval goes
		// through and the rotation declines to issue a new secret instead.
		if req.NewOwnerUserID == actingUserID {
			return "You can't approve a transfer that names you as the new owner — ask another approver."
		}
		return ""
	}
	if err := p.checkTransferNewOwner(req.NewOwnerUserID, transferNewOwnerOpts{
		currentOwnerID: "", actingUserID: actingUserID, noun: "bot",
	}); err != nil {
		return err.Error() + " Deny this request, or ask for a new one with a valid owner."
	}
	return ""
}

// fulfillBotTransferRequest carries out a fully approved bot transfer or
// retire with the approving admin's session.
func (p *Plugin) fulfillBotTransferRequest(req *botTransferRequest, actingUser, requester *model.User, cards decisionCards, rawReq []byte, key string) decisionResult {
	var partialErrors []string
	lease := req.transferLease()

	if req.Action == transferActionRetire {
		// Disable first so the bot stops acting before token revoke races.
		if disErr := p.disableBot(req.BotUserID, actingUser.Id); disErr != nil {
			return p.restoreBotTransferAfterFailure(req, actingUser, requester, cards, rawReq, key, disErr)
		}
		revoked, revErr := p.revokeBotTokens(req.BotUserID, actingUser.Id, lease)
		if revErr != nil {
			partialErrors = append(partialErrors, "revoking bot tokens failed: "+revErr.Error())
		}
		// A retired bot that owned webhooks needs a look afterwards, but
		// that is a follow-up rather than something that went wrong: as a
		// partial error it turned every clean retire into "with issues".
		followUp := ""
		if index, loadErr := p.loadBotIndex(req.BotUserID); loadErr != nil {
			partialErrors = append(partialErrors, "bot index could not be loaded after retire: "+loadErr.Error()+" — bot-owned webhooks may need manual cleanup")
		} else if index != nil && len(index.Webhooks) > 0 {
			partialErrors = append(partialErrors, p.deleteBotIndexedWebhooks(req.BotUserID, actingUser.Id, nil)...)
		} else if index != nil && (index.HasIncomingWebhook || index.HasOutgoingWebhook) {
			followUp = " Any webhooks this bot owned have to be deleted by hand — their hook IDs aren't recorded in the bot index."
		}
		if idxErr := p.retireBotIndex(req.BotUserID); idxErr != nil {
			partialErrors = append(partialErrors, "bot index could not be marked retired: "+idxErr.Error())
		}
		p.releaseTransferTicketLease(req.transferLease(), req.RequesterID)
		outcome := fmt.Sprintf("✅ Fully approved (security + system). Bot **@%s** retired.", req.BotUsername)
		cardText := fmt.Sprintf("Fully approved. Bot **@%s** has been disabled and its tokens revoked.", req.BotUsername) + followUp
		if len(partialErrors) > 0 {
			outcome = fmt.Sprintf("⚠️ Fully approved with issues. Bot **@%s** retired.", req.BotUsername)
			cardText = fmt.Sprintf("Fully approved with issues. Bot **@%s** was disabled, but: %s.", req.BotUsername, escapeMarkdown(strings.Join(partialErrors, "; "))) + followUp
		}
		p.auditTransferApproved(cards, req, actingUser, requester, revoked, 0, false, partialErrors, false)
		return p.finish(cards, "", outcome, ticketClose{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Approved: true, ApproverUsername: actingUser.Username,
			CardTitle:  "Bot Retire Approved",
			CardText:   cardText,
			StatusLine: outcome,
		})
	}

	// Capture previous-owner activity before AssignBot so a resume still knows
	// whether re-enable is safe (admin-disabled bots must stay disabled).
	p.recordBotTransferPrevOwnerInactive(req)

	// Transfer. AssignBot is idempotent, so a resumed ticket runs it again
	// rather than trusting a marker that only says the call was attempted.
	if assignErr := p.assignBot(req.BotUserID, req.NewOwnerUserID, actingUser.Id); assignErr != nil {
		// A lost REST response looks like a failure even though the server
		// applied the change. Only unwind when the owner has not moved.
		owner, ownerErr := p.liveBotOwnerID(req.BotUserID, "")
		switch {
		case ownerErr != nil:
			// Whether ownership moved is unknown. Putting the ticket back
			// unmarked would hand the retry to blockers that refuse a bot
			// already owned by the successor, so record the attempt.
			resume := *req
			resume.ResumeAfterAssign = true
			return p.restoreBotTransferAfterFailure(&resume, actingUser, requester, cards,
				p.botTransferRecordBytes(&resume, rawReq), key, assignErr)
		case owner != req.NewOwnerUserID && serverRefused(assignErr):
			// The server turned the call down, so ownership cannot have
			// moved and the ticket goes back as it was.
			return p.restoreBotTransferAfterFailure(req, actingUser, requester, cards, rawReq, key, assignErr)
		case owner != req.NewOwnerUserID:
			// A timeout, a 5xx or a dropped connection: the owner reads as
			// the previous one, but the call can still land, and the read
			// itself can be answered by a replica that has not caught up.
			// Mark the attempt so a later Approve that finds the successor
			// in place finishes the handover instead of refusing a ticket
			// that supposedly never started one. Ownership has not moved as
			// far as anyone can tell, so expiry, Deny and the nominate
			// checks all stay in force.
			attempted := *req
			attempted.AssignAttempted = true
			return p.restoreBotTransferAfterFailure(&attempted, actingUser, requester, cards,
				p.botTransferRecordBytes(&attempted, rawReq), key, assignErr)
		default:
			partialErrors = append(partialErrors, "the reassign call reported an error ("+assignErr.Error()+") but the bot already belongs to the new owner")
		}
	}

	// The bot is the successor's now, and claiming the approval deleted the
	// pending record. Until the index row and the tokens are done this
	// checkpoint is the only thing that says a handover is half-finished,
	// so it goes in before either of them: a crash in between otherwise
	// leaves the previous owner's tokens live on a bot that is no longer
	// theirs, with no ticket for anyone to finish.
	resume := *req
	resume.ResumeAfterAssign = true
	resume.AssignAttempted = false
	resumeRaw, resumeErr := p.writeTransferCheckpoint(resume.transferLease(), key, nil, &resume)
	if resumeErr != nil {
		return p.restoreBotTransferAfterFailure(&resume, actingUser, requester, cards,
			p.botTransferRecordBytes(&resume, rawReq), key,
			errors.Wrap(resumeErr, "the bot was reassigned but the handover could not be recorded; retry Approve to finish the index row and the token rotation"))
	}

	// Owner deactivation disables owned bots (DeleteAt). AssignBot keeps
	// that flag. Re-enable only when the bot was already disabled at capture
	// and the previous owner was inactive then — not for admin-disabled bots
	// or a disable that appeared after AssignBot.
	// Revoke first; never EnableBot when revoke failed.
	var tokenExpiresAt int64
	// Keep any prior revoke count across retries even when EnableBot failed
	// (ReenableCompleted still false) so voluntary rotation does not claim
	// previous-owner tokens were left working.
	revoked := req.ReenableRevokedCount
	rotated := false
	reenabled := req.ReenableCompleted
	bot, botErr := p.API.GetBot(req.BotUserID, true)
	switch {
	case reenabled:
		// Retry after a failed checkpoint clear: keep prior re-enable result.
	case botErr != nil:
		partialErrors = append(partialErrors, "could not check whether bot needs re-enable after transfer: "+botErr.Error()+
			" — if the bot is disabled, enable it under Integrations → Bot Accounts after confirming tokens")
	case bot != nil && bot.DeleteAt != 0:
		if !req.PrevOwnerInactiveRecorded || !req.PrevOwnerWasInactive || !req.BotDisabledAtCapture {
			const revokeBeforeEnable = " — revoke the previous owner's tokens before enabling under Integrations → Bot Accounts if that is intentional"
			switch {
			case !req.PrevOwnerInactiveRecorded:
				partialErrors = append(partialErrors, "bot left disabled: previous-owner activity was not recorded before transfer"+revokeBeforeEnable)
			case !req.PrevOwnerWasInactive && req.BotDisabledAtCapture:
				// Active previous owner + disabled at capture: admin-disabled (or similar).
				partialErrors = append(partialErrors, "bot left disabled: previous owner was active at approval"+revokeBeforeEnable)
			default:
				// Fail-closed capture (resume / owner already successor) or unknown.
				partialErrors = append(partialErrors, "bot left disabled: could not confirm it was disabled by owner deactivation"+revokeBeforeEnable)
			}
			break
		}
		n, revErr := p.revokeBotTokens(req.BotUserID, actingUser.Id, lease)
		revoked += n
		resume.ReenableRevokedCount = revoked
		if revErr != nil {
			partialErrors = append(partialErrors, "bot left disabled: revoking previous-owner tokens failed: "+revErr.Error()+
				" — revoke remaining tokens, then enable under Integrations → Bot Accounts")
			if raw, err := p.writeTransferCheckpoint(resume.transferLease(), key, resumeRaw, &resume); err == nil {
				resumeRaw = raw
			}
			break
		}
		active, known := p.userActiveStatus(req.NewOwnerUserID)
		switch {
		case !known:
			partialErrors = append(partialErrors, "bot left disabled: could not confirm the new owner is active — enable under Integrations → Bot Accounts once they are")
			if raw, err := p.writeTransferCheckpoint(resume.transferLease(), key, resumeRaw, &resume); err == nil {
				resumeRaw = raw
			}
		case !active:
			partialErrors = append(partialErrors, "bot left disabled because the new owner's account is deactivated — enable under Integrations → Bot Accounts once an active owner holds it")
			if raw, err := p.writeTransferCheckpoint(resume.transferLease(), key, resumeRaw, &resume); err == nil {
				resumeRaw = raw
			}
		default:
			if enableErr := p.enableBot(req.BotUserID, actingUser.Id); enableErr != nil {
				partialErrors = append(partialErrors, "bot could not be re-enabled after transfer: "+enableErr.Error()+
					" — enable it under Integrations → Bot Accounts")
				if raw, err := p.writeTransferCheckpoint(resume.transferLease(), key, resumeRaw, &resume); err == nil {
					resumeRaw = raw
				}
			} else {
				reenabled = true
				resume.ReenableCompleted = true
				resume.ReenableRevokedCount = revoked
				if raw, err := p.writeTransferCheckpoint(resume.transferLease(), key, resumeRaw, &resume); err == nil {
					resumeRaw = raw
				}
			}
		}
	}

	if idxErr := p.updateBotIndexOwner(req.BotUserID, req.NewOwnerUserID); idxErr != nil {
		partialErrors = append(partialErrors, "bot index owner could not be updated: "+idxErr.Error()+" — transfer rights may still show the previous owner")
	}

	if req.RotateToken {
		rotation := p.rotateBotTokenForTransfer(req, actingUser.Id, lease, revoked)
		revoked += rotation.revoked
		rotated, tokenExpiresAt = rotation.rotated, rotation.expiresAt
		partialErrors = append(partialErrors, rotation.partialErrors...)
	}

	// Everything is done, so the checkpoint goes. A checkpoint left behind
	// is an open ticket naming a handover nothing resolves, so the ticket
	// is not closed as approved until it is gone.
	if clearErr := p.clearTransferCheckpoint(key, resumeRaw); clearErr != nil {
		resume.ReenableCompleted = reenabled
		resume.ReenableRevokedCount = revoked
		failRaw := p.botTransferRecordBytes(&resume, resumeRaw)
		if raw, err := p.writeTransferCheckpoint(resume.transferLease(), key, resumeRaw, &resume); err == nil {
			failRaw = raw
		}
		return p.restoreBotTransferAfterFailure(&resume, actingUser, requester, cards, failRaw, key,
			errors.Wrap(clearErr, "the handover finished but its checkpoint could not be cleared; retry Approve to close the request"))
	}

	p.releaseTransferTicketLease(req.transferLease(), req.RequesterID)
	outcome := fmt.Sprintf("✅ Fully approved (security + system). Bot **@%s** transferred to %s.",
		req.BotUsername, p.mentionList([]string{req.NewOwnerUserID}))
	cardText := fmt.Sprintf("Fully approved. Bot **@%s** now belongs to %s.", req.BotUsername, p.mentionList([]string{req.NewOwnerUserID}))
	if len(partialErrors) > 0 {
		outcome = fmt.Sprintf("⚠️ Fully approved with issues. Bot **@%s** transferred to %s.",
			req.BotUsername, p.mentionList([]string{req.NewOwnerUserID}))
		cardText = fmt.Sprintf("Fully approved with issues. Bot **@%s** transferred to %s, but: %s.",
			req.BotUsername, p.mentionList([]string{req.NewOwnerUserID}), escapeMarkdown(strings.Join(partialErrors, "; ")))
	}
	if reenabled {
		outcome += " The bot was re-enabled after previous-owner deactivation."
		cardText += " The bot was re-enabled after previous-owner deactivation."
	}
	p.auditTransferApproved(cards, req, actingUser, requester, revoked, tokenExpiresAt, rotated, partialErrors, reenabled)
	return p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Approved: true, ApproverUsername: actingUser.Username,
		CardTitle:  "Bot Transfer Approved",
		CardText:   cardText,
		StatusLine: outcome,
	})
}

// transferLease names this ticket's per-asset claim, which long side
// effects renew while they run.
func (req *botTransferRequest) transferLease() transferLease {
	return transferLease{
		kind: pendingKindBotTransfer, assetKey: req.pendingKey(),
		requestID: req.ID, attemptID: req.attemptID,
	}
}

// botTransferRecordBytes marshals the ticket as it stands now, falling back
// to the bytes this approval started from.
func (p *Plugin) botTransferRecordBytes(req *botTransferRequest, fallback []byte) []byte {
	raw, err := json.Marshal(req)
	if err != nil {
		p.API.LogError("failed to record bot transfer resume state", "request_id", req.ID, "error", err.Error())
		return fallback
	}
	return raw
}

// botTokenRotation is what a transfer's token rotation ended up doing.
type botTokenRotation struct {
	revoked       int
	expiresAt     int64
	rotated       bool
	partialErrors []string
}

// rotateBotTokenForTransfer issues the successor's replacement token and
// retires the ones the bot already had. A voluntary handover hands the new
// secret over first: if the replacement cannot be issued or its DM fails,
// the previous owner's tokens are left working and only the undelivered
// replacement is revoked. An offboarding or owner-deactivated handover
// revokes first — and revokes even when no replacement could be issued —
// because cutting the previous owner off is the point of the rotation.
func (p *Plugin) rotateBotTokenForTransfer(req *botTransferRequest, actingUserID string, lease transferLease, alreadyRevoked int) botTokenRotation {
	var out botTokenRotation
	// A recovery approval runs after the bot has already moved, and the
	// successor may have been deactivated in between. Cutting the previous
	// owner off is still right; handing a live secret to a disabled account
	// is not.
	if active, known := p.userActiveStatus(req.NewOwnerUserID); known && !active {
		return p.revokeWithoutReplacement(req, actingUserID, lease)
	}
	issued, issueErr := p.issueReplacementBotToken(req.BotUserID, req.BotUsername, req.NewOwnerUserID, actingUserID, req.ID)
	if issueErr != nil {
		if req.Reason == transferReasonVoluntary {
			// Re-enable may already have revoked previous-owner tokens.
			if alreadyRevoked > 0 {
				out.partialErrors = append(out.partialErrors, "token rotation failed: "+issueErr.Error()+
					" — previous-owner tokens were already revoked; issue a replacement token for the new owner manually")
				return out
			}
			// A voluntary handover never cuts anyone off before the
			// successor holds a working token, so a bot nobody can reach
			// is the worse outcome here.
			out.partialErrors = append(out.partialErrors, "token rotation failed: "+issueErr.Error()+
				" — the bot's existing tokens were left working; issue a token for the new owner and rotate again")
			return out
		}
		// The handover exists to cut the previous owner off, and ownership
		// has already moved. Revoke what they hold and report that the
		// successor still needs a token issued by hand.
		revoked, revokeErr := p.revokeBotTokenTargets(req.BotUserID, lease, issued.targets)
		out.revoked = revoked
		msg := "token rotation failed: " + issueErr.Error() + " — the previous owner's tokens were revoked, so issue a new token for the new owner manually"
		if revokeErr != nil {
			msg = "token rotation failed: " + issueErr.Error() + ", and not every old token could be revoked: " + revokeErr.Error() +
				" — revoke the remaining tokens and issue a new one for the new owner manually"
		}
		out.partialErrors = append(out.partialErrors, msg)
		return out
	}

	deliverFirst := req.Reason == transferReasonVoluntary
	if deliverFirst && !p.deliverRotatedBotToken(req, issued) {
		out.partialErrors = append(out.partialErrors, p.dropUndeliveredBotToken(req, issued.tokenID,
			"the old tokens were left working — rotate again"))
		return out
	}

	revoked, revokeErr := p.revokeBotTokenTargets(req.BotUserID, lease, issued.targets, issued.tokenID)
	out.revoked = revoked
	if revokeErr != nil {
		out.partialErrors = append(out.partialErrors, "a new token was issued, but not every old token could be revoked: "+revokeErr.Error()+" — revoke the remaining tokens manually")
	}
	if !deliverFirst && !p.deliverRotatedBotToken(req, issued) {
		out.partialErrors = append(out.partialErrors, p.dropUndeliveredBotToken(req, issued.tokenID, "rotate again"))
		return out
	}
	out.rotated = true
	out.expiresAt = issued.expiresAt
	return out
}

// revokeWithoutReplacement retires the bot's existing tokens and issues
// nothing in their place, for a handover whose successor can no longer hold
// a secret.
func (p *Plugin) revokeWithoutReplacement(req *botTransferRequest, actingUserID string, lease transferLease) botTokenRotation {
	var out botTokenRotation
	revoked, revokeErr := p.revokeBotTokenTargets(req.BotUserID, lease, p.collectBotTokens(req.BotUserID, actingUserID))
	out.revoked = revoked
	msg := "the new owner's account is deactivated, so no replacement token was issued — the bot's existing tokens were revoked; issue a token once an active owner holds the bot"
	if revokeErr != nil {
		msg = "the new owner's account is deactivated, so no replacement token was issued, and not every existing token could be revoked: " + revokeErr.Error() +
			" — revoke the remaining tokens manually"
	}
	out.partialErrors = append(out.partialErrors, msg)
	return out
}

// deliverRotatedBotToken DMs the successor the replacement token.
func (p *Plugin) deliverRotatedBotToken(req *botTransferRequest, issued issuedBotToken) bool {
	lines := []string{
		fmt.Sprintf("🔑 **New access token for bot @%s**", req.BotUsername),
		fmt.Sprintf("`%s`", issued.token),
		"⚠️ **Save this now.** This message auto-deletes in ~72 hours and the token cannot be retrieved again.",
	}
	if issued.expiresAt > 0 {
		lines = append(lines, fmt.Sprintf("⏳ The token expires on **%s**.", tokenExpiryDate(issued.expiresAt)))
	}
	return p.sendTransferSecretsDM(req.NewOwnerUserID, req.ID, lines, true)
}

// dropUndeliveredBotToken revokes a replacement token whose DM never
// arrived, so no live secret is left that nobody holds, and returns the
// line for the approval summary.
func (p *Plugin) dropUndeliveredBotToken(req *botTransferRequest, tokenID, advice string) string {
	p.API.LogError("failed to deliver rotated bot token to new owner", "bot_user_id", req.BotUserID, "new_owner_id", req.NewOwnerUserID)
	if revErr := p.revokeNewlyIssuedBotToken(tokenID); revErr != nil {
		return "the new bot token could not be DM'd and could not be revoked automatically: " + revErr.Error()
	}
	return "the new bot token could not be DM'd to the new owner, so it was revoked — " + advice
}

// restoreBotTransferAfterFailure re-stores the pending request after a REST
// side effect failed, so approvers can retry or deny.
func (p *Plugin) restoreBotTransferAfterFailure(req *botTransferRequest, actingUser, requester *model.User, cards decisionCards, rawReq []byte, key string, cause error) decisionResult {
	verb := strings.ToLower(transferActionLabel(req.Action))
	approverName := ""
	if actingUser != nil {
		approverName = actingUser.Username
	}
	p.API.LogError("failed to carry out bot transfer/retire on approval", "action", req.Action, "error", cause.Error())
	restored, restoreErr := p.restoreTransferRecord(req.transferLease(), key, rawReq)
	if restoreErr != nil && !restored {
		p.API.LogError("failed to restore bot transfer request after failure", "error", restoreErr.Error())
		return p.lostRequest(cards, pendingKindBotTransfer, req.RequesterID, approverName,
			fmt.Sprintf("Could not %s the bot (%s), and the request could not be saved (%s). %s",
				verb, cause.Error(), restoreErr.Error(), p.botTransferReconcileAdvice(req)))
	}
	if !restored {
		return p.lostRequest(cards, pendingKindBotTransfer, req.RequesterID, approverName,
			fmt.Sprintf("Could not %s the bot (%s), and another transfer ticket took over this bot — ask the requester to resubmit if needed.", verb, cause.Error()))
	}
	causeMsg := cause.Error()
	if restoreErr != nil {
		p.API.LogWarn("bot transfer restored but asset claim could not be re-checked", "error", restoreErr.Error())
		causeMsg = cause.Error() + "; asset claim could not be re-checked — retry Approve"
	}
	notice := func(clicked bool) string {
		return fmt.Sprintf("Couldn't %s the bot: %s. The request is still pending — %s.", verb, causeMsg, retryText(clicked))
	}
	p.approveFailed(cards, fmt.Sprintf("final approval to %s bot @%s could not be carried out", verb, req.BotUsername), cause)
	result := p.repaintCards(cards, key, notice(cards.clickedPostID != ""),
		p.botTransferRetryHeader(req.Exercise),
		p.botTransferApprovalAttachmentWithTitledNotice(req, requesterOrPlaceholder(requester, req.RequesterID), "⚠️ Action needed", notice(true)))
	result.audited = true
	return result
}

// botTransferReconcileAdvice names the next step for a ticket that could
// not be kept. A handover that may already have moved the bot is not
// something the requester can put right by filing the same request again.
func (p *Plugin) botTransferReconcileAdvice(req *botTransferRequest) string {
	if req.Action == transferActionTransfer && (req.ResumeAfterAssign || req.AssignAttempted) {
		return fmt.Sprintf("Bot @%s may already belong to %s: a System Admin has to check its owner and its tokens, then finish or undo the handover by hand.",
			req.BotUsername, p.mentionList([]string{req.NewOwnerUserID}))
	}
	return "Nothing on the bot was changed — ask the requester to submit it again."
}

func (p *Plugin) auditTransferApproved(cards decisionCards, req *botTransferRequest, actingUser, requester *model.User, tokensRevoked int, tokenExpiresAt int64, rotated bool, partialErrors []string, reenabled bool) {
	event, problems := eventApproved, ""
	if len(partialErrors) > 0 {
		event, problems = eventApprovedPartial, "; "+escapeMarkdown(strings.Join(partialErrors, "; "))
	}
	detail := map[string]any{
		"bot_user_id": req.BotUserID, "action": req.Action, "tokens_revoked": tokensRevoked,
		"rotated": rotated, "token_expires_at": tokenExpiresAt, "bot_reenabled": reenabled,
	}
	if req.Action == transferActionTransfer {
		detail["new_owner_id"] = req.NewOwnerUserID
	}
	note := ""
	if reenabled {
		note = "; bot re-enabled after previous-owner deactivation"
	}
	p.decisionEvent(cards, event, fmt.Sprintf("@%s gave final approval; bot @%s %s for %s%s%s",
		actingUser.Username, req.BotUsername, transferActionPast(req.Action), requesterUsername(requester, req.RequesterID), problems, note), detail)
}

func requesterOrPlaceholder(requester *model.User, requesterID string) *model.User {
	if requester != nil {
		return requester
	}
	return &model.User{Username: requesterUsername(nil, requesterID)}
}

// handleBotTransferAction handles Approve/Deny on a bot transfer card.
func (p *Plugin) handleBotTransferAction(w http.ResponseWriter, r *http.Request, approve bool) {
	p.handleTwoStepClick(w, r, approve, p.deciderFor(pendingKindBotTransfer))
}
