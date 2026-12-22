package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

// twoStepPools reports which approval steps actingUser may fill. A failed
// check counts as not eligible. what names the request type in the log.
func (p *Plugin) twoStepPools(actingUser *model.User, what string) (canSec, canSys bool) {
	canSec, errSec := p.canApproveStep(actingUser, stepSecurity)
	canSys, errSys := p.canApproveStep(actingUser, stepSystem)
	if errSec != nil {
		p.API.LogWarn(what+" security approver check failed; treating as not eligible", "user_id", actingUser.Id, "error", errSec.Error())
		canSec = false
	}
	if errSys != nil {
		p.API.LogWarn(what+" system approver check failed; treating as not eligible", "user_id", actingUser.Id, "error", errSys.Error())
		canSys = false
	}
	return canSec, canSys
}

// twoStepBlocked answers an Approve that planApproval refused with reason.
// A click is answered under the card too, and for some reasons the card
// shows a banner built by banner (see twoStepApproveBlock). The slash
// command has no card, so it just gets the reason.
func twoStepBlocked(c decisionCards, actingUsername, reason, header string, banner func(title, notice string) *model.MessageAttachment) decisionResult {
	if c.clickedPostID == "" {
		return decisionResult{Reply: "⚠️ " + reason}
	}
	title, notice, ephemeral, paint := twoStepApproveBlock(actingUsername, reason)
	result := decisionResult{Reply: ephemeral, Blocked: true, BannerHeader: header}
	if paint {
		result.Banner = banner(title, notice)
	}
	return result
}

// retryText is how the private reply to a failed final approval tells the
// approver to try again.
func retryText(clicked bool) string {
	if clicked {
		return "click **Approve** again to retry, or **Deny** it"
	}
	return "run the approve command again to retry, or deny it"
}

// repaintCards redraws every copy of a two-step request's card with header
// and att, after a first approval or a failed final one. A click gets the
// clicked card back as its Update; with no click the stored card is
// updated in place. key is the request's record: once it is gone, another
// decision has closed the cards, and drawing them again would offer a
// request that no longer exists.
func (p *Plugin) repaintCards(c decisionCards, key, reply, header string, att *model.MessageAttachment) decisionResult {
	result := decisionResult{Reply: reply}
	if still, appErr := p.API.KVGet(key); appErr == nil && still == nil {
		return result
	}
	for _, postID := range p.otherCardIDs(c) {
		post, appErr := p.API.GetPost(postID)
		if appErr != nil || post == nil || post.UserId != p.botUserID {
			continue
		}
		if card := extractFirstAttachment(post); card == nil || len(card.Actions) == 0 {
			continue // already closed
		}
		post.Message = header
		post.DelProp("attachments")
		model.ParseMessageAttachment(post, []*model.MessageAttachment{att})
		if _, appErr := p.API.UpdatePost(post); appErr != nil {
			p.API.LogWarn("failed to update approval card", "request_id", c.requestID, "post_id", postID, "error", appErr.Error())
		}
	}
	if c.clickedPostID != "" {
		// Returned as the click's Update, never written with UpdatePost:
		// see respondTwoStepApproveBlocked. An Update without a post ID
		// would break the card's buttons.
		if update := p.repaintedApprovalPost(c.clickedPostID, header, att); update.Id != "" {
			result.Update = update
		}
	}
	return result
}

// otherCardIDs lists the card copies a decision updates itself: every
// recorded copy and the stored card, except the clicked one, which the
// click's response updates.
func (p *Plugin) otherCardIDs(c decisionCards) []string {
	postIDs, err := p.loadApprovalCards(c.requestID)
	if err != nil {
		p.API.LogWarn("failed to load approval cards", "request_id", c.requestID, "error", err.Error())
	}
	if c.cardPostID != "" && !slices.Contains(postIDs, c.cardPostID) {
		postIDs = append(postIDs, c.cardPostID)
	}
	ids := make([]string, 0, len(postIDs))
	for _, id := range postIDs {
		if id != "" && id != c.clickedPostID {
			ids = append(ids, id)
		}
	}
	return ids
}

// recordFirstApproval stores a request whose first step was just approved,
// comparing against the bytes that were read, tells the requester, and
// redraws the cards with header and the attachment card builds, which
// shows the approval.
func (p *Plugin) recordFirstApproval(c decisionCards, key string, raw []byte, updated any, step approverStep, progress ticketProgress, header string, card func() *model.MessageAttachment) decisionResult {
	newBytes, err := json.Marshal(updated)
	if err != nil {
		p.API.LogError("failed to encode approved request step", "request_id", c.requestID, "error", err.Error())
		return decisionResult{Reply: "Could not process that request."}
	}
	set, setErr := p.API.KVCompareAndSet(key, raw, newBytes)
	if setErr != nil {
		p.API.LogError("failed to store approved request step", "request_id", c.requestID, "error", setErr.Error())
	}
	if setErr != nil || !set {
		return decisionResult{Reply: "This request was just updated by someone else. Please try again."}
	}
	who := "Someone"
	if c.subject.actor != nil {
		who = "@" + c.subject.actor.Username
	}
	c.subject.snapshot = updated
	p.decisionEvent(c, eventStepApproved, fmt.Sprintf("%s gave the %s approval for %s request; it now needs the other approval",
		who, step, aKind(c.subject.kind)), map[string]any{"step": step.String()})
	p.notifyTicketProgress(progress)
	p.notifySystemApproversAfterSecurity(c, step)
	reply := ""
	if c.clickedPostID == "" {
		reply = fmt.Sprintf("Approved the %s step. The request now needs the other approval, from a different person.", step)
	}
	result := p.repaintCards(c, key, reply, header, card())
	result.audited = true
	return result
}

