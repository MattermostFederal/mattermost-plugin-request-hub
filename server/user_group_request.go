package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	kvUserGroupRequestPrefix  = "usergroup_request_"
	userGroupDialogCallbackID = "user_group_request"

	userGroupApprovalChannelName        = "mattermost-usergroup-requests"
	userGroupApprovalChannelDisplayName = "Mattermost: User Group Requests"

	userGroupRequestsDisabledMsg = "User group requests are currently disabled by an administrator."

	fieldUserGroupName        = "name"
	fieldUserGroupMembers     = "members"
	fieldUserGroupDescription = "description"
)

// validGroupName mirrors model.validGroupnameChars: a mentionable custom group
// name is lowercase letters, digits, dot, dash and underscore.
var validGroupName = regexp.MustCompile(`^[a-z0-9.\-_]+$`)

// userGroupRequest is a pending request to create a custom Mattermost user
// group. Approved by System Admins, and by approval-team Team Admins when
// AllowTeamAdminApprovers is on (see canApprove). Only custom groups are
// created here — never LDAP or plugin-synced groups.
type userGroupRequest struct {
	ID          string   `json:"id"`
	RequesterID string   `json:"requester_id"`
	DisplayName string   `json:"display_name"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	MemberIDs   []string `json:"member_ids,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	CreatedAt   int64    `json:"created_at,omitempty"`
	Exercise    bool     `json:"exercise,omitempty"`

	ApprovalPostID    string `json:"approval_post_id,omitempty"`
	ApprovalChannelID string `json:"approval_channel_id,omitempty"`
	DMRootPostID      string `json:"dm_root_post_id,omitempty"`
	DMChannelID       string `json:"dm_channel_id,omitempty"`
}

func (r *userGroupRequest) pendingFields() (string, string, *int64) {
	return r.ID, r.RequesterID, &r.CreatedAt
}

// pendingKey identifies a user group request by its handle, so one group name
// has one open request per user at a time.
func (r *userGroupRequest) pendingKey() string { return strings.ToLower(r.Name) }

// normalizeUserGroupName trims and validates a custom group handle against
// Mattermost's group name rules.
func normalizeUserGroupName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		return "", errors.New("a group handle (name) is required")
	}
	if len(name) > model.GroupNameMaxLength {
		return "", errors.Errorf("the group handle must be %d characters or fewer", model.GroupNameMaxLength)
	}
	if !validGroupName.MatchString(name) {
		return "", errors.New("the group handle can only use lowercase letters, numbers, dots, dashes and underscores")
	}
	return name, nil
}

// userGroupInput is the submit payload for a create request.
type userGroupInput struct {
	DisplayName string
	Name        string
	Description string
	MemberIDs   []string
	Reason      string
}

