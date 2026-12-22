package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	kvBugReportRequestPrefix = "bug_report_request_"

	bugReportCategoryBug      = "bug"
	bugReportCategoryFeedback = "feedback"

	bugReportAboutGeneral = "general"

	bugReportRequestsDisabledMsg = "Bug and feedback reports are currently disabled by an administrator."

	// bugReportMigratingPrefix marks ApprovalPostID while a sweeper owns the
	// move into Mattermost: Bug Reports. Empty→empty CAS would otherwise let
	// two sweepers both post replacement cards. The claim is stamped with the
	// time it was taken (see newBugReportMigrateClaim) so a crash or restart
	// between claim and commit cannot leave a record migrating forever.
	bugReportMigratingPrefix = "__migrating__:"

	// bugReportMigratingTTL is how long a migrating claim is honored before a
	// later sweep treats the claiming sweeper as dead and reclaims it. The
	// move itself is a handful of API calls, so a claim this old means the
	// process that took it never finished.
	bugReportMigratingTTL = 10 * time.Minute
)

// newBugReportMigrateClaim builds a migrating-claim token stamped with now
// (Unix millis) and a nonce, so a later sweep can tell a live claim from one
// a crashed sweeper left behind.
func newBugReportMigrateClaim(now int64) string {
	return fmt.Sprintf("%s%d:%s", bugReportMigratingPrefix, now, model.NewId())
}

// bugReportMigrateClaimStale reports whether a migrating-claim token is old
// enough (or legacy / malformed) that the sweeper that set it is presumed
// dead, so another sweep may reclaim the record. Legacy claims written before
// the timestamp existed are always stale so they can never stick.
func bugReportMigrateClaimStale(token string, now int64) bool {
	rest, ok := strings.CutPrefix(token, bugReportMigratingPrefix)
	if !ok {
		return false
	}
	tsStr, _, hasSep := strings.Cut(rest, ":")
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if !hasSep || err != nil {
		return true
	}
	return now-ts >= bugReportMigratingTTL.Milliseconds()
}

// bugReportRequest is a user's report about Request Hub itself. It posts into
// Mattermost: Bug Reports for System Admins to Acknowledge (not approve/deny).
type bugReportRequest struct {
	ID          string `json:"id"`
	RequesterID string `json:"requester_id"`
	// Category is bug or feedback.
	Category string `json:"category"`
	// AboutKind is the request type the reporter was using, or "general".
	AboutKind string `json:"about_kind"`
	// AboutOptions is what they picked on that form (prefix, team, etc.).
	AboutOptions string `json:"about_options,omitempty"`
	// RelatedRequestID links another RH request they own (SA may link any).
	RelatedRequestID string `json:"related_request_id,omitempty"`
	Description      string `json:"description"`
	CreatedAt        int64  `json:"created_at,omitempty"`
	Exercise         bool   `json:"exercise,omitempty"`

	ApprovalPostID    string `json:"approval_post_id,omitempty"`
	ApprovalChannelID string `json:"approval_channel_id,omitempty"`
	DMRootPostID      string `json:"dm_root_post_id,omitempty"`
	DMChannelID       string `json:"dm_channel_id,omitempty"`
}

func (r *bugReportRequest) pendingFields() (string, string, *int64) {
	return r.ID, r.RequesterID, &r.CreatedAt
}

// pendingKey is unique per report so a user may file more than one at once.
func (r *bugReportRequest) pendingKey() string {
	return r.ID
}

func bugReportCategoryLabel(category string) string {
	switch category {
	case bugReportCategoryFeedback:
		return "Feedback"
	default:
		return "Bug"
	}
}

func bugReportAboutLabel(about string) string {
	if about == "" || about == bugReportAboutGeneral {
		return "General / other"
	}
	return kindLabel(about)
}

