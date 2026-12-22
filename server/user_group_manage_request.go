package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	kvUserGroupManageRequestPrefix  = "usergroup_manage_request_"
	kvUserGroupManageClaimPrefix    = "usergroup_manage_claim_"
	userGroupManageDialogCallbackID = "user_group_manage_request"
	userGroupListPageSize           = 200

	userGroupManageActionAdd    = "add"
	userGroupManageActionRemove = "remove"
	userGroupManageActionModify = "modify" // still fulfilled for in-flight tickets; hub/dialog no longer offer it

	fieldUserGroupID     = "group_id"
	fieldUserGroupAction = "action"
)

// userGroupManageRequest adds or removes members on an existing custom user
// group. Same toggle and approvers as create (see canApprove). Only custom
// groups are managed — LDAP and plugin-synced groups are refused. Legacy
// "modify" (display name / description) tickets may still fulfill if pending.
type userGroupManageRequest struct {
	ID          string `json:"id"`
	RequesterID string `json:"requester_id"`
	GroupID     string `json:"group_id"`
	GroupName   string `json:"group_name"`
	Action      string `json:"action"`

	NomineeIDs []string `json:"nominee_ids,omitempty"` // add / remove

	NewDisplayName string `json:"new_display_name,omitempty"` // modify
	NewDescription string `json:"new_description,omitempty"`  // modify
	SetDescription bool   `json:"set_description,omitempty"`  // modify: description was set (allows clearing)

	Reason    string `json:"reason,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
	Exercise  bool   `json:"exercise,omitempty"`

	ApprovalPostID    string `json:"approval_post_id,omitempty"`
	ApprovalChannelID string `json:"approval_channel_id,omitempty"`
	DMRootPostID      string `json:"dm_root_post_id,omitempty"`
	DMChannelID       string `json:"dm_channel_id,omitempty"`
}

func (r *userGroupManageRequest) pendingFields() (string, string, *int64) {
	return r.ID, r.RequesterID, &r.CreatedAt
}

// pendingKey is the group id so one group has one open manage ticket at a time.
func (r *userGroupManageRequest) pendingKey() string { return r.GroupID }

// userGroupManageInput is the submit payload for a manage request.
type userGroupManageInput struct {
	GroupID        string
	Action         string
	NomineeIDs     []string
	NewDisplayName string
	NewDescription string
	SetDescription bool
	Reason         string
}

func (p *Plugin) submitUserGroupManageRequest(requesterID string, in userGroupManageInput) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindUserGroupManage, requesterID)
	defer sa.done(&submitErr)

	if !p.getConfiguration().RequestEnabled(requestTypeUserGroupManage) {
		return "", errors.New(userGroupRequestsDisabledMsg)
	}
	requester, appErr := p.API.GetUser(requesterID)
	if appErr != nil || requester == nil {
		return "", errors.New("could not load your account; try again")
	}
	if requester.IsGuest() {
		return "", errors.New("guests can't request user group updates")
	}

	groupID := strings.TrimSpace(in.GroupID)
	if !model.IsValidId(groupID) {
		return "", errors.New("pick a user group")
	}
	group, err := p.loadManageableCustomGroup(groupID)
	if err != nil {
		return "", err
	}
	if p.isSecurityApproverPoolGroup(group) {
		return "", errors.New(reservedSecurityApproverGroupMsg)
	}

	action := strings.TrimSpace(strings.ToLower(in.Action))
	req := &userGroupManageRequest{
		ID:          model.NewId(),
		RequesterID: requesterID,
		GroupID:     groupID,
		GroupName:   group.GetName(),
		Action:      action,
		Reason:      strings.TrimSpace(in.Reason),
		CreatedAt:   model.GetMillis(),
	}
	if err = checkTextLen("reason", in.Reason, maxReasonLen); err != nil {
		return "", err
	}

	switch action {
	case userGroupManageActionAdd, userGroupManageActionRemove:
		nominees := dedupeNonEmpty(in.NomineeIDs)
		if len(nominees) == 0 {
			return "", errors.New("pick at least one person")
		}
		if err = checkIDList(nominees, "people"); err != nil {
			return "", err
		}
		if action == userGroupManageActionAdd {
			if err = p.checkNominees(nominees, nomineeRules{role: "a group member", allowGuests: true}); err != nil {
				return "", err
			}
		}
		req.NomineeIDs = nominees
	default:
		// modify is no longer accepted on submit (hub/dialog dropped it);
		// fulfill still applies in-flight modify tickets.
		return "", errors.New("pick an action: add or remove")
	}
	sa.built(req, requester)

	if held, holdErr := p.userGroupManagePendingElsewhere(req.GroupID, ""); holdErr != nil {
		return "", errors.Wrap(holdErr, "could not check for an open update on this group")
	} else if held {
		return "", errors.New("there's already a pending update ticket for this user group")
	}

	if err = p.reservePending(pendingKindUserGroupManage, req.RequesterID, newPendingEntry(req), p.getConfiguration()); err != nil {
		return "", err
	}
	if err = p.storeUserGroupManageRequest(req); err != nil {
		p.releasePending(pendingKindUserGroupManage, req.RequesterID, req.ID)
		p.API.LogError("failed to store user group manage request", "error", err.Error())
		return "", errors.New("could not save your request; try again")
	}
	if err = p.claimUserGroupManageSlot(req.GroupID, req.ID); err != nil {
		p.deletePendingRequestKV(kvUserGroupManageRequestPrefix + req.ID)
		p.releasePending(pendingKindUserGroupManage, req.RequesterID, req.ID)
		return "", err
	}
	sa.markStored()
	rawBefore, snapErr := json.Marshal(req)
	if snapErr != nil {
		p.deletePendingRequestKV(kvUserGroupManageRequestPrefix + req.ID)
		p.releaseUserGroupManageSlot(req.GroupID, req.ID)
		p.releasePending(pendingKindUserGroupManage, req.RequesterID, req.ID)
		return "", errors.Wrap(snapErr, "failed to snapshot user group manage request")
	}

	approvalPostID, approvalChannelID, err := p.postUserGroupManageApprovalRequest(req, requester)
	if err != nil {
		p.deletePendingRequestKV(kvUserGroupManageRequestPrefix + req.ID)
		p.releaseUserGroupManageSlot(req.GroupID, req.ID)
		p.releasePending(pendingKindUserGroupManage, req.RequesterID, req.ID)
		p.API.LogError("failed to post user group manage request", "error", err.Error())
		return "", errors.New("could not send your request to the approvers; try again or contact a System Admin")
	}
	if approvalPostID == "" {
		p.resolveCardsIfHandled(pendingKindUserGroupManage, req.ID)
	}
	req.ApprovalPostID = approvalPostID
	req.ApprovalChannelID = approvalChannelID

	req.DMRootPostID, req.DMChannelID = p.postTicketCreatedDM(req.RequesterID,
		p.userGroupManageApprovalAttachment(req, requester), ticketSubmittedIntro("user group update request"), req.ID)

	p.persistTicketPosts(ticketPersist{
		KVKey: kvUserGroupManageRequestPrefix + req.ID, RawBefore: rawBefore, Record: req,
		RequestID: req.ID, Label: "user group manage request",
		Thread: ticketThread{
			ApprovalPostID: approvalPostID, ApprovalChannelID: approvalChannelID,
			DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Kind: requestTypeUserGroupManage,
		},
	})

	return "Your user group update request has been submitted for approval. You'll be notified once an approver responds.", nil
}

// loadManageableCustomGroup loads a group and refuses anything that is not a
// live custom group (LDAP and plugin-synced groups are managed elsewhere).
func (p *Plugin) loadManageableCustomGroup(groupID string) (*model.Group, error) {
	group, appErr := p.API.GetGroup(groupID)
	if appErr != nil || group == nil {
		return nil, errors.New("could not find that user group")
	}
	if group.DeleteAt != 0 {
		return nil, errors.New("that user group has been deleted")
	}
	if group.Source != model.GroupSourceCustom {
		return nil, errors.New("only custom user groups can be managed here; this group is synced (LDAP or plugin-managed)")
	}
	return group, nil
}

// userGroupManagePendingElsewhere reports whether another open manage ticket
// already covers groupID. Per-user reservePending alone cannot see another
// requester's list. Tickets past Request expiry no longer hold the group.
func (p *Plugin) userGroupManagePendingElsewhere(groupID, excludeID string) (bool, error) {
	prefix := kvUserGroupManageRequestPrefix
	keys, err := p.listRequestKeys()
	if err != nil {
		return false, err
	}
	now := model.GetMillis()
	days := p.getConfiguration().ExpiryDays()
	for _, key := range keys {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		id := strings.TrimPrefix(key, prefix)
		if id == "" || id == excludeID {
			continue
		}
		raw, appErr := p.API.KVGet(key)
		if appErr != nil {
			return false, errors.Wrap(appErr, "failed to load user group manage request while checking duplicates")
		}
		if raw == nil {
			continue
		}
		var req userGroupManageRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			continue
		}
		if req.GroupID != groupID {
			continue
		}
		if requestExpired(req.CreatedAt, days, now) {
			continue
		}
		return true, nil
	}
	return false, nil
}

// claimUserGroupManageSlot atomically reserves groupID for one open manage
// ticket. Soft scans alone race under concurrent submit. A missing holder
// record is only taken over when its lease has expired (so mid-fulfill and
// mid-restore stay protected).
func (p *Plugin) claimUserGroupManageSlot(groupID, requestID string) error {
	if groupID == "" || requestID == "" {
		return errors.New("missing group or request id for manage claim")
	}
	key := kvUserGroupManageClaimPrefix + groupID
	fresh := manageClaim{requestID: requestID, phase: managePhaseHeld, leaseAt: model.GetMillis()}
	ok, appErr := p.API.KVCompareAndSet(key, nil, fresh.encode())
	if appErr != nil {
		return errors.Wrap(appErr, "failed to claim user group for update")
	}
	if ok {
		return nil
	}
	raw, getErr := p.API.KVGet(key)
	if getErr != nil {
		return errors.Wrap(getErr, "failed to inspect user group manage claim")
	}
	claim := parseManageClaim(raw)
	if claim.requestID == requestID {
		return nil
	}
	if claim.requestID != "" {
		holder, _, holderErr := p.loadUserGroupManageRequest(claim.requestID)
		if holderErr != nil {
			return errors.Wrap(holderErr, "failed to check user group manage claim holder")
		}
		now := model.GetMillis()
		if holder != nil {
			if !requestExpired(holder.CreatedAt, p.getConfiguration().ExpiryDays(), now) {
				return errors.New("there's already a pending update ticket for this user group")
			}
			// Expired record still owns the claim. Refuse while fulfill /
			// restore is in flight with a live lease — otherwise a submit
			// can CAS over A|fulfilling and leave two tickets on one group.
			if claim.phase != managePhaseHeld && !claim.leaseExpired(now) {
				return errors.New("there's already a pending update ticket for this user group")
			}
		} else if !claim.leaseExpired(now) {
			// Record gone: mid-fulfill / mid-restore until the lease ages out.
			return errors.New("there's already a pending update ticket for this user group")
		}
		held, holdErr := p.userGroupManagePendingElsewhere(groupID, requestID)
		if holdErr != nil {
			return errors.Wrap(holdErr, "failed to check for an open update on this group")
		}
		if held {
			return errors.New("there's already a pending update ticket for this user group")
		}
	}
	ok, appErr = p.API.KVCompareAndSet(key, raw, fresh.encode())
	if appErr != nil {
		return errors.Wrap(appErr, "failed to claim user group for update")
	}
	if !ok {
		return errors.New("there's already a pending update ticket for this user group")
	}
	return nil
}

// releaseUserGroupManageSlot drops the manage claim when this request owns it.
func (p *Plugin) releaseUserGroupManageSlot(groupID, requestID string) {
	if groupID == "" || requestID == "" {
		return
	}
	key := kvUserGroupManageClaimPrefix + groupID
	for range manageClaimCASRetries {
		raw, appErr := p.API.KVGet(key)
		if appErr != nil {
			p.API.LogWarn("failed to read user group manage claim for release", "group_id", groupID, "request_id", requestID, "error", appErr.Error())
			continue
		}
		if raw == nil {
			return
		}
		claim := parseManageClaim(raw)
		if claim.requestID != requestID {
			return
		}
		ok, setErr := p.API.KVCompareAndSet(key, raw, nil)
		if setErr != nil {
			p.API.LogWarn("failed to clear user group manage claim", "group_id", groupID, "request_id", requestID, "error", setErr.Error())
			continue
		}
		if ok {
			return
		}
	}
	p.API.LogError("could not release user group manage claim; later updates for this group may be blocked until the claim is cleared", "group_id", groupID, "request_id", requestID)
}

func (p *Plugin) storeUserGroupManageRequest(req *userGroupManageRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return errors.Wrap(err, "failed to marshal user group manage request")
	}
	if err := p.putPendingRequestKV(kvUserGroupManageRequestPrefix+req.ID, data); err != nil {
		return errors.Wrap(err, "failed to store user group manage request")
	}
	return nil
}

func (p *Plugin) loadUserGroupManageRequest(id string) (*userGroupManageRequest, []byte, error) {
	data, appErr := p.API.KVGet(kvUserGroupManageRequestPrefix + id)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load user group manage request")
	}
	if data == nil {
		return nil, nil, nil
	}
	var req userGroupManageRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, nil, errors.Wrap(err, "failed to unmarshal user group manage request")
	}
	return &req, data, nil
}

func (p *Plugin) postUserGroupManageApprovalRequest(req *userGroupManageRequest, requester *model.User) (postID, channelID string, err error) {
	ch := p.ensureUserGroupApprovalChannel()
	return p.postApprovalAttachment(
		req.ID,
		p.userGroupManageApprovalAttachment(req, requester),
		p.userGroupApprovalHeader(ch, "user group update request", req.Exercise),
		ch,
	)
}

func userGroupManageActionLabel(action string) string {
	switch action {
	case userGroupManageActionAdd:
		return "Add members"
	case userGroupManageActionRemove:
		return "Remove members"
	case userGroupManageActionModify:
		return "Edit details"
	default:
		return action
	}
}

func (p *Plugin) userGroupManageApprovalAttachment(req *userGroupManageRequest, requester *model.User) *model.MessageAttachment {
	fields := []*model.MessageAttachmentField{
		{Title: "Requested by", Value: fmt.Sprintf("@%s", requester.Username), Short: true},
		{Title: "Group", Value: fmt.Sprintf("`@%s`", req.GroupName), Short: true},
		{Title: "Action", Value: userGroupManageActionLabel(req.Action), Short: true},
	}
	switch req.Action {
	case userGroupManageActionAdd:
		fields = append(fields, &model.MessageAttachmentField{Title: "Members to add", Value: p.mentionBulletList(req.NomineeIDs), Short: false})
	case userGroupManageActionRemove:
		fields = append(fields, &model.MessageAttachmentField{Title: "Members to remove", Value: p.mentionBulletList(req.NomineeIDs), Short: false})
	case userGroupManageActionModify:
		if req.NewDisplayName != "" {
			fields = append(fields, &model.MessageAttachmentField{Title: "New display name", Value: escapeMarkdown(req.NewDisplayName), Short: false})
		}
		if req.SetDescription {
			value := escapeMarkdown(req.NewDescription)
			if value == "" {
				value = "_(cleared)_"
			}
			fields = append(fields, &model.MessageAttachmentField{Title: "New description", Value: value, Short: false})
		}
	}
	if req.Reason != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Reason", Value: escapeMarkdown(req.Reason), Short: false})
	}
	siteURL := "/plugins/" + manifest.Id
	return &model.MessageAttachment{
		Title:   exerciseLabel(req.Exercise) + "User group update request",
		Color:   "#166DE0",
		Fields:  fields,
		Footer:  requestIDFooter(req.ID),
		Actions: p.userGroupManageApprovalActions(req.ID, siteURL),
	}
}

func (p *Plugin) userGroupManageApprovalActions(requestID, siteURL string) []*model.PostAction {
	return []*model.PostAction{
		{
			Id: "approve", Name: "Approve", Type: model.PostActionTypeButton, Style: "primary",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeApproveUserGroupManage,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
		{
			Id: "deny", Name: "Deny", Type: model.PostActionTypeButton, Style: "danger",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeDenyUserGroupManage,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
	}
}

// userGroupManageApprovalBlocker re-checks a manage request at approve time.
func (p *Plugin) userGroupManageApprovalBlocker(req *userGroupManageRequest) string {
	requester, requesterErr := p.API.GetUser(req.RequesterID)
	if msg := p.requesterBlocker(req.RequesterID, requester, requesterErr); msg != "" {
		return msg
	}
	group, err := p.loadManageableCustomGroup(req.GroupID)
	if err != nil {
		return err.Error() + " Deny this request instead."
	}
	if p.isSecurityApproverPoolGroup(group) {
		return reservedSecurityApproverGroupMsg + " Deny this request instead."
	}
	if req.Action == userGroupManageActionAdd {
		if err := p.checkNominees(req.NomineeIDs, nomineeRules{role: "a group member", allowGuests: true}); err != nil {
			return err.Error()
		}
	}
	return ""
}

// fulfillUserGroupManageRequest applies the change. Returns a human summary of
// what happened and any member user IDs that failed.
func (p *Plugin) fulfillUserGroupManageRequest(req *userGroupManageRequest) (string, []string, error) {
	switch req.Action {
	case userGroupManageActionAdd:
		// One at a time so a single bad user ID does not drop the rest of the
		// roster (same pattern as createUserGroup).
		var failed []string
		var added []string
		for _, userID := range req.NomineeIDs {
			if userID == "" {
				continue
			}
			if _, appErr := p.API.UpsertGroupMembers(req.GroupID, []string{userID}); appErr != nil {
				p.API.LogWarn("failed to add group member", "group_id", req.GroupID, "user_id", userID, "error", appErr.Error())
				failed = append(failed, userID)
				continue
			}
			added = append(added, userID)
		}
		if len(added) == 0 && len(failed) > 0 {
			return "", failed, errors.New("failed to add any of the requested members")
		}
		return fmt.Sprintf("Added %s to **@%s**", p.mentionList(added), req.GroupName), failed, nil
	case userGroupManageActionRemove:
		var failed []string
		var removed []string
		for _, userID := range req.NomineeIDs {
			if userID == "" {
				continue
			}
			if _, appErr := p.API.DeleteGroupMember(req.GroupID, userID); appErr != nil {
				// Already gone is a no-op success — the ticket's goal is met.
				if isNotFound(appErr) {
					removed = append(removed, userID)
					continue
				}
				p.API.LogWarn("failed to remove group member", "group_id", req.GroupID, "user_id", userID, "error", appErr.Error())
				failed = append(failed, userID)
				continue
			}
			removed = append(removed, userID)
		}
		if len(removed) == 0 && len(failed) > 0 {
			return "", failed, errors.New("failed to remove any of the requested members")
		}
		return fmt.Sprintf("Removed %s from **@%s**", p.mentionList(removed), req.GroupName), failed, nil
	case userGroupManageActionModify:
		group, err := p.loadManageableCustomGroup(req.GroupID)
		if err != nil {
			return "", nil, err
		}
		if req.NewDisplayName != "" {
			group.DisplayName = req.NewDisplayName
		}
		if req.SetDescription {
			group.Description = req.NewDescription
		}
		if _, appErr := p.API.UpdateGroup(group); appErr != nil {
			return "", nil, errors.Wrap(appErr, "failed to update the group")
		}
		return fmt.Sprintf("Updated details for **@%s**", req.GroupName), nil, nil
	default:
		return "", nil, errors.Errorf("unknown action %q", req.Action)
	}
}

// openUserGroupManageRequestDialog opens the interactive manage dialog for a
// specific group. The group id travels in dialog State so approvers act on the
// exact group, not a name the requester could change mid-flight.
func (p *Plugin) openUserGroupManageRequestDialog(triggerID, groupID string) error {
	dialog := model.Dialog{
		CallbackId:       userGroupManageDialogCallbackID,
		Title:            "Update a User Group",
		SubmitLabel:      "Submit request",
		State:            groupID,
		IntroductionText: "Request a change to a custom user group. Pick **Add members** or **Remove members**, then choose people below. An approver reviews it before it's applied.",
		Elements: []model.DialogElement{
			{
				DisplayName: "Action",
				Name:        fieldUserGroupAction,
				Type:        "select",
				Options: []*model.PostActionOptions{
					{Text: "Add members", Value: userGroupManageActionAdd},
					{Text: "Remove members", Value: userGroupManageActionRemove},
				},
			},
			{
				DisplayName: "Members",
				Name:        fieldUserGroupMembers,
				Type:        "select",
				DataSource:  "users",
				MultiSelect: true,
				Optional:    true,
				HelpText:    "People to add or remove (for the Add / Remove actions).",
			},
			{
				DisplayName: "Reason",
				Name:        "reason",
				Type:        "textarea",
				Optional:    true,
			},
		},
	}
	if appErr := p.API.OpenInteractiveDialog(model.OpenDialogRequest{
		TriggerId: triggerID,
		URL:       fmt.Sprintf("/plugins/%s%s", manifest.Id, routeUserGroupManageDialog),
		Dialog:    dialog,
	}); appErr != nil {
		return appErr
	}
	return nil
}

// decideUserGroupManageRequest approves or denies a user group manage request.
func (p *Plugin) decideUserGroupManageRequest(actingUserID, requestID, clickedPostID string, approve bool) decisionResult {
	actingUser, appErr := p.API.GetUser(actingUserID)
	if appErr != nil {
		return decisionResult{Reply: "Could not verify your identity."}
	}
	if !p.canApprove(actingUser) {
		return decisionResult{Reply: "You don't have permission to approve or deny user group requests. A System Admin, or a Team Admin of the approval team when enabled, can approve it."}
	}

	req, rawReq, err := p.loadUserGroupManageRequest(requestID)
	if err != nil {
		p.API.LogError("failed to load user group manage request", "error", err.Error())
		return decisionResult{Reply: "Could not load that request."}
	}
	if req == nil {
		return decisionResult{Reply: alreadyHandledText}
	}
	if approve && req.RequesterID == actingUser.Id && !actingUser.IsSystemAdmin() {
		return decisionResult{Reply: ownRequestText}
	}
	if msg := p.decisionRefusal(clickedPostID, req.ApprovalPostID, req.ID, requestTypeUserGroupManage, approve); msg != "" {
		return decisionResult{Reply: msg}
	}

	p.refreshTicketThread(ticketThread{
		RequestID: req.ID, ApprovalPostID: req.ApprovalPostID, ApprovalChannelID: req.ApprovalChannelID,
		DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID, Kind: requestTypeUserGroupManage,
	})

	cards := newDecisionCards(req.ID, clickedPostID, req.ApprovalPostID).
		withSubject(pendingKindUserGroupManage, req.RequesterID, actingUser, req, req.Exercise)

	if days := p.getConfiguration().ExpiryDays(); requestExpired(req.CreatedAt, days, model.GetMillis()) {
		requester, _ := p.API.GetUser(req.RequesterID)
		res := p.expireRequest(cards, expiredRequest{
			kvKey: kvUserGroupManageRequestPrefix + req.ID, raw: rawReq, kind: pendingKindUserGroupManage,
			requestID: req.ID, requesterID: req.RequesterID,
			dmRootID: req.DMRootPostID, dmChannelID: req.DMChannelID, days: days,
			cardTitle: exerciseLabel(req.Exercise) + "User Group Update Request Expired",
			cardText:  fmt.Sprintf("Your update request for user group **@%s** expired before it was reviewed. Submit it again if you still need it.", req.GroupName),
			audit: fmt.Sprintf("@%s closed the user group update request for @%s from %s, which was not reviewed within %d days",
				actingUser.Username, req.GroupName, requesterUsername(requester, req.RequesterID), days),
		})
		// Only release when we won the expire claim; a lost race means another
		// approver still owns the manage slot for fulfillment.
		if res.Reply == expiredText {
			p.releaseUserGroupManageSlot(req.GroupID, req.ID)
		}
		return res
	}

	if approve {
		if msg := p.userGroupManageApprovalBlocker(req); msg != "" {
			return decisionResult{Reply: msg}
		}
		created, claimBytes, beginErr := p.beginManageFulfill(req.GroupID, req.ID)
		if beginErr != nil {
			if errors.Is(beginErr, errManageClaimLost) {
				return decisionResult{Reply: "Another update ticket now owns this group. Deny this request instead."}
			}
			if errors.Is(beginErr, errManageFulfillInFlight) {
				return decisionResult{Reply: "This request is already being carried out. Wait for that attempt to finish, then reload the card."}
			}
			p.API.LogError("failed to mark user group manage request as being carried out", "request_id", req.ID, "error", beginErr.Error())
			return decisionResult{Reply: "Could not process that request; try Approve again."}
		}
		res, ok := p.claimRecord(kvUserGroupManageRequestPrefix+req.ID, rawReq, cards, "user group manage request")
		if !ok {
			p.undoManageFulfill(req.GroupID, req.ID, created, claimBytes)
			return res
		}

		requester, _ := p.API.GetUser(req.RequesterID)
		summary, failed, fulfillErr := p.fulfillUserGroupManageRequest(req)
		if fulfillErr != nil {
			if restoreErr := p.restoreManageAfterFulfillFailure(req); restoreErr != nil {
				p.API.LogError("failed to restore user group manage request after failure", "error", restoreErr.Error())
				p.releaseUserGroupManageSlot(req.GroupID, req.ID)
				return p.lostRequest(cards, pendingKindUserGroupManage, req.RequesterID, actingUser.Username,
					fulfillErr.Error()+" The pending request could not be saved either; ask the requester to submit it again.")
			}
			p.approveFailed(cards, fmt.Sprintf("@%s approved a user group update for @%s, but it failed", actingUser.Username, req.GroupName), fulfillErr)
			return decisionResult{audited: true, Reply: fmt.Sprintf("Could not apply the update: %s. The request is still pending.", fulfillErr.Error())}
		}
		p.releasePending(pendingKindUserGroupManage, req.RequesterID, req.ID)
		p.releaseUserGroupManageSlot(req.GroupID, req.ID)

		event, problems := eventApproved, ""
		if len(failed) > 0 {
			verb := "changed"
			switch req.Action {
			case userGroupManageActionAdd:
				verb = "added"
			case userGroupManageActionRemove:
				verb = "removed"
			}
			event, problems = eventApprovedPartial, fmt.Sprintf("; some members could not be %s: %s", verb, p.mentionList(failed))
		}
		outcome := fmt.Sprintf("✅ Approved by @%s for %s. %s.%s", actingUser.Username, requesterUsername(requester, req.RequesterID), summary, problems)
		p.decisionEvent(cards, event, fmt.Sprintf("@%s updated user group @%s (requested by %s): %s%s",
			actingUser.Username, req.GroupName, requesterUsername(requester, req.RequesterID), userGroupManageActionLabel(req.Action), problems),
			map[string]any{"group_id": req.GroupID, "action": req.Action, "failed_member_ids": failed})
		return p.finish(cards, "", outcome, ticketClose{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Approved: true, ApproverUsername: actingUser.Username,
			CardTitle:  exerciseLabel(req.Exercise) + "User Group Update Request Approved",
			CardText:   fmt.Sprintf("Approved by @%s. %s.%s", actingUser.Username, summary, problems),
			StatusLine: outcome,
		})
	}

	if res, ok := p.claimRecord(kvUserGroupManageRequestPrefix+req.ID, rawReq, cards, "user group manage request"); !ok {
		return res
	}
	requester, _ := p.API.GetUser(req.RequesterID)
	p.releasePending(pendingKindUserGroupManage, req.RequesterID, req.ID)
	p.releaseUserGroupManageSlot(req.GroupID, req.ID)
	outcome := fmt.Sprintf("❌ Denied by @%s for %s. User group update for **@%s** (%s).",
		actingUser.Username, requesterUsername(requester, req.RequesterID), req.GroupName, strings.ToLower(userGroupManageActionLabel(req.Action)))
	p.decisionEvent(cards, eventDenied, fmt.Sprintf("@%s denied a user group update for @%s", actingUser.Username, req.GroupName), nil)
	return p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Approved: false, ApproverUsername: actingUser.Username,
		CardTitle:  exerciseLabel(req.Exercise) + "User Group Update Request Denied",
		CardText:   fmt.Sprintf("Denied by @%s. Your update for user group **@%s** was not approved. Reply to this thread if you'd like more information.", actingUser.Username, req.GroupName),
		StatusLine: outcome,
	})
}