func (p *Plugin) submitUserGroupRequest(requesterID string, in userGroupInput) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindUserGroup, requesterID)
	defer sa.done(&submitErr)

	if !p.getConfiguration().RequestEnabled(requestTypeUserGroup) {
		return "", errors.New(userGroupRequestsDisabledMsg)
	}

	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		return "", errors.New("a display name is required")
	}
	if err := checkTextLen("display name", displayName, model.GroupDisplayNameMaxLength); err != nil {
		return "", err
	}
	name, err := normalizeUserGroupName(in.Name)
	if err != nil {
		return "", err
	}
	if p.reservedSecurityApproverGroupName(name) {
		return "", errors.New(reservedSecurityApproverGroupMsg)
	}
	description := strings.TrimSpace(in.Description)
	if err = checkTextLen("description", description, model.GroupDescriptionMaxLength); err != nil {
		return "", err
	}
	if err = checkTextLen("reason", in.Reason, maxReasonLen); err != nil {
		return "", err
	}

	members := dedupeNonEmpty(in.MemberIDs)
	if len(members) == 0 {
		return "", errors.New("add at least one member; a user group needs people in it")
	}
	if err = checkIDList(members, "group members"); err != nil {
		return "", err
	}
	if err = p.checkNominees(members, nomineeRules{role: "a group member", allowGuests: true}); err != nil {
		return "", err
	}

	if msg := p.userGroupNameTakenMsg(name); msg != "" {
		return "", errors.New(msg)
	}

	requester, appErr := p.API.GetUser(requesterID)
	if appErr != nil {
		p.API.LogWarn("failed to load requesting user", "user_id", requesterID, "error", appErr.Error())
		return "", errors.New("could not load your account; try again")
	}

	req := &userGroupRequest{
		ID:          model.NewId(),
		RequesterID: requesterID,
		DisplayName: displayName,
		Name:        name,
		Description: description,
		MemberIDs:   members,
		Reason:      strings.TrimSpace(in.Reason),
		CreatedAt:   model.GetMillis(),
	}
	sa.built(req, requester)

	entry := newPendingEntry(req)
	if err = p.reservePending(pendingKindUserGroup, req.RequesterID, entry, p.getConfiguration()); err != nil {
		return "", err
	}
	if err = p.storeUserGroupRequest(req); err != nil {
		p.releasePending(pendingKindUserGroup, req.RequesterID, req.ID)
		p.API.LogError("failed to store user group request", "error", err.Error())
		return "", errors.New("could not save your request; try again")
	}
	sa.markStored()
	rawBefore, snapErr := json.Marshal(req)
	if snapErr != nil {
		p.deletePendingRequestKV(kvUserGroupRequestPrefix + req.ID)
		p.releasePending(pendingKindUserGroup, req.RequesterID, req.ID)
		return "", errors.Wrap(snapErr, "failed to snapshot user group request")
	}

	approvalPostID, approvalChannelID, err := p.postUserGroupApprovalRequest(req, requester)
	if err != nil {
		p.deletePendingRequestKV(kvUserGroupRequestPrefix + req.ID)
		p.releasePending(pendingKindUserGroup, req.RequesterID, req.ID)
		p.API.LogError("failed to post user group request for approval", "error", err.Error())
		return "", errors.New("could not send your request to the approvers; try again or contact a System Admin")
	}
	if approvalPostID == "" {
		p.resolveCardsIfHandled(pendingKindUserGroup, req.ID)
	}
	req.ApprovalPostID = approvalPostID
	req.ApprovalChannelID = approvalChannelID

	req.DMRootPostID, req.DMChannelID = p.postTicketCreatedDM(req.RequesterID,
		p.userGroupApprovalAttachment(req, requester), ticketSubmittedIntro("user group request"), req.ID)

	p.persistTicketPosts(ticketPersist{
		KVKey: kvUserGroupRequestPrefix + req.ID, RawBefore: rawBefore, Record: req,
		RequestID: req.ID, Label: "user group request",
		Thread: ticketThread{
			ApprovalPostID: approvalPostID, ApprovalChannelID: approvalChannelID,
			DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Kind: requestTypeUserGroup,
		},
	})

	return "Your user group request has been submitted for approval. You'll be notified once an approver responds.", nil
}

// userGroupNameTakenMsg returns a refusal when a live group with name already
// exists, or "" when the handle is free (including soft-deleted custom groups,
// which createUserGroup renames out of the way). Soft-deleted LDAP/plugin
// groups still hold the unique name, so those are refused. A lookup error is
// treated as free so a transient failure does not block submit; approve re-checks.
func (p *Plugin) userGroupNameTakenMsg(name string) string {
	existing, appErr := p.API.GetGroupByName(name)
	if appErr != nil || existing == nil {
		return ""
	}
	if existing.DeleteAt == 0 {
		return fmt.Sprintf("a user group with the handle %s already exists", inlineCode(name))
	}
	if existing.Source != model.GroupSourceCustom {
		return fmt.Sprintf("a deleted synced group still holds the handle %s; restore or rename it in System Console", inlineCode(name))
	}
	return ""
}

func (p *Plugin) storeUserGroupRequest(req *userGroupRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return errors.Wrap(err, "failed to marshal user group request")
	}
	if err := p.putPendingRequestKV(kvUserGroupRequestPrefix+req.ID, data); err != nil {
		return errors.Wrap(err, "failed to store user group request")
	}
	return nil
}

func (p *Plugin) loadUserGroupRequest(id string) (*userGroupRequest, []byte, error) {
	data, appErr := p.API.KVGet(kvUserGroupRequestPrefix + id)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load user group request")
	}
	if data == nil {
		return nil, nil, nil
	}
	var req userGroupRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, nil, errors.Wrap(err, "failed to unmarshal user group request")
	}
	return &req, data, nil
}