// relatedRequestVisible reports whether userID may link relatedID: own
// requests always, any request when the caller is a System Admin.
func (p *Plugin) relatedRequestVisible(userID, relatedID string, asAdmin bool) error {
	if relatedID == "" {
		return nil
	}
	if !model.IsValidId(relatedID) {
		return errors.New("the related request ID isn't valid")
	}
	if h, err := p.loadHistory(relatedID); err != nil {
		return errors.New("could not look up that related request; try again")
	} else if h != nil {
		if asAdmin || h.RequesterID == userID {
			return nil
		}
		return errors.New("you can only link one of your own requests")
	}
	kind, rec, _, err := p.findPendingRequest(relatedID)
	if err != nil {
		return errors.New("could not look up that related request; try again")
	}
	if rec == nil || kind == "" {
		return errors.New("no request with that ID was found")
	}
	if asAdmin || recordRequesterID(rec) == userID {
		return nil
	}
	return errors.New("you can only link one of your own requests")
}

func (p *Plugin) checkBugReportInput(requesterID string, category, aboutKind, aboutOptions, relatedID, description string, asAdmin bool) (string, string, string, string, string, error) {
	category = strings.TrimSpace(strings.ToLower(category))
	switch category {
	case bugReportCategoryBug, bugReportCategoryFeedback:
	default:
		return "", "", "", "", "", errors.New("pick Bug or Feedback")
	}
	aboutKind = strings.TrimSpace(aboutKind)
	if aboutKind == "" {
		aboutKind = bugReportAboutGeneral
	}
	switch aboutKind {
	case bugReportAboutGeneral,
		pendingKindChannel, pendingKindAdmin, pendingKindTeam, pendingKindTeamAdmin,
		pendingKindTeamMember, pendingKindTeamGuest, pendingKindBot, pendingKindBotManage, pendingKindWebhook,
		pendingKindBotTransfer, pendingKindWebhookTransfer,
		pendingKindUserGroup, pendingKindUserGroupManage,
		pendingKindAuditExport:
		// ok
	case requestTypeChannelAdmin:
		aboutKind = pendingKindAdmin
	default:
		return "", "", "", "", "", errors.New("pick which Request Hub area this is about")
	}
	aboutOptions = strings.TrimSpace(aboutOptions)
	if err := checkTextLen("what you selected", aboutOptions, maxDescriptionLen); err != nil {
		return "", "", "", "", "", err
	}
	description = strings.TrimSpace(description)
	if description == "" {
		return "", "", "", "", "", errors.New("describe the bug or feedback")
	}
	if err := checkTextLen("description", description, maxDescriptionLen); err != nil {
		return "", "", "", "", "", err
	}
	relatedID = strings.TrimSpace(relatedID)
	if err := p.relatedRequestVisible(requesterID, relatedID, asAdmin); err != nil {
		return "", "", "", "", "", err
	}
	return category, aboutKind, aboutOptions, relatedID, description, nil
}