// notifySystemApproversAfterSecurity posts a fresh thread reply under each
// approval card when the security step completes. Submission may have named
// only the security pool; card edits do not re-notify. @channel covers the
// system step the same way twoStepApprovalLead does when no pool lead is set.
// Exercise cards stay quiet.
func (p *Plugin) notifySystemApproversAfterSecurity(c decisionCards, step approverStep) {
	if step != stepSecurity || c.subject.exercise {
		return
	}
	const message = "@channel — security approved; this request needs the system approval."
	postIDs := append([]string{}, p.otherCardIDs(c)...)
	if c.clickedPostID != "" {
		postIDs = append(postIDs, c.clickedPostID)
	}
	seen := map[string]struct{}{}
	for _, postID := range postIDs {
		if postID == "" {
			continue
		}
		if _, ok := seen[postID]; ok {
			continue
		}
		seen[postID] = struct{}{}
		post, appErr := p.API.GetPost(postID)
		if appErr != nil || post == nil || post.ChannelId == "" {
			continue
		}
		rootID := post.Id
		if post.RootId != "" {
			rootID = post.RootId
		}
		if _, createErr := p.API.CreatePost(&model.Post{
			UserId:    p.botUserID,
			ChannelId: post.ChannelId,
			RootId:    rootID,
			Message:   message,
		}); createErr != nil {
			p.API.LogWarn("failed to notify system approvers after security step",
				"request_id", c.requestID, "post_id", postID, "error", createErr.Error())
		}
	}
}

// endUndelivered closes the ticket and cards of a fully approved request
// whose secret couldn't be delivered, so nothing was handed over. removed
// reports whether what was made for it was deleted again. The ticket is
// closed without a decision, since nothing was completed.
func (p *Plugin) endUndelivered(c decisionCards, outcome string, removed bool, tc ticketClose) decisionResult {
	p.decisionEvent(c, eventUndelivered, strings.TrimPrefix(outcome, "⚠️ "), map[string]any{"removed": removed})
	tc.Expired = true
	tc.ThreadReply = outcome
	tc.StatusLine = outcome
	return p.finish(c, "", outcome, tc)
}

// botTicketLabel names a bot request in its ticket's messages.
type botTicketLabel struct {
	title string // "Bot Account Request", in card titles
	noun  string // "request", in "Your request for bot @x"
	what  string // "bot request", in audit notes and updates
	req   *botRequest
}

func botTicketLabels(req *botRequest) botTicketLabel {
	if req.isRenewal() {
		return botTicketLabel{title: "Bot Questionnaire Renewal", noun: "questionnaire renewal", what: "bot questionnaire renewal", req: req}
	}
	return botTicketLabel{title: "Bot Account Request", noun: "request", what: "bot request", req: req}
}

// deadline is the renewal deadline note for a renewal that was closed
// without being approved, or "".
func (l botTicketLabel) deadline(p *Plugin) string {
	if !l.req.isRenewal() {
		return ""
	}
	return p.renewalDeniedNote(l.req)
}