func (p *Plugin) postUserGroupApprovalRequest(req *userGroupRequest, requester *model.User) (postID, channelID string, err error) {
	ch := p.ensureUserGroupApprovalChannel()
	return p.postApprovalAttachment(
		req.ID,
		p.userGroupApprovalAttachment(req, requester),
		p.userGroupApprovalHeader(ch, "user group request", req.Exercise),
		ch,
	)
}

// userGroupApprovalHeader mentions who can act on a user group card: System
// Admins, plus approval-team Team Admins when AllowTeamAdminApprovers is on
// (same set as canApprove). Seeds those Team Admins into the channel first.
func (p *Plugin) userGroupApprovalHeader(ch *model.Channel, kind string, exercise bool) string {
	teamAdmins := ch != nil && p.getConfiguration().AllowTeamAdminApprovers
	if teamAdmins {
		p.addTeamApproversToChannel(ch.TeamId, ch.Id)
	}
	if exercise {
		if teamAdmins {
			return exerciseMarker + ": a " + kind + " needs your review."
		}
		return exerciseMarker + ": a " + kind + " needs System Admin review."
	}
	if teamAdmins {
		if mentions := p.mentionList(p.adminApproverIDs(ch.TeamId)); mentions != "" {
			return mentions + " — a " + kind + " needs your review."
		}
	}
	return p.systemAdminMentions() + " — a " + kind + " needs System Admin review."
}

func (p *Plugin) userGroupApprovalAttachment(req *userGroupRequest, requester *model.User) *model.MessageAttachment {
	fields := []*model.MessageAttachmentField{
		{Title: "Requested by", Value: fmt.Sprintf("@%s", requester.Username), Short: true},
		{Title: "Group", Value: fmt.Sprintf("%s (`@%s`)", escapeMarkdown(req.DisplayName), req.Name), Short: true},
	}
	if req.Description != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Description", Value: escapeMarkdown(req.Description), Short: false})
	}
	if len(req.MemberIDs) > 0 {
		fields = append(fields, &model.MessageAttachmentField{Title: "Initial members", Value: p.mentionBulletList(req.MemberIDs), Short: false})
	}
	if req.Reason != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Reason", Value: escapeMarkdown(req.Reason), Short: false})
	}
	siteURL := "/plugins/" + manifest.Id
	return &model.MessageAttachment{
		Title:   exerciseLabel(req.Exercise) + "User group request",
		Color:   "#166DE0",
		Fields:  fields,
		Footer:  requestIDFooter(req.ID),
		Actions: p.userGroupApprovalActions(req.ID, siteURL),
	}
}