// submitBugReportRequest files a bug or feedback report into Mattermost: Bug Reports.
func (p *Plugin) submitBugReportRequest(requesterID, category, aboutKind, aboutOptions, relatedID, description string) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindBugReport, requesterID)
	defer sa.done(&submitErr)

	if !p.getConfiguration().RequestEnabled(requestTypeBugReport) {
		return "", errors.New(bugReportRequestsDisabledMsg)
	}
	requester, appErr := p.API.GetUser(requesterID)
	if appErr != nil || requester == nil {
		return "", errors.New("could not load your account; try again")
	}
	category, aboutKind, aboutOptions, relatedID, description, err := p.checkBugReportInput(
		requesterID, category, aboutKind, aboutOptions, relatedID, description, requester.IsSystemAdmin())
	if err != nil {
		return "", err
	}

	req := &bugReportRequest{
		ID:               model.NewId(),
		RequesterID:      requesterID,
		Category:         category,
		AboutKind:        aboutKind,
		AboutOptions:     aboutOptions,
		RelatedRequestID: relatedID,
		Description:      description,
		CreatedAt:        model.GetMillis(),
	}
	sa.built(req, requester)
	if err = p.reservePending(pendingKindBugReport, req.RequesterID, newPendingEntry(req), p.getConfiguration()); err != nil {
		return "", err
	}
	if err = p.storeBugReportRequest(req); err != nil {
		p.releasePending(pendingKindBugReport, req.RequesterID, req.ID)
		p.API.LogError("failed to store bug report", "error", err.Error())
		return "", errors.New("could not save your report; try again")
	}
	sa.markStored()
	rawBefore, snapErr := json.Marshal(req)
	if snapErr != nil {
		p.deletePendingRequestKV(kvBugReportRequestPrefix + req.ID)
		p.releasePending(pendingKindBugReport, req.RequesterID, req.ID)
		return "", errors.Wrap(snapErr, "failed to snapshot bug report")
	}

	// nil channel → postApprovalAttachment DMs every System Admin (same
	// fallback as other request types when Approval team is unset).
	bugChannel := p.ensureBugReportChannel()
	mention := p.systemAdminMentions()
	msg := mention + " — @" + requester.Username + " filed a Request Hub " + strings.ToLower(bugReportCategoryLabel(req.Category)) + " report."
	approvalPostID, approvalChannelID, err := p.postApprovalAttachment(req.ID, p.bugReportAttachment(req, requester),
		msg, bugChannel)
	if err != nil {
		p.deletePendingRequestKV(kvBugReportRequestPrefix + req.ID)
		p.releasePending(pendingKindBugReport, req.RequesterID, req.ID)
		p.API.LogError("failed to post bug report", "error", err.Error())
		return "", errors.New("could not send your report; try again or contact a System Admin")
	}
	req.ApprovalPostID = approvalPostID
	req.ApprovalChannelID = approvalChannelID

	req.DMRootPostID, req.DMChannelID = p.postTicketCreatedDM(req.RequesterID,
		p.bugReportAttachment(req, requester), ticketAcknowledgedIntro("bug/feedback report"), req.ID)

	p.persistTicketPosts(ticketPersist{
		KVKey: kvBugReportRequestPrefix + req.ID, RawBefore: rawBefore, Record: req,
		RequestID: req.ID, Label: "bug report",
		Thread: ticketThread{
			ApprovalPostID: approvalPostID, ApprovalChannelID: approvalChannelID,
			DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Kind: requestTypeBugReport,
		},
	})
	if bugChannel == nil {
		return "Your report was sent to System Admins by direct message (no bug reports channel yet). Reply in your DM thread to add context; you'll get a DM update when a System Admin acknowledges it.", nil
	}
	return "Your report was sent to Mattermost: Bug Reports. Reply in your DM thread to add context; you'll get a DM update when a System Admin acknowledges it.", nil
}

// redactBugReportAuditCards moves every open bug report that still lives in
// the audit channel or was DM'd to System Admins into Mattermost: Bug Reports
// so review stays System Admin-only with a working bidirectional thread.
// Returns false when Mattermost: Bug Reports could not be ensured while open
// reports still need moving — callers must not seed Team Admins into audit
// until this returns true (legacy cards would otherwise leak to TAs).
func (p *Plugin) redactBugReportAuditCards() bool {
	keys, err := p.listRequestKeys()
	if err != nil {
		p.API.LogWarn("bug report migration: could not list open requests", "error", err.Error())
		return false
	}
	var bugKeys []string
	for _, key := range keys {
		if strings.HasPrefix(key, kvBugReportRequestPrefix) {
			bugKeys = append(bugKeys, key)
		}
	}
	if len(bugKeys) == 0 {
		return true
	}
	bugChannel := p.ensureBugReportChannel()
	if bugChannel == nil {
		p.API.LogWarn("bug report migration: Mattermost: Bug Reports unavailable; holding Team Admin audit seeding")
		return false
	}
	for _, key := range bugKeys {
		p.migrateBugReportCard(key, bugChannel)
	}
	return !p.openBugReportsOutsideBugChannel(bugKeys, bugChannel.Id)
}