// decideBotRequest approves or denies a bot account request on behalf of
// actingUserID through the two-step engine. Approve fills the acting
// user's step; once two different people have filled both, the bot (and
// any token or webhooks asked for) is created. See decideChannelRequest
// for clickedPostID.
func (p *Plugin) decideBotRequest(actingUserID, requestID, clickedPostID string, approve bool) decisionResult {
	actingUser, appErr := p.API.GetUser(actingUserID)
	if appErr != nil {
		return decisionResult{Reply: "Could not verify your identity."}
	}

	key := kvBotRequestPrefix + requestID
	req, rawReq, err := p.loadBotRequest(requestID)
	if err != nil {
		p.API.LogError("failed to load bot request", "error", err.Error())
		return decisionResult{Reply: "Could not load that request."}
	}
	if req == nil {
		return decisionResult{Reply: alreadyHandledText}
	}
	// A renewal is decided even while new bot requests are off: its bot
	// is deactivated if nobody can approve it.
	if req.isRenewal() {
		if clickedPostID != "" {
			if msg := p.cardRefusal(clickedPostID, req.ApprovalPostID, req.ID); msg != "" {
				return decisionResult{Reply: msg}
			}
		}
	} else if msg := p.decisionRefusal(clickedPostID, req.ApprovalPostID, req.ID, requestTypeBot, approve); msg != "" {
		return decisionResult{Reply: msg}
	}
	label := botTicketLabels(req)

	p.refreshTicketThread(ticketThread{
		RequestID:         req.ID,
		ApprovalPostID:    req.ApprovalPostID,
		ApprovalChannelID: req.ApprovalChannelID,
		DMRootPostID:      req.DMRootPostID,
		DMChannelID:       req.DMChannelID,
		Kind:              requestTypeBot,
	})

	canSec, canSys := p.twoStepPools(actingUser, "bot")

	// Best-effort for cards and audit; approve checks requesterErr.
	requester, requesterErr := p.API.GetUser(req.RequesterID)
	cards := newDecisionCards(req.ID, clickedPostID, req.ApprovalPostID).
		withSubject(pendingKindBot, req.RequesterID, actingUser, req, req.Exercise)

	// Expiry counts from submission, even when one step is already approved.
	if days := p.getConfiguration().ExpiryDays(); (canSec || canSys) && requestExpired(req.CreatedAt, days, model.GetMillis()) {
		return p.expireRequest(cards, expiredRequest{
			kvKey:       key,
			raw:         rawReq,
			kind:        pendingKindBot,
			requestID:   req.ID,
			requesterID: req.RequesterID,
			dmRootID:    req.DMRootPostID,
			dmChannelID: req.DMChannelID,
			days:        days,
			cardTitle:   exerciseLabel(req.Exercise) + label.title + " Expired",
			cardText:    fmt.Sprintf("Your %s for bot **@%s** expired before it was reviewed. Submit it again if you still need it.", label.noun, req.Username) + label.deadline(p),
			audit: fmt.Sprintf("@%s closed the %s for @%s from %s, which was not reviewed within %d days",
				actingUser.Username, label.what, req.Username, requesterUsername(requester, req.RequesterID), days),
		})
	}

	if !approve {
		if !canSec && !canSys {
			return decisionResult{Reply: "You don't have permission to deny this request."}
		}
		if res, ok := p.claimRecord(key, rawReq, cards, "bot request"); !ok {
			return res
		}
		p.deleteBotProfileImage(req.ID)
		p.releasePending(pendingKindBot, req.RequesterID, req.ID)
		botNote := req.Username
		if req.CreatedBotUserID != "" {
			botNote += " (bot kept; remaining webhooks abandoned)"
		}
		outcome := fmt.Sprintf("❌ Denied by @%s for %s. Bot **@%s**.", actingUser.Username, requesterUsername(requester, req.RequesterID), botNote)
		p.decisionEvent(cards, eventDenied, fmt.Sprintf("@%s denied a %s for @%s",
			actingUser.Username, label.what, req.Username), nil)
		cardText := fmt.Sprintf("Denied by @%s. Your %s for bot **@%s** was not approved.", actingUser.Username, label.noun, req.Username) + label.deadline(p) + " Reply to this thread if you'd like more information."
		if req.CreatedBotUserID != "" {
			cardText = fmt.Sprintf("Denied by @%s. Bot **@%s** already exists; remaining webhooks from this ticket were not created.", actingUser.Username, req.Username)
		}
		return p.finish(cards, "", outcome, ticketClose{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Approved: false, ApproverUsername: actingUser.Username,
			CardTitle:  exerciseLabel(req.Exercise) + label.title + " Denied",
			CardText:   cardText,
			StatusLine: outcome,
		})
	}

	// Remainder retry: bot already exists; skip two-step fill (both steps done).
	if req.CreatedBotUserID != "" {
		if !canSec && !canSys {
			return decisionResult{Reply: "You don't have permission to approve this request."}
		}
		if req.RequesterID != "" && actingUser.Id == req.RequesterID {
			return decisionResult{Reply: "You created this request — you cannot approve it. Another security or system approver must review this ticket."}
		}
		if msg := p.botApprovalBlocker(req, requester, requesterErr); msg != "" {
			return decisionResult{Reply: msg}
		}
		if msg := p.botWebhookCreatorBlocker(req, actingUser.Id); msg != "" {
			return decisionResult{Reply: msg}
		}
		if res, ok := p.claimRecord(key, rawReq, cards, "bot request"); !ok {
			return res
		}
		botUser, botErr := p.API.GetUser(req.CreatedBotUserID)
		if botErr != nil || botUser == nil {
			if restoreErr := p.putPendingRequestKV(key, rawReq); restoreErr != nil {
				p.API.LogError("failed to restore bot request after bot lookup failure", "error", restoreErr.Error())
				return p.lostRequest(cards, pendingKindBot, req.RequesterID, actingUser.Username,
					fmt.Sprintf("The bot from this ticket could not be loaded, and the pending request could not be saved — ask the requester to resubmit (check @%s).", req.Username))
			}
			return decisionResult{Reply: "The bot from this ticket could not be loaded. Ask an admin to check @" + req.Username + "."}
		}
		bot := &model.Bot{UserId: botUser.Id, Username: botUser.Username, DisplayName: botUser.GetDisplayName(model.ShowNicknameFullName)}
		return p.fulfillBotRequest(req, bot, actingUser, requester, cards, key, clickedPostID)
	}

	step, fill, reason := planApproval(req.twoStepState, canSec, canSys, actingUser.Id, req.RequesterID)
	if !fill {
		return twoStepBlocked(cards, actingUser.Username, reason, p.botCardHeader(req, false, false), func(title, notice string) *model.MessageAttachment {
			cardRequester := requester
			if cardRequester == nil {
				cardRequester = &model.User{Username: requesterUsername(nil, req.RequesterID)}
			}
			return p.botApprovalAttachmentWithTitledNotice(req, cardRequester, title, notice)
		})
	}

	// Re-check what submit checked, before either step, so neither step is
	// filled on a request that can no longer be carried out. A failed check
	// leaves the request and its steps as they are, so it can be denied.
	blocker := p.botApprovalBlocker
	if req.isRenewal() {
		blocker = p.botRenewalBlocker
	}
	if msg := blocker(req, requester, requesterErr); msg != "" {
		return decisionResult{Reply: msg}
	}

	newState := p.applyTwoStepApproval(req.twoStepState, step, actingUser, model.GetMillis())
	if !newState.complete() {
		newReq := *req
		newReq.twoStepState = newState
		return p.recordFirstApproval(cards, key, rawReq, &newReq, step, ticketProgress{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Title: label.title + " Update",
			Text:  fmt.Sprintf("Your %s for **@%s** received the %s approval; awaiting the other approval.", label.what, req.Username, step),
		}, p.botCardHeader(req, false, false), func() *model.MessageAttachment { return p.botApprovalAttachment(&newReq, requester) })
	}

	if msg := p.botWebhookCreatorBlocker(req, actingUser.Id); msg != "" {
		return decisionResult{Reply: msg}
	}

	// The approval card is posted before attachQuestionnaire finishes, so a
	// fast final approval can race an empty QuestionnaireFileID into the bot
	// index. Reload, or wait while the unposted copy is still held and the
	// submit may still be attaching it. After questionnaireAttachWait the
	// attach has finished: a copy still held means it failed, and the PDF
	// stays in the key-value store, so the approval goes ahead.
	if req.Questionnaire != nil && strings.TrimSpace(req.QuestionnaireFileID) == "" {
		if fresh, _, loadErr := p.loadBotRequest(req.ID); loadErr == nil && fresh != nil && strings.TrimSpace(fresh.QuestionnaireFileID) != "" {
			req.QuestionnaireFileID = fresh.QuestionnaireFileID
			req.QuestionnairePostID = fresh.QuestionnairePostID
		} else if model.GetMillis()-req.CreatedAt < questionnaireAttachWait.Milliseconds() {
			if kept, appErr := p.API.KVGet(kvQuestionnaireUnpostedPrefix + req.ID); appErr == nil && len(kept) > 0 {
				return decisionResult{Reply: "The questionnaire is still being attached to the approval thread. Try approving again in a moment."}
			}
		}
	}

	if res, ok := p.claimRecord(key, rawReq, cards, "bot request"); !ok {
		return res
	}
	if req.isRenewal() {
		return p.fulfillBotRenewal(req, actingUser, requester, cards, rawReq, key)
	}

	bot, createErr := p.createBotForRequest(req)
	if createErr != nil {
		p.API.LogError("failed to create bot on approval", "error", createErr.Error())
		if restoreErr := p.putPendingRequestKV(key, rawReq); restoreErr != nil {
			p.API.LogError("failed to restore bot request after create failure", "error", restoreErr.Error())
			return p.lostRequest(cards, pendingKindBot, req.RequesterID, actingUser.Username,
				fmt.Sprintf("Could not create the bot (%s), and the pending request could not be saved — ask the requester to resubmit.", createErr.Error()))
		}
		notice := func(clicked bool) string {
			return fmt.Sprintf("Couldn't create the bot: %s. The request is still pending — %s.", createErr.Error(), retryText(clicked))
		}
		p.approveFailed(cards, fmt.Sprintf("@%s gave final approval for bot @%s, but it could not be created", actingUser.Username, req.Username), createErr)
		// The cards are for clicking, whoever ran into the failure.
		result := p.repaintCards(cards, key, notice(clickedPostID != ""),
			p.botCardHeader(req, false, true),
			p.botApprovalAttachmentWithNotice(req, requester, notice(true)))
		result.audited = true
		return result
	}
	return p.fulfillBotRequest(req, bot, actingUser, requester, cards, key, clickedPostID)
}