func (p *Plugin) userGroupApprovalActions(requestID, siteURL string) []*model.PostAction {
	return []*model.PostAction{
		{
			Id: "approve", Name: "Approve", Type: model.PostActionTypeButton, Style: "primary",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeApproveUserGroup,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
		{
			Id: "deny", Name: "Deny", Type: model.PostActionTypeButton, Style: "danger",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeDenyUserGroup,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
	}
}

// userGroupApprovalBlocker re-checks a create request at approve time: the
// requester must still be active, the members valid, and the handle free.
func (p *Plugin) userGroupApprovalBlocker(req *userGroupRequest) string {
	requester, requesterErr := p.API.GetUser(req.RequesterID)
	if msg := p.requesterBlocker(req.RequesterID, requester, requesterErr); msg != "" {
		return msg
	}
	if p.reservedSecurityApproverGroupName(req.Name) {
		return reservedSecurityApproverGroupMsg + " Deny this request instead."
	}
	if msg := p.userGroupNameTakenMsg(req.Name); msg != "" {
		return msg + " Deny this request instead."
	}
	if err := p.checkNominees(req.MemberIDs, nomineeRules{role: "a group member", allowGuests: true}); err != nil {
		return err.Error()
	}
	return ""
}

const reservedSecurityApproverGroupMsg = "that group name is reserved for the security approver pool; manage it in System Console under Two-step approval"

// reservedSecurityApproverGroupName reports whether name matches the configured
// two-step security pool (display name or slug). Blocks Request Hub create so
// users cannot squat the pool handle before Allow custom approver groups is on.
func (p *Plugin) reservedSecurityApproverGroupName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	pool := p.getConfiguration().approverGroupName(stepSecurity)
	if pool == "" {
		return false
	}
	poolLower := strings.ToLower(strings.TrimSpace(pool))
	slug := slugifyGroupName(pool)
	return n == poolLower || (slug != "" && (n == slug || slugifyGroupName(n) == slug))
}

// isSecurityApproverPoolGroup reports whether group is the live security
// approver pool (by id or reserved name). Manage requests for that group must
// go through System Console, not Request Hub + Team Admin approve.
func (p *Plugin) isSecurityApproverPoolGroup(group *model.Group) bool {
	if group == nil {
		return false
	}
	if p.reservedSecurityApproverGroupName(group.GetName()) ||
		p.reservedSecurityApproverGroupName(group.DisplayName) {
		return true
	}
	cfg := p.getConfiguration()
	// Id match only matters when the pool can be a custom group (renamed handle
	// still points at the same id). LDAP/plugin pools are not RH-manageable.
	if !cfg.AllowCustomApproverGroups || cfg.twoStepMode() != twoStepModeUserGroup {
		return false
	}
	poolName := cfg.approverGroupName(stepSecurity)
	if poolName == "" {
		return false
	}
	resolved, _, err := p.lookupApproverGroup(poolName)
	if err != nil || resolved == nil {
		return false
	}
	return resolved.Id == group.Id
}

// createUserGroup creates the custom group and adds any initial members.
// Returns the created group and any member user IDs that could not be added.
// Members are upserted one at a time (same API manage-add uses) so one bad
// user ID does not drop the whole initial roster after a successful create.
//
// Mattermost soft-deletes groups and keeps a unique Name. A prior remove that
// did not rename (or a native MM delete) can leave a tombstone on the handle.
// Rename that soft-deleted custom row out of the way, then CreateGroup — do
// not use RestoreGroup (plugin API can refuse it without the right license).
func (p *Plugin) createUserGroup(req *userGroupRequest) (*model.Group, []string, error) {
	if existing, appErr := p.API.GetGroupByName(req.Name); appErr == nil && existing != nil {
		switch {
		case existing.DeleteAt != 0 && existing.Source == model.GroupSourceCustom:
			if err := p.retireSoftDeletedUserGroupHandle(existing); err != nil {
				return nil, nil, err
			}
		case existing.DeleteAt == 0:
			return nil, nil, errors.Errorf("a user group with the handle %s already exists", inlineCode(req.Name))
		default:
			return nil, nil, errors.Errorf("a deleted synced group still holds the handle %s", inlineCode(req.Name))
		}
	}

	group := &model.Group{
		Name:           model.NewPointer(req.Name),
		DisplayName:    req.DisplayName,
		Description:    req.Description,
		Source:         model.GroupSourceCustom,
		AllowReference: true,
	}
	created, appErr := p.API.CreateGroup(group)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to create user group")
	}
	failed := p.addUserGroupMembers(created.Id, req.MemberIDs)
	return created, failed, nil
}

// freedUserGroupHandle is a unique tombstone name so the original @handle can
// be reused after remove. Keep within GroupNameMaxLength and valid chars.
func freedUserGroupHandle(groupID string) string {
	id := strings.ToLower(strings.TrimSpace(groupID))
	const prefix = "zdel-"
	name := prefix + id
	if len(name) > model.GroupNameMaxLength {
		name = name[:model.GroupNameMaxLength]
	}
	return name
}

// retireSoftDeletedUserGroupHandle renames a soft-deleted custom group off its
// public handle so CreateGroup can claim the name. Keeps DeleteAt as-is.
func (p *Plugin) retireSoftDeletedUserGroupHandle(existing *model.Group) error {
	existing.Name = model.NewPointer(freedUserGroupHandle(existing.Id))
	if _, err := p.API.UpdateGroup(existing); err != nil {
		return errors.Wrap(err, "failed to free soft-deleted group handle")
	}
	return nil
}