// openBugReportsOutsideBugChannel is true when any listed report is still
// parked outside Mattermost: Bug Reports (including an in-flight migrate lock).
func (p *Plugin) openBugReportsOutsideBugChannel(keys []string, bugChannelID string) bool {
	for _, key := range keys {
		raw, appErr := p.API.KVGet(key)
		if appErr != nil || raw == nil {
			continue
		}
		var req bugReportRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return true
		}
		if strings.HasPrefix(req.ApprovalPostID, bugReportMigratingPrefix) {
			return true
		}
		if req.ApprovalChannelID != bugChannelID || req.ApprovalPostID == "" {
			return true
		}
	}
	return false
}

// auditChannelHasOpenBugCards reports whether an open bug report card is
// currently posted in the audit channel. That is the only state that is
// unsafe to seed Team Admins into: a report DM'd to System Admins, or one
// mid-migration (its channel is cleared under the migrating claim), is not in
// the audit channel and must not hold seeding back. Read failures fail closed
// so an unreadable record never silently exposes a card.
func (p *Plugin) auditChannelHasOpenBugCards(auditChannelID string) bool {
	if auditChannelID == "" {
		return false
	}
	keys, err := p.listRequestKeys()
	if err != nil {
		p.API.LogWarn("bug report audit check: could not list open requests", "error", err.Error())
		return true
	}
	for _, key := range keys {
		if !strings.HasPrefix(key, kvBugReportRequestPrefix) {
			continue
		}
		raw, appErr := p.API.KVGet(key)
		if appErr != nil || raw == nil {
			continue
		}
		var req bugReportRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			p.API.LogWarn("bug report audit check: could not read record", "key", key, "error", err.Error())
			return true
		}
		if req.ApprovalChannelID == auditChannelID && req.ApprovalPostID != "" &&
			!strings.HasPrefix(req.ApprovalPostID, bugReportMigratingPrefix) {
			return true
		}
	}
	return false
}