// fulfillBotRequest finishes a fully approved bot request once the bot
// exists: it creates the token and webhooks asked for, as the approving
// admin, closes the ticket and cards, and sends the requester the extras.
// When webhook provisioning stops mid-list, the ticket is parked for
// remainder retry (CreatedBotUserID set; pending KV restored).
func (p *Plugin) fulfillBotRequest(req *botRequest, bot *model.Bot, actingUser, requester *model.User, cards decisionCards, key, clickedPostID string) decisionResult {
	// An exercise bot is recorded before anything is made for it, and
	// each webhook as soon as it exists, so teardown misses none of them.
	if req.Exercise && req.CreatedBotUserID == "" && !p.recordExerciseBot(req.ExerciseTeamID, bot.UserId) {
		return p.closeAfterTeardown(cards, req.RequesterID, req.DMRootPostID, req.DMChannelID)
	}
	recordHook := func(hook exerciseWebhook) bool {
		return !req.Exercise || p.recordExerciseWebhook(req.ExerciseTeamID, hook, actingUser.Id)
	}

	var partialErrors []string
	if !req.MembershipApplied {
		if req.HasProfileImage {
			if imgErr := p.applyBotProfileImage(req.ID, bot.UserId); imgErr != nil {
				partialErrors = append(partialErrors, imgErr.Error())
			}
		} else {
			p.deleteBotProfileImage(req.ID)
		}
	}

	authToken := ""
	siteURL := p.siteURL()
	if adminSession, sessErr := p.createUserSession(actingUser.Id); sessErr != nil {
		p.API.LogWarn("failed to create admin session — webhook extras will be skipped", "error", sessErr.Error())
	} else {
		authToken = adminSession.Token
		defer func() {
			if revErr := p.API.RevokeSession(adminSession.Id); revErr != nil {
				p.API.LogWarn("failed to revoke admin session after bot extras", "error", revErr.Error())
			}
		}()
	}

	var tokenValue string
	var tokenExpiresAt int64
	var createdHooks []createdBotWebhook

	// The bot joins extra teams (no channel required), then its home channel
	// and any extra join channels, so it is visible where its requester said.
	homeJoined := req.MembershipApplied
	if !req.MembershipApplied {
		seenTeam := map[string]bool{}
		if req.HomeTeamID != "" {
			seenTeam[req.HomeTeamID] = true
		}
		for _, teamID := range req.JoinTeamIDs {
			teamID = strings.TrimSpace(teamID)
			if teamID == "" || seenTeam[teamID] {
				continue
			}
			seenTeam[teamID] = true
			if joinErr := p.ensureTeamMember(teamID, bot.UserId); joinErr != nil {
				partialErrors = append(partialErrors, fmt.Sprintf("adding the bot to a team failed: %s", joinErr.Error()))
				p.API.LogError("failed to add bot to a requested team", "bot_user_id", bot.UserId, "team_id", teamID, "error", joinErr.Error())
			}
		}
		joinIDs := make([]string, 0, 1+len(req.JoinChannelIDs))
		if req.HomeChannelID != "" {
			joinIDs = append(joinIDs, req.HomeChannelID)
		}
		seenJoin := map[string]bool{}
		for _, id := range joinIDs {
			seenJoin[id] = true
		}
		for _, id := range req.JoinChannelIDs {
			id = strings.TrimSpace(id)
			if id == "" || seenJoin[id] {
				continue
			}
			seenJoin[id] = true
			joinIDs = append(joinIDs, id)
		}
		for _, channelID := range joinIDs {
			if joinErr := p.addBotToChannel(bot.UserId, channelID); joinErr != nil {
				label := "channel"
				if channelID == req.HomeChannelID {
					label = "home channel"
				}
				partialErrors = append(partialErrors, fmt.Sprintf("adding the bot to its %s failed: %s", label, joinErr.Error()))
				p.API.LogError("failed to add bot to a requested channel", "bot_user_id", bot.UserId, "channel_id", channelID, "error", joinErr.Error())
				continue
			}
			if channelID == req.HomeChannelID {
				homeJoined = true
			}
		}
		req.MembershipApplied = true
	}

	wantsToken := req.RequestToken && !req.TokenIssued
	wantedHooks := effectiveBotWebhooks(req)
	if req.WebhooksOriginally == 0 && len(wantedHooks) > 0 {
		req.WebhooksOriginally = len(wantedHooks)
	}
	if len(wantedHooks) > 0 && authToken == "" {
		partialErrors = append(partialErrors, "webhook extras were skipped because an admin session could not be created")
	}
	if len(wantedHooks) > 0 && siteURL == "" {
		partialErrors = append(partialErrors, "webhook extras were skipped because SiteURL is not configured")
	}

	if wantsToken {
		tok, tokErr := p.createBotToken(bot.UserId, "API token for @"+req.Username)
		if tokErr != nil {
			partialErrors = append(partialErrors, fmt.Sprintf("token generation failed: %s", tokErr.Error()))
			p.API.LogError("failed to create bot token", "bot_user_id", bot.UserId, "error", tokErr.Error())
		} else {
			tokenValue = tok.Token
			tokenExpiresAt = tok.ExpiresAt
			p.trackBotTokenExpiry(tok, bot.Username, req.RequesterID, req.ID)
			req.TokenIssued = true
		}
	} else if req.RequestToken {
		req.TokenIssued = true
	}

	var stopErr error
	// provisionedCount is hooks created from wantedHooks before any
	// undeliverable-incoming cleanup shrinks createdHooks — remainder parking
	// must slice from that count, not the post-cleanup length.
	provisionedCount := 0
	if len(wantedHooks) > 0 && authToken != "" && siteURL != "" {
		// Remainder retry (bot already exists): require current membership and
		// do not re-add a bot that left since the first approval. First create
		// still lets provisionBotWebhooks join for incoming hooks; outgoing
		// hooks do not require membership at create time.
		if strings.TrimSpace(req.CreatedBotUserID) != "" {
			var membershipBlocked []botWebhookSpec
			var eligible []botWebhookSpec
			for _, w := range wantedHooks {
				if _, memErr := p.API.GetChannelMember(w.ChannelID, bot.UserId); memErr != nil {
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
		}
		if len(wantedHooks) > 0 {
			createdHooks, stopErr = p.provisionBotWebhooks(authToken, bot.UserId, req, recordHook)
			provisionedCount = len(createdHooks)
			if stopErr != nil {
				orig := req.WebhooksOriginally
				if orig == 0 {
					orig = len(wantedHooks)
				}
				doneBefore := orig - len(wantedHooks)
				k := doneBefore + len(createdHooks)
				partialErrors = append(partialErrors, fmt.Sprintf("created %d of %d webhooks; stopped: %s", k, orig, stopErr.Error()))
				p.API.LogError("stopped bot webhook provisioning after failure", "created", k, "wanted", orig, "error", stopErr.Error())
			}
		}
	}

	hasIncomingSecret := false
	for _, c := range createdHooks {
		if c.IncomingURL != "" {
			hasIncomingSecret = true
			break
		}
	}

	// Best-effort: reopen the requester DM if submit-time open failed.
	if req.DMChannelID == "" && (tokenValue != "" || hasIncomingSecret) {
		if dm, dmErr := p.API.GetDirectChannel(req.RequesterID, p.botUserID); dmErr != nil {
			p.API.LogWarn("failed to open DM for bot extras delivery", "user_id", req.RequesterID, "error", dmErr.Error())
		} else {
			req.DMChannelID = dm.Id
		}
	}

	// If a token was requested but delivery of the extras reply would leave
	// an undeliverable secret, delete the bot when token creation succeeded
	// but we cannot open the DM channel. sendBotExtrasReply logs failures;
	// permanent-delete is reserved for total delivery failure of a token.
	incomingHookExists, outgoingHookExists := false, false
	for _, c := range createdHooks {
		switch c.Spec.Type {
		case webhookTypeIncoming:
			incomingHookExists = true
		case webhookTypeOutgoing:
			outgoingHookExists = true
		}
	}
	if req.RequestToken && tokenValue != "" && req.DMChannelID == "" {
		p.API.LogError("bot token created but no DM channel for delivery; deleting bot", "bot_user_id", bot.UserId)
		p.releasePending(pendingKindBot, req.RequesterID, req.ID)
		if delErr := p.API.PermanentDeleteBot(bot.UserId); delErr != nil {
			p.API.LogError("failed to delete bot after token delivery failure", "bot_user_id", bot.UserId, "error", delErr.Error())
			// The bot and its token are still live: index them so
			// Transfer/Retire can find the bot.
			if idxErr := p.writeBotIndex(req, bot, actingUser.Id, true, incomingHookExists, outgoingHookExists); idxErr != nil {
				p.API.LogError("failed to index bot that could not be removed", "bot_user_id", bot.UserId, "error", idxErr.Error())
			}
			return p.endUndelivered(cards,
				fmt.Sprintf("⚠️ Fully approved, but the token could not be delivered and bot @%s could not be removed automatically — an admin should delete it.", bot.Username),
				false, botUndeliveredTicket(req))
		}
		return p.endUndelivered(cards,
			fmt.Sprintf("⚠️ Fully approved, but the token could not be delivered, so bot @%s was removed. Ask the requester to submit again.", bot.Username),
			true, botUndeliveredTicket(req))
	}

	// Incoming webhook URLs are secrets — delete undeliverable hooks and never
	// put the URL in a reply when there is no DM channel.
	if hasIncomingSecret && req.DMChannelID == "" {
		p.API.LogError("bot incoming webhook created but no DM channel for URL delivery")
		kept := createdHooks[:0]
		for _, c := range createdHooks {
			if c.Spec.Type != webhookTypeIncoming || c.IncomingURL == "" {
				kept = append(kept, c)
				continue
			}
			if c.HookID == "" {
				partialErrors = append(partialErrors, "incoming webhook URL could not be delivered (no DM channel)")
				continue
			}
			if delErr := p.deleteWebhook(webhookTypeIncoming, c.HookID, actingUser.Id); delErr != nil {
				p.API.LogError("failed to delete undeliverable bot incoming webhook", "bot_user_id", bot.UserId, "error", delErr.Error())
				partialErrors = append(partialErrors, "incoming webhook URL could not be delivered and the hook could not be removed automatically")
				c.IncomingURL = "" // keep index flag; do not DM the secret
				kept = append(kept, c)
			} else {
				partialErrors = append(partialErrors, "incoming webhook URL could not be delivered, so the hook was removed")
			}
		}
		createdHooks = kept
		incomingHookExists, outgoingHookExists = false, false
		for _, c := range createdHooks {
			switch c.Spec.Type {
			case webhookTypeIncoming:
				incomingHookExists = true
			case webhookTypeOutgoing:
				outgoingHookExists = true
			}
		}
	}

	indexHasToken := req.TokenIssued || tokenValue != ""
	indexHasIncoming, indexHasOutgoing := incomingHookExists, outgoingHookExists
	if existing, loadErr := p.loadBotIndex(bot.UserId); loadErr == nil && existing != nil {
		indexHasToken = indexHasToken || existing.HasToken
		indexHasIncoming = indexHasIncoming || existing.HasIncomingWebhook
		indexHasOutgoing = indexHasOutgoing || existing.HasOutgoingWebhook
	}
	if idxErr := p.writeBotIndex(req, bot, actingUser.Id, indexHasToken, indexHasIncoming, indexHasOutgoing); idxErr != nil {
		partialErrors = append(partialErrors, "bot index could not be written: "+idxErr.Error()+" — Transfer/Retire may not list this bot")
	} else if recErr := p.recordBotIndexWebhooks(bot.UserId, createdHooks); recErr != nil {
		partialErrors = append(partialErrors, "bot index webhook IDs could not be saved: "+recErr.Error())
	}

	// Park remainder when provisioning stopped with hooks left to create.
	if stopErr != nil && provisionedCount < len(wantedHooks) {
		remainder := wantedHooks[provisionedCount:]
		parked := *req
		parked.CreatedBotUserID = bot.UserId
		parked.MembershipApplied = true
		parked.TokenIssued = req.TokenIssued
		parked.HasProfileImage = false
		parked.Webhooks = remainder
		parked.WebhooksOriginally = req.WebhooksOriginally
		if parked.WebhooksOriginally == 0 {
			parked.WebhooksOriginally = len(wantedHooks)
		}
		syncLegacyWebhookFields(&parked)
		if saveErr := p.putPendingRequestKV(key, mustMarshalBotRequest(&parked)); saveErr != nil {
			p.API.LogError("failed to park bot webhook remainder", "error", saveErr.Error())
			partialErrors = append(partialErrors, "could not save remaining webhooks for retry — ask the requester to open a new ticket for the rest")
		} else {
			orig := parked.WebhooksOriginally
			done := orig - len(remainder)
			failLabel := webhookSpecLabel(remainder[0])
			notice := func(clicked bool) string {
				return fmt.Sprintf("Created %d of %d webhooks; failed on %s: %s. Bot **@%s** is live. Click Approve to retry the remainder — %s.",
					done, orig, escapeMarkdown(failLabel), escapeMarkdown(stopErr.Error()), bot.Username, retryText(clicked))
			}
			p.approveFailed(cards, fmt.Sprintf("@%s gave final approval for bot @%s; created %d of %d webhooks", actingUser.Username, bot.Username, done, orig), stopErr)
			p.ensureRequesterDM(req)
			_ = p.sendBotExtrasReply(req, tokenValue, tokenExpiresAt, createdHooks, partialErrors)
			result := p.repaintCards(cards, key, notice(clickedPostID != ""),
				p.botRetryHeader(req.Exercise),
				p.botApprovalAttachmentWithNotice(&parked, requester, notice(true)))
			result.audited = true
			return result
		}
	}

	var outgoingHookIDs []string
	var incomingCreated bool
	for _, c := range createdHooks {
		switch c.Spec.Type {
		case webhookTypeIncoming:
			incomingCreated = true
		case webhookTypeOutgoing:
			outgoingHookIDs = append(outgoingHookIDs, c.HookID)
		}
	}

	p.releasePending(pendingKindBot, req.RequesterID, req.ID)

	outcome := fmt.Sprintf("✅ Fully approved (security + system) for %s. Bot **@%s** created.", requesterUsername(requester, req.RequesterID), bot.Username)
	event, problems := eventApproved, ""
	if len(partialErrors) > 0 {
		event, problems = eventApprovedPartial, "; "+escapeMarkdown(strings.Join(partialErrors, "; "))
		outcome = "⚠️ Fully approved with issues for " + requesterUsername(requester, req.RequesterID) + ". Bot **@" + bot.Username + "** created" + problems + "."
	}
	p.decisionEvent(cards, event, fmt.Sprintf("@%s gave final approval; bot @%s created for %s%s",
		actingUser.Username, bot.Username, requesterUsername(requester, req.RequesterID), problems), map[string]any{
		"bot_user_id":              bot.UserId,
		"token_created":            tokenValue != "" || req.TokenIssued,
		"incoming_webhook_created": incomingCreated || indexHasIncoming,
		"outgoing_webhook_ids":     outgoingHookIDs,
		"webhooks_created":         len(createdHooks),
		"webhooks_requested":       len(wantedHooks),
		"home_team_id":             req.HomeTeamID,
		"home_channel_id":          req.HomeChannelID,
		"home_channel_joined":      homeJoined,
		"problems":                 partialErrors,
	})
	cardText := fmt.Sprintf("Fully approved (security + system). Bot **@%s** has been created.", bot.Username)
	if len(partialErrors) > 0 {
		cardText = fmt.Sprintf("Fully approved with issues. Bot **@%s** was created, but: %s", bot.Username, escapeMarkdown(strings.Join(partialErrors, "; ")))
	}
	result := p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Approved: true, ApproverUsername: actingUser.Username,
		CardTitle:  exerciseLabel(req.Exercise) + "Bot Account Request Approved",
		CardText:   cardText,
		StatusLine: outcome,
	})
	p.ensureRequesterDM(req)
	_ = p.sendBotExtrasReply(req, tokenValue, tokenExpiresAt, createdHooks, partialErrors)
	return result
}