func (p *Plugin) addUserGroupMembers(groupID string, userIDs []string) []string {
	var failed []string
	for _, userID := range userIDs {
		if userID == "" {
			continue
		}
		if _, memberErr := p.API.UpsertGroupMembers(groupID, []string{userID}); memberErr != nil {
			p.API.LogWarn("failed to add member to user group",
				"group_id", groupID, "user_id", userID, "error", memberErr.Error())
			failed = append(failed, userID)
		}
	}
	return failed
}

// decideUserGroupRequest approves or denies a user group creation request.
// System Admins, and approval-team Team Admins when AllowTeamAdminApprovers is
// on, may decide it (see canApprove).
func (p *Plugin) decideUserGroupRequest(actingUserID, requestID, clickedPostID string, approve bool) decisionResult {
	actingUser, appErr := p.API.GetUser(actingUserID)
	if appErr != nil {
		return decisionResult{Reply: "Could not verify your identity."}
	}
	if !p.canApprove(actingUser) {
		return decisionResult{Reply: "You don't have permission to approve or deny user group requests. A System Admin, or a Team Admin of the approval team when enabled, can approve it."}
	}

	req, rawReq, err := p.loadUserGroupRequest(requestID)
	if err != nil {
		p.API.LogError("failed to load user group request", "error", err.Error())
		return decisionResult{Reply: "Could not load that request."}
	}
	if req == nil {
		return decisionResult{Reply: alreadyHandledText}
	}
	if approve && req.RequesterID == actingUser.Id && !actingUser.IsSystemAdmin() {
		return decisionResult{Reply: ownRequestText}
	}
	if msg := p.decisionRefusal(clickedPostID, req.ApprovalPostID, req.ID, requestTypeUserGroup, approve); msg != "" {
		return decisionResult{Reply: msg}
	}

	p.refreshTicketThread(ticketThread{
		RequestID: req.ID, ApprovalPostID: req.ApprovalPostID, ApprovalChannelID: req.ApprovalChannelID,
		DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID, Kind: requestTypeUserGroup,
	})

	cards := newDecisionCards(req.ID, clickedPostID, req.ApprovalPostID).
		withSubject(pendingKindUserGroup, req.RequesterID, actingUser, req, req.Exercise)

	if days := p.getConfiguration().ExpiryDays(); requestExpired(req.CreatedAt, days, model.GetMillis()) {
		requester, _ := p.API.GetUser(req.RequesterID)
		return p.expireRequest(cards, expiredRequest{
			kvKey: kvUserGroupRequestPrefix + req.ID, raw: rawReq, kind: pendingKindUserGroup,
			requestID: req.ID, requesterID: req.RequesterID,
			dmRootID: req.DMRootPostID, dmChannelID: req.DMChannelID, days: days,
			cardTitle: exerciseLabel(req.Exercise) + "User Group Request Expired",
			cardText:  fmt.Sprintf("Your request for user group **%s** expired before it was reviewed. Submit it again if you still need it.", escapeMarkdown(req.DisplayName)),
			audit: fmt.Sprintf("@%s closed the user group request for %s from %s, which was not reviewed within %d days",
				actingUser.Username, escapeMarkdown(req.DisplayName), requesterUsername(requester, req.RequesterID), days),
		})
	}

	if approve {
		if msg := p.userGroupApprovalBlocker(req); msg != "" {
			return decisionResult{Reply: msg}
		}
	}

	if res, ok := p.claimRecord(kvUserGroupRequestPrefix+req.ID, rawReq, cards, "user group request"); !ok {
		return res
	}

	requester, _ := p.API.GetUser(req.RequesterID)

	if approve {
		group, failed, createErr := p.createUserGroup(req)
		if createErr != nil {
			p.API.LogError("failed to create user group on approval", "error", createErr.Error())
			if restoreErr := p.storeUserGroupRequest(req); restoreErr != nil {
				p.API.LogError("failed to restore user group request after create failure", "error", restoreErr.Error())
				return p.lostRequest(cards, pendingKindUserGroup, req.RequesterID, actingUser.Username,
					fmt.Sprintf("Could not create the user group (%s), and the pending request could not be saved — ask the requester to resubmit.", createErr.Error()))
			}
			p.approveFailed(cards, fmt.Sprintf("@%s approved user group %s, but it could not be created", actingUser.Username, escapeMarkdown(req.DisplayName)), createErr)
			return decisionResult{audited: true, Reply: fmt.Sprintf("Could not create the user group: %s. The request is still pending.", createErr.Error())}
		}
		p.releasePending(pendingKindUserGroup, req.RequesterID, req.ID)

		event, problems := eventApproved, ""
		if len(failed) > 0 {
			event, problems = eventApprovedPartial, "; some members could not be added: "+p.mentionList(failed)
		}
		outcome := fmt.Sprintf("✅ Approved by @%s for %s. User group **@%s** created.%s",
			actingUser.Username, requesterUsername(requester, req.RequesterID), group.GetName(), problems)
		p.decisionEvent(cards, event, fmt.Sprintf("@%s created user group @%s (%s) requested by %s%s",
			actingUser.Username, group.GetName(), escapeMarkdown(req.DisplayName), requesterUsername(requester, req.RequesterID), problems),
			map[string]any{"group_id": group.Id, "failed_member_ids": failed})
		return p.finish(cards, "", outcome, ticketClose{
			RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
			Approved: true, ApproverUsername: actingUser.Username,
			CardTitle:  exerciseLabel(req.Exercise) + "User Group Request Approved",
			CardText:   fmt.Sprintf("Approved by @%s. User group **@%s** has been created.%s", actingUser.Username, group.GetName(), problems),
			StatusLine: outcome,
		})
	}

	p.releasePending(pendingKindUserGroup, req.RequesterID, req.ID)
	outcome := fmt.Sprintf("❌ Denied by @%s for %s. User group **%s** (`@%s`).", actingUser.Username, requesterUsername(requester, req.RequesterID), escapeMarkdown(req.DisplayName), req.Name)
	p.decisionEvent(cards, eventDenied, fmt.Sprintf("@%s denied the user group request for %s",
		actingUser.Username, escapeMarkdown(req.DisplayName)), nil)
	return p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Approved: false, ApproverUsername: actingUser.Username,
		CardTitle:  exerciseLabel(req.Exercise) + "User Group Request Denied",
		CardText:   fmt.Sprintf("Denied by @%s. Your request for user group **%s** was not approved. Reply to this thread if you'd like more information.", actingUser.Username, escapeMarkdown(req.DisplayName)),
		StatusLine: outcome,
	})
}