// migrateBugReportCard re-posts one open bug report into Mattermost: Bug
// Reports when it is not already there. CAS-claims with a unique migrating
// token so concurrent sweepers cannot both post; deletes old cards, posts a
// fresh root, then CAS-commits the new IDs. A failed final CAS deletes the
// replacement post this attempt created.
func (p *Plugin) migrateBugReportCard(key string, bugChannel *model.Channel) {
	if bugChannel == nil {
		return
	}
	raw, appErr := p.API.KVGet(key)
	if appErr != nil || raw == nil {
		return
	}
	var req bugReportRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		p.API.LogWarn("bug report migration: could not read record", "key", key, "error", err.Error())
		return
	}
	if req.ApprovalChannelID == bugChannel.Id && req.ApprovalPostID != "" &&
		!strings.HasPrefix(req.ApprovalPostID, bugReportMigratingPrefix) {
		return
	}
	migrating := strings.HasPrefix(req.ApprovalPostID, bugReportMigratingPrefix)
	if migrating && !bugReportMigrateClaimStale(req.ApprovalPostID, model.GetMillis()) {
		// Another sweeper owns the move and is still within the TTL; leave it.
		return
	}

	cards, cardErr := p.loadApprovalCards(req.ID)
	if cardErr != nil {
		p.API.LogWarn("bug report migration: could not load cards", "request_id", req.ID, "error", cardErr.Error())
		return
	}
	// A migrating token in ApprovalPostID is a claim, not a real post; only a
	// genuine card ID should join the delete set.
	if req.ApprovalPostID != "" && !migrating && !slices.Contains(cards, req.ApprovalPostID) {
		cards = append(cards, req.ApprovalPostID)
	}

	claimToken := newBugReportMigrateClaim(model.GetMillis())
	claimedReq := req
	claimedReq.ApprovalPostID = claimToken
	claimedReq.ApprovalChannelID = ""
	data, marshalErr := json.Marshal(&claimedReq)
	if marshalErr != nil {
		p.API.LogWarn("bug report migration: could not rewrite record", "request_id", req.ID, "error", marshalErr.Error())
		return
	}
	claimed, appErr := p.API.KVCompareAndSet(key, raw, data)
	if appErr != nil {
		p.API.LogWarn("bug report migration: could not claim record", "request_id", req.ID, "error", appErr.Error())
		return
	}
	if !claimed {
		return
	}

	p.deleteApprovalCardPosts(cards)
	p.deleteApprovalCards(req.ID)

	requester, _ := p.API.GetUser(req.RequesterID)
	mention := p.systemAdminMentions()
	msg := mention + " — @" + requesterUsername(requester, req.RequesterID) + " filed a Request Hub " +
		strings.ToLower(bugReportCategoryLabel(req.Category)) + " report."
	postID, channelID, postErr := p.postApprovalAttachment(req.ID,
		p.bugReportAttachment(&claimedReq, requesterOrPlaceholder(requester, req.RequesterID)),
		msg, bugChannel)
	if postErr != nil {
		p.API.LogWarn("bug report migration: could not post to Mattermost: Bug Reports",
			"request_id", req.ID, "error", postErr.Error())
		// Release the claim so a later sweep can retry.
		released := req
		released.ApprovalPostID = ""
		released.ApprovalChannelID = ""
		if releasedData, err := json.Marshal(&released); err == nil {
			_, _ = p.API.KVCompareAndSet(key, data, releasedData)
		}
		return
	}

	moved := claimedReq
	moved.ApprovalPostID = postID
	moved.ApprovalChannelID = channelID
	movedData, movedErr := json.Marshal(&moved)
	if movedErr != nil {
		p.API.LogWarn("bug report migration: could not store new card IDs", "request_id", req.ID, "error", movedErr.Error())
		if delErr := p.API.DeletePost(postID); delErr != nil {
			p.API.LogWarn("bug report migration: could not delete orphan replacement card",
				"request_id", req.ID, "post_id", postID, "error", delErr.Error())
		}
		return
	}
	// CAS against the migrating claim so an acknowledge that deleted the
	// record between claim and save cannot resurrect it via plain KVSet.
	saved, saveErr := p.API.KVCompareAndSet(key, data, movedData)
	if saveErr != nil {
		p.API.LogWarn("bug report migration: could not save migrated record", "request_id", req.ID, "error", saveErr.Error())
		if delErr := p.API.DeletePost(postID); delErr != nil {
			p.API.LogWarn("bug report migration: could not delete orphan replacement card",
				"request_id", req.ID, "post_id", postID, "error", delErr.Error())
		}
		return
	}
	if !saved {
		p.API.LogWarn("bug report migration: record changed during move; deleting this attempt's card", "request_id", req.ID)
		if delErr := p.API.DeletePost(postID); delErr != nil {
			p.API.LogWarn("bug report migration: could not delete orphan replacement card",
				"request_id", req.ID, "post_id", postID, "error", delErr.Error())
		}
		return
	}
	p.registerTicketThread(ticketThread{
		ApprovalPostID: postID, ApprovalChannelID: channelID,
		DMRootPostID: moved.DMRootPostID, DMChannelID: moved.DMChannelID,
		Kind: requestTypeBugReport, RequestID: req.ID,
	})
	p.API.LogInfo("bug report migration: card moved to Mattermost: Bug Reports",
		"request_id", req.ID, "channel_id", channelID)
}

func (p *Plugin) bugReportAttachment(req *bugReportRequest, requester *model.User) *model.MessageAttachment {
	fields := []*model.MessageAttachmentField{
		{Title: "Reported by", Value: "@" + requester.Username, Short: true},
		{Title: "Type", Value: bugReportCategoryLabel(req.Category), Short: true},
		{Title: "About", Value: bugReportAboutLabel(req.AboutKind), Short: true},
	}
	if req.RelatedRequestID != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Related request", Value: "`" + req.RelatedRequestID + "`", Short: true})
	}
	if req.AboutOptions != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "What they selected", Value: escapeMarkdown(req.AboutOptions), Short: false})
	}
	fields = append(fields, &model.MessageAttachmentField{Title: "Description", Value: escapeMarkdown(req.Description), Short: false})

	siteURL := "/plugins/" + manifest.Id
	return &model.MessageAttachment{
		Title:  "Request Hub " + bugReportCategoryLabel(req.Category) + " report",
		Text:   "System Admins: acknowledge once you've seen this. There is nothing to approve or deny.",
		Color:  colorPending,
		Fields: fields,
		Footer: requestIDFooter(req.ID),
		Actions: []*model.PostAction{{
			Id: "acknowledge", Name: "Acknowledge", Type: model.PostActionTypeButton, Style: "primary",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeAcknowledgeBugReport,
				Context: map[string]any{actionContextRequestID: req.ID},
			},
		}},
	}
}