func mustMarshalBotRequest(req *botRequest) []byte {
	data, err := json.Marshal(req)
	if err != nil {
		return []byte("{}")
	}
	return data
}

// decideWebhookRequest approves or denies a webhook request on behalf of
// actingUserID through the two-step engine. On final approval it creates
// the webhook and sends the requester the result; an incoming webhook
// whose URL can't be delivered is deleted. See decideChannelRequest for
// clickedPostID.
func (p *Plugin) decideWebhookRequest(actingUserID, requestID, clickedPostID string, approve bool) decisionResult {
	actingUser, appErr := p.API.GetUser(actingUserID)
	if appErr != nil {
		return decisionResult{Reply: "Could not verify your identity."}
	}

	key := kvWebhookRequestPrefix + requestID
	req, rawReq, err := p.loadWebhookRequest(requestID)
	if err != nil {
		p.API.LogError("failed to load webhook request", "error", err.Error())
		return decisionResult{Reply: "Could not load that request."}
	}
	if req == nil {
		return decisionResult{Reply: alreadyHandledText}
	}
	if msg := p.decisionRefusal(clickedPostID, req.ApprovalPostID, req.ID, requestTypeWebhook, approve); msg != "" {
		return decisionResult{Reply: msg}
	}

	p.refreshTicketThread(ticketThread{
		RequestID:         req.ID,
		ApprovalPostID:    req.ApprovalPostID,
		ApprovalChannelID: req.ApprovalChannelID,
		DMRootPostID:      req.DMRootPostID,
		DMChannelID:       req.DMChannelID,
		Kind:              requestTypeWebhook,
	})

	canSec, canSys := p.twoStepPools(actingUser, "webhook")

	// Best-effort for cards and audit; approve checks requesterErr.
	requester, requesterErr := p.API.GetUser(req.RequesterID)
	channel, channelErr := p.API.GetChannel(req.ChannelID)
	cards := newDecisionCards(req.ID, clickedPostID, req.ApprovalPostID).
		withSubject(pendingKindWebhook, req.RequesterID, actingUser, req, req.Exercise)

	// Expiry counts from submission, even when one step is already approved.
	if days := p.getConfiguration().ExpiryDays(); (canSec || canSys) && requestExpired(req.CreatedAt, days, model.GetMillis()) {
		return p.expireRequest(cards, expiredRequest{
			kvKey:       key,
			raw:         rawReq,
			kind:        pendingKindWebhook,
			requestID:   req.ID,
			requesterID: req.RequesterID,
			dmRootID:    req.DMRootPostID,
			dmChannelID: req.DMChannelID,
			days:        days,
			cardTitle:   exerciseLabel(req.Exercise) + "Webhook Request Expired",
			cardText:    fmt.Sprintf("Your request for a %s webhook **%s** expired before it was reviewed. Submit it again if you still need it.", req.WebhookType, escapeMarkdown(req.DisplayName)),
			audit: fmt.Sprintf("@%s closed the %s webhook request for %s from %s, which was not reviewed within %d days",
				actingUser.Username, req.WebhookType, escapeMarkdown(req.DisplayName), requesterUsername(requester, req.RequesterID), days),
		})
	}

	if !approve {
		if !canSec && !canSys {
			return decisionResult{Reply: "You don't have permission to deny this request."}
		}
		if res, ok := p.claimRecord(key, rawReq, cards, "webhook request"); !ok {
			return res
		}
		p.releasePending(pendingKindWebhook, req.RequesterID, req.ID)
		outcome := fmt.Sprintf("❌ Denied by @%s for %s. %s webhook **%s**.", actingUser.Username, requesterUsername(requester, req.RequesterID), req.WebhookType, escapeMarkdown(req.DisplayName))
		p.decisionEvent(cards, eventDenied, fmt.Sprintf("@%s denied a %s webhook request for %s",
			actingUser.Username, req.WebhookType, escapeMarkdown(req.DisplayName)), nil)
		return p.finish(cards, "", outcome, ticketClose{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Approved: false, ApproverUsername: actingUser.Username,
			CardTitle:  exerciseLabel(req.Exercise) + "Webhook Request Denied",
			CardText:   fmt.Sprintf("Denied by @%s. Your request for a %s webhook **%s** was not approved. Reply to this thread if you'd like more information.", actingUser.Username, req.WebhookType, escapeMarkdown(req.DisplayName)),
			StatusLine: outcome,
		})
	}

	step, fill, reason := planApproval(req.twoStepState, canSec, canSys, actingUser.Id, req.RequesterID)
	if !fill {
		return twoStepBlocked(cards, actingUser.Username, reason, p.webhookProgressHeader(req.Exercise), func(title, notice string) *model.MessageAttachment {
			cardRequester := requester
			if cardRequester == nil {
				cardRequester = &model.User{Username: requesterUsername(nil, req.RequesterID)}
			}
			cardChannel := channel
			if cardChannel == nil {
				cardChannel = &model.Channel{Name: req.ChannelID}
			}
			return p.webhookApprovalAttachmentWithTitledNotice(req, cardRequester, cardChannel, title, notice)
		})
	}

	// Re-check what submit checked, before either step, so neither step is
	// filled on a request that can no longer be carried out. A failed check
	// leaves the request and its steps as they are, so it can be denied.
	if msg := p.webhookApprovalBlocker(req, requester, requesterErr, channel, channelErr); msg != "" {
		return decisionResult{Reply: msg}
	}

	newState := p.applyTwoStepApproval(req.twoStepState, step, actingUser, model.GetMillis())
	if !newState.complete() {
		newReq := *req
		newReq.twoStepState = newState
		return p.recordFirstApproval(cards, key, rawReq, &newReq, step, ticketProgress{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Title: "Webhook Request Update",
			Text:  fmt.Sprintf("Your %s webhook request for **%s** received the %s approval; awaiting the other approval.", req.WebhookType, escapeMarkdown(req.DisplayName), step),
		}, p.webhookProgressHeader(req.Exercise), func() *model.MessageAttachment { return p.webhookApprovalAttachment(&newReq, requester, channel) })
	}

	if msg := p.webhookCreatorBlocker(actingUser.Id, channel.TeamId, req.WebhookType); msg != "" {
		return decisionResult{Reply: msg}
	}

	if res, ok := p.claimRecord(key, rawReq, cards, "webhook request"); !ok {
		return res
	}

	dmMsg, hookID, createErr := p.createWebhookForRequest(req, actingUser.Id)
	if createErr != nil {
		p.API.LogError("failed to create webhook on approval", "error", createErr.Error())
		if restoreErr := p.putPendingRequestKV(key, rawReq); restoreErr != nil {
			p.API.LogError("failed to restore webhook request after create failure", "error", restoreErr.Error())
			return p.lostRequest(cards, pendingKindWebhook, req.RequesterID, actingUser.Username,
				fmt.Sprintf("Could not create the webhook (%s), and the pending request could not be saved — ask the requester to resubmit.", createErr.Error()))
		}
		notice := func(clicked bool) string {
			return fmt.Sprintf("Couldn't create the webhook: %s. The request is still pending — %s.", createErr.Error(), retryText(clicked))
		}
		p.approveFailed(cards, fmt.Sprintf("@%s gave final approval for the %s webhook \"%s\", but it could not be created", actingUser.Username, req.WebhookType, escapeMarkdown(req.DisplayName)), createErr)
		// The cards are for clicking, whoever ran into the failure.
		result := p.repaintCards(cards, key, notice(clickedPostID != ""),
			p.webhookRetryHeader(req.Exercise),
			p.webhookApprovalAttachmentWithNotice(req, requester, channel, notice(true)))
		result.audited = true
		return result
	}
	p.releasePending(pendingKindWebhook, req.RequesterID, req.ID)
	if req.Exercise && !p.recordExerciseWebhook(req.TeamID, exerciseWebhook{ID: hookID, Type: req.WebhookType}, actingUser.Id) {
		return p.closeAfterTeardown(cards, req.RequesterID, req.DMRootPostID, req.DMChannelID)
	}
	// Best-effort: reopen the requester DM if submit-time open failed.
	if req.DMChannelID == "" {
		if dm, dmErr := p.API.GetDirectChannel(req.RequesterID, p.botUserID); dmErr != nil {
			p.API.LogWarn("failed to open DM for webhook URL delivery", "user_id", req.RequesterID, "error", dmErr.Error())
		} else {
			req.DMChannelID = dm.Id
		}
	}

	// Deliver via the existing ticket thread. If DM channel is missing for
	// an incoming webhook (secret URL), delete the hook.
	if req.WebhookType == webhookTypeIncoming && req.DMChannelID == "" {
		p.API.LogError("webhook created but no DM channel for URL delivery", "request_id", req.ID)
		if delErr := p.deleteWebhook(req.WebhookType, hookID, actingUser.Id); delErr != nil {
			p.API.LogError("failed to delete webhook after URL delivery failure", "request_id", req.ID, "error", delErr.Error())
			return p.endUndelivered(cards,
				fmt.Sprintf("⚠️ Fully approved, but the URL could not be delivered and the %s webhook **%s** could not be removed automatically — an admin should delete it.", req.WebhookType, escapeMarkdown(req.DisplayName)),
				false, webhookUndeliveredTicket(req))
		}
		return p.endUndelivered(cards,
			fmt.Sprintf("⚠️ Fully approved, but the URL could not be delivered, so the %s webhook **%s** was removed. Ask the requester to submit again.", req.WebhookType, escapeMarkdown(req.DisplayName)),
			true, webhookUndeliveredTicket(req))
	}

	outcome := fmt.Sprintf("✅ Fully approved (security + system) for %s. %s webhook **%s** created.", requesterUsername(requester, req.RequesterID), req.WebhookType, escapeMarkdown(req.DisplayName))
	cardText := fmt.Sprintf("Fully approved (security + system). %s", dmMsg)
	event := eventApproved
	detail := map[string]any{"webhook_type": req.WebhookType}
	if req.WebhookType == webhookTypeIncoming {
		// Incoming HookID is the secret URL; identify via transfer handle after index write.
	} else {
		detail["hook_id"] = hookID
	}
	// Index the delivered hook so Transfer/Retire can find it later. A
	// failure doesn't undo the approval, but approvers are told.
	if idxErr := p.writeWebhookIndex(req, hookID, actingUser.Id); idxErr != nil {
		event = eventApprovedPartial
		warn := "It could not be added to the Transfer/Retire list; a System Admin can manage it in the System Console."
		outcome += " ⚠️ " + warn
		cardText += " ⚠️ " + warn
		detail["problems"] = []string{warn}
	} else if req.WebhookType == webhookTypeIncoming {
		if entry, loadErr := p.loadWebhookIndex(hookID); loadErr == nil && entry != nil && entry.TransferHandle != "" {
			detail["transfer_handle"] = entry.TransferHandle
		}
	}
	p.decisionEvent(cards, event, fmt.Sprintf("@%s gave final approval; %s webhook \"%s\" created for %s",
		actingUser.Username, req.WebhookType, escapeMarkdown(req.DisplayName), requesterUsername(requester, req.RequesterID)), detail)
	return p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Approved: true, ApproverUsername: actingUser.Username,
		CardTitle:  exerciseLabel(req.Exercise) + "Webhook Request Approved",
		CardText:   cardText,
		StatusLine: outcome,
	})
}

// botUndeliveredTicket closes a bot request's ticket whose token couldn't
// be delivered.
func botUndeliveredTicket(req *botRequest) ticketClose {
	return ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		CardTitle: exerciseLabel(req.Exercise) + "Bot Account Request Not Completed",
		CardText:  fmt.Sprintf("Your request for bot **@%s** was approved, but its token could not be delivered to you, so it was not completed. Submit it again.", req.Username),
	}
}

// webhookUndeliveredTicket closes a webhook request's ticket whose URL
// couldn't be delivered.
func webhookUndeliveredTicket(req *webhookRequest) ticketClose {
	return ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		CardTitle: exerciseLabel(req.Exercise) + "Webhook Request Not Completed",
		CardText:  fmt.Sprintf("Your %s webhook request for **%s** was approved, but its URL could not be delivered to you, so it was not completed. Submit it again.", req.WebhookType, escapeMarkdown(req.DisplayName)),
	}
}