// openUserGroupRequestDialog opens the interactive dialog for a create request.
func (p *Plugin) openUserGroupRequestDialog(triggerID string) error {
	dialog := model.Dialog{
		CallbackId:  userGroupDialogCallbackID,
		Title:       "Request a User Group",
		SubmitLabel: "Submit request",
		IntroductionText: "Request a custom Mattermost user group. An approver reviews it before the group is created. " +
			"The handle is what people @mention (lowercase letters, numbers, dots, dashes, underscores).",
		Elements: []model.DialogElement{
			{
				DisplayName: "Display name",
				Name:        fieldDisplayName,
				Type:        "text",
				MaxLength:   model.GroupDisplayNameMaxLength,
				HelpText:    "Example: Development Team.",
			},
			{
				DisplayName: "Handle",
				Name:        fieldUserGroupName,
				Type:        "text",
				MaxLength:   model.GroupNameMaxLength,
				HelpText:    "Mention handle, e.g. dev-team. Lowercase letters, numbers, dots, dashes, underscores.",
			},
			{
				DisplayName: "Members",
				Name:        fieldUserGroupMembers,
				Type:        "select",
				DataSource:  "users",
				MultiSelect: true,
				HelpText:    "People to add when the group is created (at least one).",
			},
			{
				DisplayName: "Reason for creation",
				Name:        "reason",
				Type:        "textarea",
				Optional:    true,
				HelpText:    "Optional context for reviewers.",
			},
		},
	}
	if appErr := p.API.OpenInteractiveDialog(model.OpenDialogRequest{
		TriggerId: triggerID,
		URL:       fmt.Sprintf("/plugins/%s%s", manifest.Id, routeUserGroupDialog),
		Dialog:    dialog,
	}); appErr != nil {
		return appErr
	}
	return nil
}