func (p *Plugin) storeBugReportRequest(req *bugReportRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return errors.Wrap(err, "failed to marshal bug report")
	}
	if err := p.putPendingRequestKV(kvBugReportRequestPrefix+req.ID, data); err != nil {
		return errors.Wrap(err, "failed to store bug report")
	}
	return nil
}

func (p *Plugin) loadBugReportRequest(id string) (*bugReportRequest, []byte, error) {
	data, appErr := p.API.KVGet(kvBugReportRequestPrefix + id)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load bug report")
	}
	if data == nil {
		return nil, nil, nil
	}
	var req bugReportRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, nil, errors.Wrap(err, "failed to unmarshal bug report")
	}
	return &req, data, nil
}

// decideBugReportRequest handles /approve (as Acknowledge) and /deny (refused).
func (p *Plugin) decideBugReportRequest(actingUserID, requestID, clickedPostID string, approve bool) decisionResult {
	if !approve {
		return decisionResult{Reply: "Bug and feedback reports can't be denied. Use Acknowledge, or ask the reporter to withdraw."}
	}
	return p.decideAcknowledgeBugReport(actingUserID, requestID, clickedPostID)
}

// decideAcknowledgeBugReport closes a bug/feedback report for a System Admin.
func (p *Plugin) decideAcknowledgeBugReport(actingUserID, requestID, clickedPostID string) decisionResult {
	actingUser, appErr := p.API.GetUser(actingUserID)
	if appErr != nil {
		return decisionResult{Reply: "Could not verify your identity."}
	}
	if !actingUser.IsSystemAdmin() {
		return decisionResult{Reply: "Only System Admins can acknowledge bug and feedback reports."}
	}
	req, rawReq, err := p.loadBugReportRequest(requestID)
	if err != nil {
		p.API.LogError("failed to load bug report", "error", err.Error())
		return decisionResult{Reply: "Could not load that report."}
	}
	if req == nil {
		return decisionResult{Reply: alreadyHandledText}
	}
	if clickedPostID != "" {
		if msg := p.cardRefusal(clickedPostID, req.ApprovalPostID, req.ID); msg != "" {
			return decisionResult{Reply: msg}
		}
	}

	p.refreshTicketThread(ticketThread{
		RequestID:         req.ID,
		ApprovalPostID:    req.ApprovalPostID,
		ApprovalChannelID: req.ApprovalChannelID,
		DMRootPostID:      req.DMRootPostID,
		DMChannelID:       req.DMChannelID,
		Kind:              requestTypeBugReport,
	})
	cards := newDecisionCards(req.ID, clickedPostID, req.ApprovalPostID).
		withSubject(pendingKindBugReport, req.RequesterID, actingUser, req, false)
	requester, _ := p.API.GetUser(req.RequesterID)

	if days := p.getConfiguration().ExpiryDays(); requestExpired(req.CreatedAt, days, model.GetMillis()) {
		return p.expireRequest(cards, expiredRequest{
			kvKey: kvBugReportRequestPrefix + req.ID, raw: rawReq, kind: pendingKindBugReport,
			requestID: req.ID, requesterID: req.RequesterID, dmRootID: req.DMRootPostID, dmChannelID: req.DMChannelID, days: days,
			cardTitle: "Bug/Feedback Report Expired",
			cardText:  "Your report expired before a System Admin acknowledged it. Submit it again if you still need it seen.",
			audit: fmt.Sprintf("@%s closed the %s report from %s, which was not reviewed within %d days",
				actingUser.Username, strings.ToLower(bugReportCategoryLabel(req.Category)), requesterUsername(requester, req.RequesterID), days),
		})
	}
	if res, ok := p.claimRecord(kvBugReportRequestPrefix+req.ID, rawReq, cards, "bug report"); !ok {
		return res
	}
	p.releasePending(pendingKindBugReport, req.RequesterID, req.ID)

	note := fmt.Sprintf("@%s acknowledged the %s report from %s",
		actingUser.Username, strings.ToLower(bugReportCategoryLabel(req.Category)), requesterUsername(requester, req.RequesterID))
	p.decisionEvent(cards, eventAcknowledged, note, map[string]any{
		"acknowledged_by_id": actingUser.Id,
		"acknowledged_by":    actingUser.Username,
		"category":           req.Category,
		"about_kind":         req.AboutKind,
	})
	outcome := fmt.Sprintf("✅ Acknowledged by @%s", actingUser.Username)
	return p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Acknowledged: true, ApproverUsername: actingUser.Username,
		CardTitle:   "Report Acknowledged",
		CardText:    fmt.Sprintf("Acknowledged by @%s. Thanks for the report.", actingUser.Username),
		StatusLine:  outcome,
		ThreadReply: fmt.Sprintf("✅ **Acknowledged** by @%s.", actingUser.Username),
	})
}

// handleAcknowledgeBugReport handles the Acknowledge button on a bug report card.
func (p *Plugin) handleAcknowledgeBugReport(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireActionUserID(w, r)
	if !ok {
		return
	}
	var request model.PostActionIntegrationRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeJSON(w, model.PostActionIntegrationResponse{EphemeralText: "Invalid action request. Please try again."})
		return
	}
	if request.PostId == "" {
		writeJSON(w, model.PostActionIntegrationResponse{EphemeralText: buttonNotOnCardText})
		return
	}
	requestID := p.actionRequestID(&request)
	writeDecision(w, p.decideAcknowledgeBugReport(userID, requestID, request.PostId))
}

// handleSubmitBugReportWebapp takes the Report a Bug / Feedback form.
func (p *Plugin) handleSubmitBugReportWebapp(w http.ResponseWriter, r *http.Request) {
	if !p.getConfiguration().RequestEnabled(requestTypeBugReport) {
		writeJSON(w, map[string]string{"error": bugReportRequestsDisabledMsg})
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var payload struct {
		Category         string `json:"category"`
		AboutKind        string `json:"about_kind"`
		AboutOptions     string `json:"about_options"`
		RelatedRequestID string `json:"related_request_id"`
		Description      string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	msg, err := p.submitBugReportRequest(userID, payload.Category, payload.AboutKind, payload.AboutOptions, payload.RelatedRequestID, payload.Description)
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, map[string]string{"message": msg})
}

// handleMyRequests lists the caller's pending requests for the related-request picker.
func (p *Plugin) handleMyRequests(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	summaries, _, err := p.listOwnRequests(userID, 50)
	if err != nil {
		p.API.LogError("failed to list own requests", "user_id", userID, "error", err.Error())
		http.Error(w, "could not list your requests", http.StatusInternalServerError)
		return
	}
	out := make([]map[string]any, 0, len(summaries))
	for _, s := range summaries {
		out = append(out, map[string]any{
			"id":      s.ID,
			"kind":    s.Kind,
			"summary": s.Summary,
		})
	}
	writeJSON(w, out)
}

const (
	bugReportDialogCallbackID = "bug_report_dialog"
	fieldBugCategory          = "bug_category"
	fieldBugAbout             = "bug_about"
	fieldBugOptions           = "bug_options"
	fieldBugRelated           = "bug_related"
	fieldBugDescription       = "bug_description"
)

func (p *Plugin) openBugReportDialog(triggerID string) error {
	aboutOpts := []*model.PostActionOptions{
		{Text: "General / other", Value: bugReportAboutGeneral},
		{Text: "Channel", Value: pendingKindChannel},
		{Text: "Channel Admin", Value: pendingKindAdmin},
		{Text: "Team creation", Value: pendingKindTeam},
		{Text: "Team Admin", Value: pendingKindTeamAdmin},
		{Text: "Team member", Value: pendingKindTeamMember},
		{Text: "Guest invite", Value: pendingKindTeamGuest},
		{Text: "Bot account", Value: pendingKindBot},
		{Text: "Bot update", Value: pendingKindBotManage},
		{Text: "Webhook", Value: pendingKindWebhook},
		{Text: "Bot transfer / retire", Value: pendingKindBotTransfer},
		{Text: "Webhook transfer / retire", Value: pendingKindWebhookTransfer},
		{Text: "User group", Value: pendingKindUserGroup},
		{Text: "User group update", Value: pendingKindUserGroupManage},
		{Text: "Audit export", Value: pendingKindAuditExport},
	}
	dialog := model.Dialog{
		CallbackId:       bugReportDialogCallbackID,
		Title:            "Report a Bug or Feedback",
		IntroductionText: "Tell System Admins about a Request Hub problem or suggestion. This is not an approval ticket.",
		SubmitLabel:      "Submit report",
		Elements: []model.DialogElement{
			{
				DisplayName: "Report type",
				Name:        fieldBugCategory,
				Type:        "select",
				Options: []*model.PostActionOptions{
					{Text: "Bug", Value: bugReportCategoryBug},
					{Text: "Feedback", Value: bugReportCategoryFeedback},
				},
				Default: bugReportCategoryBug,
			},
			{
				DisplayName: "About which area",
				Name:        fieldBugAbout,
				Type:        "select",
				Options:     aboutOpts,
				Default:     bugReportAboutGeneral,
			},
			{
				DisplayName: "What you selected",
				Name:        fieldBugOptions,
				Type:        "textarea",
				Optional:    true,
				HelpText:    "Prefix, team, channel, bot name, or other options you chose on the form.",
				MaxLength:   maxDescriptionLen,
			},
			{
				DisplayName: "Related request ID",
				Name:        fieldBugRelated,
				Type:        "text",
				Optional:    true,
				HelpText:    "Optional. One of your Request Hub request IDs (from your ticket DM or /list). System Admins may link anyone's.",
				MaxLength:   26,
			},
			{
				DisplayName: "Description",
				Name:        fieldBugDescription,
				Type:        "textarea",
				Placeholder: "What went wrong, or what would you change?",
				MaxLength:   maxDescriptionLen,
			},
		},
	}
	if appErr := p.API.OpenInteractiveDialog(model.OpenDialogRequest{
		TriggerId: triggerID,
		URL:       "/plugins/" + manifest.Id + routeBugReportDialog,
		Dialog:    dialog,
	}); appErr != nil {
		return errors.Wrap(appErr, "failed to open bug report dialog")
	}
	return nil
}

func (p *Plugin) handleBugReportDialogSubmit(w http.ResponseWriter, r *http.Request) {
	if !p.getConfiguration().RequestEnabled(requestTypeBugReport) {
		writeJSON(w, model.SubmitDialogResponse{Error: bugReportRequestsDisabledMsg})
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var request model.SubmitDialogRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	submission := request.Submission
	str := func(name string) string {
		v, _ := submission[name].(string)
		return v
	}
	msg, err := p.submitBugReportRequest(userID, str(fieldBugCategory), str(fieldBugAbout), str(fieldBugOptions), str(fieldBugRelated), str(fieldBugDescription))
	if err != nil {
		writeJSON(w, model.SubmitDialogResponse{Error: err.Error()})
		return
	}
	writeJSON(w, model.SubmitDialogResponse{})
	_ = p.API.SendEphemeralPost(userID, &model.Post{ChannelId: request.ChannelId, Message: msg})
}

func (p *Plugin) executeBugReportCommand(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	if !p.getConfiguration().RequestEnabled(requestTypeBugReport) {
		return ephemeralResponse(bugReportRequestsDisabledMsg), nil
	}
	if err := p.openBugReportDialog(args.TriggerId); err != nil {
		p.API.LogError("failed to open bug report dialog", "error", err.Error())
		return ephemeralResponse("Could not open the report form. Try again, or use Request Hub in the channel header."), nil
	}
	return &model.CommandResponse{}, nil
}
