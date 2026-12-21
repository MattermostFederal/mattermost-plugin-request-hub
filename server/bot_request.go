package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	kvBotRequestPrefix  = "bot_request_"
	botDialogCallbackID = "bot_request"

	fieldBotUsername    = "bot_username"
	fieldBotDisplayName = "bot_display_name"
	fieldBotOwner       = "bot_owner"
	fieldBotBackupOwner = "bot_backup_owner"
	fieldBotCompliance  = "bot_compliance"

	// Bounds on a requested bot username.
	minBotUsernameLen = 3
	maxBotUsernameLen = 22
)

// botRequest is a pending request to create a new bot account. Because bots
// carry integration credentials and system-wide access, these requests route
// to the bot approval channel and require two-step approval (security + system).
type botRequest struct {
	ID          string `json:"id"`
	RequesterID string `json:"requester_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	OwnerUserID string `json:"owner_user_id,omitempty"`
	// BackupOwnerUserID is who looks after the bot when the owner can't.
	// Requests saved by older versions have none.
	BackupOwnerUserID string `json:"backup_owner_user_id,omitempty"`
	// Compliance is the requester's acceptance of the compliance
	// statement; nil when none was required.
	Compliance *botCompliance `json:"compliance,omitempty"`
	// Questionnaire is what the requester's bot questionnaire
	// answered; nil when none was attached. QuestionnaireFileID and
	// QuestionnairePostID are the PDF and the approval-thread reply that
	// carries it.
	Questionnaire       *questionnaireAnswers `json:"questionnaire,omitempty"`
	QuestionnaireFileID string                `json:"questionnaire_file_id,omitempty"`
	QuestionnairePostID string                `json:"questionnaire_post_id,omitempty"`

	// What the requester declared about the bot (see bot_declaration.go),
	// and its home team and channel, which the bot joins on approval.
	// Requests saved by older versions have none of them. The architecture
	// link, integration endpoint and hosting were form fields in older
	// versions; they now come from the questionnaire's answers
	// (fillFromQuestionnaire).
	Purpose            string `json:"purpose,omitempty"`
	ArchitectureURL    string `json:"architecture_url,omitempty"`
	IntegrationURL     string `json:"integration_endpoint,omitempty"`
	PrivilegeLevel     string `json:"privilege_level,omitempty"`
	MMPrivilege        string `json:"mm_privilege,omitempty"`
	DataIngestion      string `json:"data_ingestion,omitempty"`
	HostingEnv         string `json:"hosting_env,omitempty"`
	HostingOtherDetail string `json:"hosting_other_detail,omitempty"`
	HomeTeamID         string `json:"home_team_id,omitempty"`
	HomeChannelID      string `json:"home_channel_id,omitempty"`
	// JoinTeamIDs are extra teams the bot should join on approval (in
	// addition to HomeTeamID), even when no channel on that team is listed.
	JoinTeamIDs []string `json:"join_team_ids,omitempty"`
	// JoinChannelIDs are extra public/private channels the bot should join
	// on approval (in addition to HomeChannelID). Each must sit on the home
	// team or a JoinTeamIDs team.
	JoinChannelIDs []string `json:"join_channel_ids,omitempty"`
	// HasProfileImage is true when bytes were stored under
	// bot_icon_req_<id> / bot_icon_thumb_<id> for this pending request.
	HasProfileImage bool `json:"has_profile_image,omitempty"`

	// Optional extras — requested alongside the bot account in the same ticket.
	// Created at approve-time using the approver's session token.
	RequestToken bool `json:"request_token,omitempty"`
	// Webhooks is the multi-hook list (preferred). Soft-capped; each channel
	// must be in HomeChannelID ∪ JoinChannelIDs. On a parked remainder retry
	// this holds only the hooks still to create.
	Webhooks []botWebhookSpec `json:"webhooks,omitempty"`
	// Legacy single-hook fields: kept in sync from Webhooks for older readers.
	IncomingWebhookChannelID   string `json:"incoming_webhook_channel_id,omitempty"`
	IncomingWebhookDisplayName string `json:"incoming_webhook_display_name,omitempty"`
	OutgoingWebhookChannelID   string `json:"outgoing_webhook_channel_id,omitempty"`
	OutgoingWebhookDisplayName string `json:"outgoing_webhook_display_name,omitempty"`
	OutgoingWebhookCallbackURL string `json:"outgoing_webhook_callback_url,omitempty"`
	// CreatedBotUserID is set when the bot already exists but webhook
	// provisioning stopped mid-list (P2 remainder retry).
	CreatedBotUserID string `json:"created_bot_user_id,omitempty"`
	// MembershipApplied / TokenIssued skip those steps on remainder retry.
	MembershipApplied bool `json:"membership_applied,omitempty"`
	TokenIssued       bool `json:"token_issued,omitempty"`
	// WebhooksOriginally is the hook count before any remainder slicing (for K of N).
	WebhooksOriginally int `json:"webhooks_originally,omitempty"`
	// CreatedAt is when the request was submitted, in milliseconds.
	// Requests saved by older versions get it from migratePendingRequests.
	CreatedAt int64 `json:"created_at,omitempty"`
	// RenewBotUserID marks a questionnaire renewal for an existing bot
	// Request Hub created (bot_questionnaire_renewal.go): approving it
	// stores the new answers on the bot instead of creating a bot.
	RenewBotUserID string `json:"renew_bot_user_id,omitempty"`
	// Exercise marks a request seeded by exercise mode.
	Exercise bool `json:"exercise,omitempty"`
	// ExerciseTeamID is the team whose exercise data records what
	// approving this request creates.
	ExerciseTeamID string `json:"exercise_team_id,omitempty"`

	// Ticket messaging fields — set after the approval post and DM are created.
	ApprovalPostID    string `json:"approval_post_id,omitempty"`
	ApprovalChannelID string `json:"approval_channel_id,omitempty"`
	DMRootPostID      string `json:"dm_root_post_id,omitempty"`
	DMChannelID       string `json:"dm_channel_id,omitempty"`

	// twoStepState tracks security + system approvals. Missing fields on
	// older KV records unmarshal as empty (both steps still required).
	twoStepState
}

// botRequestInput carries the caller-supplied fields for a new bot request.
// Every path sets the account fields, the purpose, the backup owner and the
// home team and channel; only the webapp path sets the token/webhook extras.
type botRequestInput struct {
	Username          string
	DisplayName       string
	OwnerUserID       string
	BackupOwnerUserID string
	Purpose           string
	HomeTeamID        string
	HomeChannelID     string
	JoinTeamIDs       []string
	JoinChannelIDs    []string
	// ProfileImage is optional base64 or data-URL PNG/JPEG for the bot avatar.
	ProfileImage string
	RequestToken bool
	// Webhooks is the preferred multi-hook list. When empty, legacy single
	// incoming/outgoing fields below are still accepted.
	Webhooks                   []botWebhookSpec
	IncomingWebhookChannelID   string
	IncomingWebhookDisplayName string
	OutgoingWebhookChannelID   string
	OutgoingWebhookDisplayName string
	OutgoingWebhookCallbackURL string
	// ComplianceAccepted is the requester's tick on the compliance
	// statement; ComplianceTextHash the pack hash they were shown.
	// ComplianceSectionHashes maps section id → body sha256 for each step.
	ComplianceAccepted      bool
	ComplianceTextHash      string
	ComplianceSectionHashes map[string]string
	// QuestionnaireID names the bot questionnaire the requester
	// attached (see handleBotQuestionnaireUpload).
	QuestionnaireID string
}

// maxBotJoinChannels caps extra channels beyond home on one bot request.
const maxBotJoinChannels = 20

// maxBotJoinTeams caps extra teams beyond home on one bot request.
const maxBotJoinTeams = 20

// submitBotRequest validates the input and stores a pending request for
// two-step approval.
func (p *Plugin) submitBotRequest(requesterID string, input botRequestInput) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindBot, requesterID)
	defer sa.done(&submitErr)

	if !p.getConfiguration().RequestEnabled(requestTypeBot) {
		return "", errors.New(botRequestsDisabledMsg)
	}
	username := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(input.Username, "@")))
	if username == "" {
		return "", errors.New("A bot username is required.")
	}
	if len(username) < minBotUsernameLen || len(username) > maxBotUsernameLen {
		return "", errors.Errorf("Bot username must be %d-%d characters.", minBotUsernameLen, maxBotUsernameLen)
	}
	if !model.IsValidUsername(username) {
		return "", errors.New("Bot username must be lowercase letters, numbers, and . - _ (3-22 characters).")
	}
	if strings.TrimSpace(input.DisplayName) == "" {
		return "", errors.New("A display name is required.")
	}
	_, appErr := p.API.GetUserByUsername(username)
	if err := p.nameFree(appErr, fmt.Sprintf("The username @%s is taken.", username), "@"+username); err != nil {
		return "", err
	}
	if err := checkTextLen("Display name", input.DisplayName, maxDisplayNameLen); err != nil {
		return "", err
	}
	webhooks, webhookErr := normalizeBotWebhooks(input)
	if webhookErr != nil {
		return "", webhookErr
	}
	declared, declErr := checkBotDeclaration(p.getConfiguration(), botDeclaration{Purpose: input.Purpose})
	if declErr != nil {
		return "", declErr
	}
	compliance, complianceErr := checkBotCompliance(p.getConfiguration(), input.ComplianceAccepted, input.ComplianceTextHash, input.ComplianceSectionHashes)
	if complianceErr != nil {
		return "", complianceErr
	}
	questionnaire, qErr := p.questionnaireForSubmit(requesterID, input.QuestionnaireID, username)
	if qErr != nil {
		return "", qErr
	}

	requester, appErr := p.API.GetUser(requesterID)
	if appErr != nil {
		p.API.LogWarn("failed to load requesting user", "user_id", requesterID, "error", appErr.Error())
		return "", errors.New("could not load your account; try again")
	}
	if err := p.checkBotOwner(requesterID, strings.TrimSpace(input.OwnerUserID)); err != nil {
		return "", err
	}
	backupOwnerID := strings.TrimSpace(input.BackupOwnerUserID)
	if err := p.checkBotBackupOwner(requesterID, strings.TrimSpace(input.OwnerUserID), backupOwnerID); err != nil {
		return "", err
	}

	homeTeamID := strings.TrimSpace(input.HomeTeamID)
	homeChannelID := strings.TrimSpace(input.HomeChannelID)
	if err := p.requireBotHome(requester, homeTeamID, homeChannelID); err != nil {
		return "", err
	}
	if err := p.checkBackupOwnerOnTeam(backupOwnerID, homeTeamID); err != nil {
		return "", err
	}
	joinTeamIDs, teamJoinErr := p.normalizeBotJoinTeams(requester, homeTeamID, input.JoinTeamIDs)
	if teamJoinErr != nil {
		return "", teamJoinErr
	}
	joinChannelIDs, joinErr := p.normalizeBotJoinChannels(requester, homeTeamID, homeChannelID, joinTeamIDs, input.JoinChannelIDs)
	if joinErr != nil {
		return "", joinErr
	}
	members := botMembershipChannelSet(homeChannelID, joinChannelIDs)
	for i, w := range webhooks {
		if _, ok := members[w.ChannelID]; !ok {
			return "", errors.Errorf("Webhook %d: the bot must be a member of that channel. Add it under channels to join, or pick a channel the bot will join.", i+1)
		}
		if _, err := p.requireWebhookTargetChannel(requester, w.ChannelID, w.Type); err != nil {
			return "", errors.Wrapf(err, "webhook %d channel", i+1)
		}
	}
	profileImage, _, imgErr := decodeBotProfileImageInput(input.ProfileImage)
	if imgErr != nil {
		return "", imgErr
	}

	// Purpose is the required declaration text and also becomes the Mattermost
	// bot profile description.
	req := &botRequest{
		ID:                model.NewId(),
		RequesterID:       requesterID,
		Username:          username,
		DisplayName:       strings.TrimSpace(input.DisplayName),
		Description:       declared.Purpose,
		OwnerUserID:       strings.TrimSpace(input.OwnerUserID),
		BackupOwnerUserID: backupOwnerID,
		Compliance:        compliance,
		Purpose:           declared.Purpose,
		PrivilegeLevel:    declared.PrivilegeLevel,
		MMPrivilege:       declared.MMPrivilege,
		DataIngestion:     declared.DataIngestion,
		HomeTeamID:        homeTeamID,
		HomeChannelID:     homeChannelID,
		JoinTeamIDs:       joinTeamIDs,
		JoinChannelIDs:    joinChannelIDs,
		HasProfileImage:   len(profileImage) > 0,
		RequestToken:      input.RequestToken,
		Webhooks:          webhooks,
		CreatedAt:         model.GetMillis(),
	}
	syncLegacyWebhookFields(req)
	if questionnaire != nil {
		req.Questionnaire = questionnaire.Answers
		req.fillFromQuestionnaire()
	}

	if err := p.queueBotRequest(sa, req, requester, compliance, questionnaire, profileImage); err != nil {
		return "", err
	}
	return "Your bot account request has been submitted for approval. It needs a security approval and a system approval. You'll be notified as each step completes.", nil
}

// queueBotRequest records req, which the caller has checked, and sends it
// to the approvers: it reserves its pending place, stores it, keeps the
// questionnaire PDF until the thread has it, posts the approval cards and
// the requester's DM. Anything stored is undone when it fails before the
// cards go out. New bot requests and questionnaire renewals both use it.
func (p *Plugin) queueBotRequest(sa *submitAudit, req *botRequest, requester *model.User, compliance *botCompliance, questionnaire *questionnaireStage, profileImage []byte) error {
	entry := newPendingEntry(req)
	sa.built(req, requester)
	if compliance != nil {
		sa.addDetail(complianceAuditDetail(compliance), complianceNote(compliance))
	}
	if questionnaire != nil {
		sa.addDetail(questionnaireAuditDetail(questionnaire.Answers), "attached the bot questionnaire ("+escapeMarkdown(oneLine(questionnaireStatus(questionnaire.Answers)))+", sha256 "+shortHash(questionnaire.Answers.PDFSHA256)+")")
	}
	if err := p.reservePending(pendingKindBot, req.RequesterID, entry, p.getConfiguration()); err != nil {
		return err
	}

	if err := p.storeBotRequest(req); err != nil {
		p.releasePending(pendingKindBot, req.RequesterID, req.ID)
		p.API.LogError("failed to store bot request", "error", err.Error())
		return errors.New("could not save your request; try again")
	}
	if len(profileImage) > 0 {
		if err := p.storeBotProfileImage(req.ID, profileImage); err != nil {
			p.deletePendingRequestKV(kvBotRequestPrefix + req.ID)
			p.releasePending(pendingKindBot, req.RequesterID, req.ID)
			p.API.LogError("failed to store bot profile image", "error", err.Error())
			return errors.New("could not save the profile image; try a smaller PNG or JPEG")
		}
	}
	sa.markStored()
	rawBefore, snapErr := json.Marshal(req)
	if snapErr != nil {
		p.deletePendingRequestKV(kvBotRequestPrefix + req.ID)
		p.deleteBotProfileImage(req.ID)
		p.releasePending(pendingKindBot, req.RequesterID, req.ID)
		return errors.Wrap(snapErr, "failed to snapshot bot request")
	}

	if questionnaire != nil {
		// Kept before any card goes out, so the PDF survives a thread it
		// can't be posted in. The held upload goes only once this is stored.
		if err := p.keepQuestionnaireCopy(req.ID, questionnaire.PDF); err != nil {
			p.deletePendingRequestKV(kvBotRequestPrefix + req.ID)
			p.deleteBotProfileImage(req.ID)
			p.releasePending(pendingKindBot, req.RequesterID, req.ID)
			p.API.LogError("failed to keep the bot questionnaire", "request_id", req.ID, "error", err.Error())
			return errors.New("Could not save the attached questionnaire; try again.")
		}
		// Claimed before any card goes out, so two submits at once can't
		// both carry the same upload.
		if err := p.claimQuestionnaireStage(questionnaire); err != nil {
			p.deletePendingRequestKV(kvBotRequestPrefix + req.ID)
			p.deleteBotProfileImage(req.ID)
			p.releasePending(pendingKindBot, req.RequesterID, req.ID)
			p.dropQuestionnaireCopy(req.ID)
			return err
		}
	}

	approvalPostID, approvalChannelID, err := p.postBotApprovalRequest(req, requester)
	if err != nil {
		p.deletePendingRequestKV(kvBotRequestPrefix + req.ID)
		p.deleteBotProfileImage(req.ID)
		p.releasePending(pendingKindBot, req.RequesterID, req.ID)
		if questionnaire != nil {
			p.dropQuestionnaireCopy(req.ID)
			p.releaseQuestionnaireStage(questionnaire)
		}
		p.API.LogError("failed to post bot request for approval", "error", err.Error())
		return errors.New("could not send your request to the approvers; try again or contact a System Admin")
	}
	if approvalPostID == "" {
		// The card went to System Admins as direct-message copies.
		p.resolveCardsIfHandled(pendingKindBot, req.ID)
	}
	req.ApprovalPostID = approvalPostID
	req.ApprovalChannelID = approvalChannelID
	if questionnaire != nil {
		req.QuestionnaireFileID, req.QuestionnairePostID = p.attachQuestionnaire(req, questionnaire.PDF)
	}

	dmRootPostID, dmChannelID := p.sendBotTicketCreatedDM(req, requester)
	req.DMRootPostID = dmRootPostID
	req.DMChannelID = dmChannelID

	p.persistTicketPosts(ticketPersist{
		KVKey: kvBotRequestPrefix + req.ID, RawBefore: rawBefore, Record: req,
		RequestID: req.ID, Label: "bot request",
		Thread: ticketThread{
			ApprovalPostID: approvalPostID, ApprovalChannelID: approvalChannelID,
			DMRootPostID: dmRootPostID, DMChannelID: dmChannelID,
			Kind: requestTypeBot,
		},
	})
	// Dropped only after the file ID is stored, so a final approval never
	// sees the copy gone and the file ID still empty.
	if questionnaire != nil && req.QuestionnaireFileID != "" {
		p.dropQuestionnaireCopy(req.ID)
	}

	return nil
}

func (p *Plugin) sendBotTicketCreatedDM(req *botRequest, requester *model.User) (dmRootPostID, dmChannelID string) {
	return p.postTicketCreatedDM(
		req.RequesterID,
		p.botApprovalAttachment(req, requester),
		ticketSubmittedIntro(strings.TrimPrefix(botRequestNoun(req), "a ")),
		req.ID,
	)
}

// createBotForRequest creates the Mattermost bot account. OwnerId is set to
// the selected owner (if provided) or the requester.
func (p *Plugin) createBotForRequest(req *botRequest) (*model.Bot, error) {
	ownerID := req.OwnerUserID
	if ownerID == "" {
		ownerID = req.RequesterID
	}
	bot, appErr := p.API.CreateBot(&model.Bot{
		Username:    req.Username,
		DisplayName: req.DisplayName,
		Description: req.Description,
		OwnerId:     ownerID,
	})
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to create bot")
	}
	return bot, nil
}

// postBotApprovalRequest posts to the dedicated bot-requests approval channel.
func (p *Plugin) postBotApprovalRequest(req *botRequest, requester *model.User) (postID, channelID string, err error) {
	ch := p.ensureBotApprovalChannel()
	// Light reconcile (group member list only) so new/re-added security
	// approvers see this card without waiting for the 2m ticker.
	go func() {
		defer p.logRecoveredPanic("two-step approver channel reconcile")
		p.reconcileTwoStepApproverChannels()
	}()
	return p.postApprovalAttachment(
		req.ID,
		p.botApprovalAttachment(req, requester),
		p.botCardHeader(req, true, false),
		ch,
	)
}

// botApprovalHeader is the initial bot card header. Live cards lead with the
// security pool so those reviewers are notified; exercise cards mention nobody.
func (p *Plugin) botApprovalHeader(exercise bool) string {
	return p.botCardHeader(&botRequest{Exercise: exercise}, true, false)
}

// botProgressHeader is used when repainting a bot card so pool members are
// not notified again on every partial approval.
func (p *Plugin) botProgressHeader(exercise bool) string {
	return p.botCardHeader(&botRequest{Exercise: exercise}, false, false)
}

// botRetryHeader is the bot card's header after a failed final approval.
func (p *Plugin) botRetryHeader(exercise bool) string {
	return p.botCardHeader(&botRequest{Exercise: exercise}, false, true)
}

// botCardHeader is a bot card's header: notify leads with the security
// pool's mentions, and retry says a final approval failed.
func (p *Plugin) botCardHeader(req *botRequest, notify, retry bool) string {
	tail := " needs review (requires a security approval and a system approval)."
	if retry {
		tail = " needs review (a previous approval attempt failed)."
	}
	return p.twoStepApprovalLead(req.Exercise, notify) + botRequestNoun(req) + tail
}

// botRequestNoun names what a bot request asks for, in card headers and
// messages.
func botRequestNoun(req *botRequest) string {
	if req.isRenewal() {
		return "a bot questionnaire renewal"
	}
	return "a bot account request"
}

// botWebhookOwnerLabel is the ownership chain for webhooks created with a
// bot request: the new bot owns the hook; a human owns the bot.
func (p *Plugin) botWebhookOwnerLabel(req *botRequest) string {
	ownerID := strings.TrimSpace(req.OwnerUserID)
	if ownerID == "" {
		ownerID = strings.TrimSpace(req.RequesterID)
	}
	owner := p.mentionList([]string{ownerID})
	switch {
	case owner != "":
		// already @username
	case ownerID != "":
		owner = "user " + ownerID
	default:
		owner = "unknown"
	}
	return fmt.Sprintf("@%s (bot owned by %s)", req.Username, owner)
}

// botApprovalAttachment builds the bot request card. Thumb avatar (if any)
// sits under the title; Teams/Channels come next; identity, links, hosting,
// and extras follow in Fields so the card stays scannable without a dense Text wall.
func (p *Plugin) botApprovalAttachment(req *botRequest, requester *model.User) *model.MessageAttachment {
	if req.isRenewal() {
		return p.botRenewalAttachment(req, requester)
	}
	fields := make([]*model.MessageAttachmentField, 0, 16)
	// 1) Placement
	fields = append(fields, p.botHomeFields(req)...)

	// 2) Identity
	fields = append(fields,
		&model.MessageAttachmentField{Title: "Requested by", Value: fmt.Sprintf("@%s", requester.Username), Short: true},
		&model.MessageAttachmentField{Title: "Bot username", Value: fmt.Sprintf("@%s", req.Username), Short: true},
		&model.MessageAttachmentField{Title: "Display name", Value: escapeMarkdown(req.DisplayName), Short: true},
	)
	if req.OwnerUserID != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Owner", Value: p.mentionList([]string{req.OwnerUserID}), Short: true,
		})
	}
	if req.BackupOwnerUserID != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Backup owner", Value: p.mentionList([]string{req.BackupOwnerUserID}), Short: true,
		})
	}
	if req.Purpose != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Purpose", Value: escapeMarkdown(req.Purpose), Short: false,
		})
	}

	// 3) Links (https-only; clickable markdown — not escapeMarkdown, which defangs URLs)
	if req.ArchitectureURL != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Architecture link", Value: markdownHTTPSLink(req.ArchitectureURL), Short: false,
		})
	}
	if req.IntegrationURL != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Integration endpoint", Value: markdownHTTPSLink(req.IntegrationURL), Short: false,
		})
	}

	// 4) Hosting / role
	if req.HostingEnv != "" {
		hostLabel := hostingEnvLabel(req.HostingEnv)
		if req.HostingEnv == hostingOther && req.HostingOtherDetail != "" {
			hostLabel = fmt.Sprintf("%s (%s)", hostLabel, escapeMarkdown(req.HostingOtherDetail))
		}
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Runs from", Value: hostLabel, Short: true,
		})
	}
	fields = append(fields, &model.MessageAttachmentField{
		Title: "Mattermost role", Value: mmPrivilegeLabel(req.MMPrivilege), Short: true,
	})

	// 5) Extras
	if req.Compliance != nil {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Compliance", Value: fmt.Sprintf("accepted (sha256 %s)", shortHash(req.Compliance.TextSHA256)), Short: true,
		})
	}
	fields = append(fields, questionnaireAttachmentFields(req.Questionnaire, p.getConfiguration().QuestionnaireCardFields())...)
	if req.RequestToken {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Token", Value: "requested (created on approve, sent in DM)", Short: true,
		})
	}
	if hooks := effectiveBotWebhooks(req); len(hooks) > 0 {
		var lines []string
		for i, w := range hooks {
			lines = append(lines, p.botWebhookApprovalLine(i+1, w))
		}
		fields = append(fields, &model.MessageAttachmentField{
			Title: fmt.Sprintf("Webhooks (%d)", len(hooks)),
			Value: strings.Join(lines, "\n"),
			Short: false,
		})
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Webhook owner", Value: p.botWebhookOwnerLabel(req), Short: false,
		})
	}

	// 6) Approvals last
	fields = append(fields, &model.MessageAttachmentField{
		Title: "Approvals", Value: p.twoStepStatusValue(req.twoStepState), Short: false,
	})

	siteURL := "/plugins/" + manifest.Id
	att := &model.MessageAttachment{
		Title:   exerciseLabel(req.Exercise) + "Bot account request",
		Color:   "#8B008B",
		Fields:  fields,
		Footer:  requestIDFooter(req.ID),
		Actions: p.botApprovalActions(req.ID, siteURL),
	}
	// ThumbURL is the small avatar-style preview under the title (not the large ImageURL).
	if req.HasProfileImage {
		if imgURL := p.botProfileImageURL(req.ID); imgURL != "" {
			att.ThumbURL = imgURL
		}
	}
	return att
}

// botHomeFields returns the always-visible Teams / Channels fields for the
// bot approval card. Empty when the request has no home (legacy).
func (p *Plugin) botHomeFields(req *botRequest) []*model.MessageAttachmentField {
	if req.HomeTeamID == "" && req.HomeChannelID == "" && len(req.JoinTeamIDs) == 0 && len(req.JoinChannelIDs) == 0 {
		return nil
	}
	teamID := req.HomeTeamID
	if teamID == "" && req.HomeChannelID != "" {
		if ch, appErr := p.API.GetChannel(req.HomeChannelID); appErr == nil && ch != nil {
			teamID = ch.TeamId
		}
	}
	fields := make([]*model.MessageAttachmentField, 0, 2)
	teamIDs := make([]string, 0, 1+len(req.JoinTeamIDs))
	if teamID != "" {
		teamIDs = append(teamIDs, teamID)
	}
	for _, id := range req.JoinTeamIDs {
		if id = strings.TrimSpace(id); id != "" && id != teamID {
			teamIDs = append(teamIDs, id)
		}
	}
	if list := p.teamBulletList(teamIDs); list != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Teams", Value: list, Short: false,
		})
	} else if teamID != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Teams", Value: escapeMarkdown(p.teamDisplayName(teamID)), Short: false,
		})
	}
	channelIDs := make([]string, 0, 1+len(req.JoinChannelIDs))
	if req.HomeChannelID != "" {
		channelIDs = append(channelIDs, req.HomeChannelID)
	}
	for _, id := range req.JoinChannelIDs {
		if id = strings.TrimSpace(id); id != "" && id != req.HomeChannelID {
			channelIDs = append(channelIDs, id)
		}
	}
	if list := p.channelBulletList(channelIDs); list != "" {
		fields = append(fields, &model.MessageAttachmentField{
			Title: "Channels", Value: list, Short: false,
		})
	}
	return fields
}

// normalizeBotJoinTeams validates extra teams beyond home, drops
// blanks/duplicates/home, and caps the list. Requester must belong to each.
func (p *Plugin) normalizeBotJoinTeams(requester *model.User, homeTeamID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	if homeTeamID != "" {
		seen[homeTeamID] = true
	}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		team, teamErr := p.API.GetTeam(id)
		if teamErr != nil || team == nil || team.DeleteAt != 0 {
			return nil, errors.New("Teams: pick an active team the bot should join.")
		}
		if msg := p.requesterTeamBlocker(id, requester); msg != "" {
			return nil, errors.New("Teams: " + msg)
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > maxBotJoinTeams {
			return nil, errors.Errorf("Pick at most %d additional teams for the bot to join.", maxBotJoinTeams)
		}
	}
	return out, nil
}

// normalizeBotJoinChannels validates extra join targets on the home team or
// any join team, drops blanks/duplicates/home, and caps the list.
func (p *Plugin) normalizeBotJoinChannels(requester *model.User, homeTeamID, homeChannelID string, joinTeamIDs, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	allowedTeams := map[string]bool{}
	if homeTeamID != "" {
		allowedTeams[homeTeamID] = true
	}
	for _, id := range joinTeamIDs {
		if id = strings.TrimSpace(id); id != "" {
			allowedTeams[id] = true
		}
	}
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	if homeChannelID != "" {
		seen[homeChannelID] = true
	}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		ch, appErr := p.API.GetChannel(id)
		if appErr != nil || ch == nil {
			return nil, errors.New("Channels: that channel could not be found.")
		}
		if !allowedTeams[ch.TeamId] {
			return nil, errors.New("Channels: pick channels only on the teams selected above.")
		}
		if err := p.requireBotHome(requester, ch.TeamId, id); err != nil {
			return nil, errors.Errorf("Channels: %s", err.Error())
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > maxBotJoinChannels {
			return nil, errors.Errorf("Pick at most %d additional channels for the bot to join.", maxBotJoinChannels)
		}
	}
	return out, nil
}

// teamBulletList formats team IDs as one display-name line each.
func (p *Plugin) teamBulletList(teamIDs []string) string {
	lines := make([]string, 0, len(teamIDs))
	seen := map[string]bool{}
	for _, id := range teamIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		lines = append(lines, "• "+escapeMarkdown(p.teamDisplayName(id)))
	}
	return strings.Join(lines, "\n")
}

// channelBulletList formats channel IDs as one "~name — Display" line each.
func (p *Plugin) channelBulletList(channelIDs []string) string {
	lines := make([]string, 0, len(channelIDs))
	seen := map[string]bool{}
	for _, id := range channelIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ch, appErr := p.API.GetChannel(id)
		if appErr != nil || ch == nil {
			lines = append(lines, "• "+id)
			continue
		}
		label := "~" + ch.Name
		if name := strings.TrimSpace(ch.DisplayName); name != "" && name != ch.Name {
			label = escapeMarkdown(name) + " (" + label + ")"
		}
		lines = append(lines, "• "+label)
	}
	return strings.Join(lines, "\n")
}

func (p *Plugin) botApprovalAttachmentWithNotice(req *botRequest, requester *model.User, notice string) *model.MessageAttachment {
	return p.botApprovalAttachmentWithTitledNotice(req, requester, "⚠️ Action needed", notice)
}

func (p *Plugin) botApprovalAttachmentWithTitledNotice(req *botRequest, requester *model.User, title, notice string) *model.MessageAttachment {
	att := p.botApprovalAttachment(req, requester)
	att.Color = "#D24B4E"
	if title == "" {
		title = "⚠️ Action needed"
	}
	att.Fields = append([]*model.MessageAttachmentField{
		{Title: title, Value: notice, Short: false},
	}, att.Fields...)
	return att
}

func (p *Plugin) botApprovalActions(requestID, siteURL string) []*model.PostAction {
	return []*model.PostAction{
		{
			Id: "approve", Name: approveButtonLabel, Type: model.PostActionTypeButton, Style: "primary",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeApproveBot,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
		{
			Id: "deny", Name: "Deny", Type: model.PostActionTypeButton, Style: "danger",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeDenyBot,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
	}
}

// channelDisplayRef returns "#channel-name (Team: DisplayName)" for display
// in approval cards. Falls back gracefully when either lookup fails.
func (p *Plugin) channelDisplayRef(channelID string) string {
	ch, appErr := p.API.GetChannel(channelID)
	if appErr != nil {
		return channelID
	}
	team, appErr := p.API.GetTeam(ch.TeamId)
	if appErr != nil {
		return "#" + ch.Name
	}
	return fmt.Sprintf("#%s (Team: %s)", ch.Name, escapeMarkdown(team.DisplayName))
}

// checkBotOwner accepts an empty owner (the requester owns the bot), the
// requester, or another active user who isn't a bot.
func (p *Plugin) checkBotOwner(requesterID, ownerID string) error {
	if ownerID == "" || ownerID == requesterID {
		return nil
	}
	if !model.IsValidId(ownerID) {
		return errors.New("The bot owner must be picked from the list.")
	}
	owner, appErr := p.API.GetUser(ownerID)
	if appErr != nil || owner == nil || owner.DeleteAt != 0 || owner.IsBot {
		return errors.New("The bot owner must be an active user.")
	}
	return nil
}

// checkBotBackupOwner accepts an empty backup owner. When set, it must be an
// active user other than the bot's owner (the requester when no owner was picked).
func (p *Plugin) checkBotBackupOwner(requesterID, ownerID, backupID string) error {
	if backupID == "" {
		return nil
	}
	if ownerID == "" {
		ownerID = requesterID
	}
	if backupID == ownerID {
		return errors.New("The backup owner must be someone other than the bot owner.")
	}
	if !model.IsValidId(backupID) {
		return errors.New("The backup owner must be picked from the list.")
	}
	backup, appErr := p.API.GetUser(backupID)
	if appErr != nil || backup == nil || backup.DeleteAt != 0 || backup.IsBot {
		return errors.New("The backup owner must be an active user.")
	}
	return nil
}

// checkBackupOwnerOnTeam requires the backup owner to be a member of the
// bot's home team, as the form's picker offers. Empty backup skips the check.
// Run after checkBotBackupOwner and requireBotHome.
func (p *Plugin) checkBackupOwnerOnTeam(backupID, teamID string) error {
	if backupID == "" {
		return nil
	}
	if !p.isActiveTeamMember(teamID, backupID) {
		return errors.New("The backup owner must be a member of the bot's home team.")
	}
	return nil
}

// isActiveTeamMember reports whether userID is a current member of teamID.
func (p *Plugin) isActiveTeamMember(teamID, userID string) bool {
	member, appErr := p.API.GetTeamMember(teamID, userID)
	return appErr == nil && member != nil && member.DeleteAt == 0
}

// channelNamesList resolves channel IDs to ~name for approval cards, marking
// private channels. Uses the raw ID when a lookup fails so reviewers still
// see something actionable.
func (p *Plugin) channelNamesList(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		ch, appErr := p.API.GetChannel(id)
		if appErr != nil || ch == nil {
			parts = append(parts, id)
			continue
		}
		name := "~" + ch.Name
		if ch.Type == model.ChannelTypePrivate {
			name += " (private)"
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, ", ")
}

func (p *Plugin) storeBotRequest(req *botRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return errors.Wrap(err, "failed to marshal bot request")
	}
	if err := p.putPendingRequestKV(kvBotRequestPrefix+req.ID, data); err != nil {
		return errors.Wrap(err, "failed to store bot request")
	}
	return nil
}

func (p *Plugin) loadBotRequest(id string) (*botRequest, []byte, error) {
	data, appErr := p.API.KVGet(kvBotRequestPrefix + id)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load bot request")
	}
	if data == nil {
		return nil, nil, nil
	}
	var req botRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, nil, errors.Wrap(err, "failed to unmarshal bot request")
	}
	return &req, data, nil
}

// openBotRequestDialog opens the interactive dialog for submitting a bot
// account request. The channel it is opened from becomes the bot's home.
func (p *Plugin) openBotRequestDialog(triggerID string, home *model.Channel) error {
	dialog := p.botRequestDialog(p.channelDisplayRef(home.Id))
	if appErr := p.API.OpenInteractiveDialog(model.OpenDialogRequest{
		TriggerId: triggerID,
		URL:       fmt.Sprintf("/plugins/%s%s", manifest.Id, routeBotDialog),
		Dialog:    dialog,
	}); appErr != nil {
		return appErr
	}
	return nil
}

// botRequestDialog is the bot request form. homeRef names the channel it
// was opened from, the bot's home. While the compliance statement is
// required it is shown in the introduction with a box to accept it, and its
// hash rides in the dialog state so a statement changed meanwhile is caught
// on submit.
func (p *Plugin) botRequestDialog(homeRef string) model.Dialog {
	c := p.getConfiguration()
	dialog := model.Dialog{
		CallbackId: botDialogCallbackID,
		Title:      "Request a Bot Account",
		IntroductionText: "Bot account requests need a security approval and a system approval. The bot is always a regular user (never Team Admin or System Admin).\n\n" +
			"**Home:** " + homeRef + ". The bot joins this channel when it is approved. " +
			"Open the form from another channel to change it. A home doesn't limit what the bot's token can reach.",
		SubmitLabel: "Submit request",
		Elements: []model.DialogElement{
			{
				DisplayName: "Bot username",
				Name:        fieldBotUsername,
				Type:        "text",
				Placeholder: "my-integration-bot",
				HelpText:    "The bot's @handle. Lowercase letters, numbers, and . - _ (3-22 characters).",
				MaxLength:   maxBotUsernameLen,
			},
			{
				DisplayName: "Display name",
				Name:        fieldBotDisplayName,
				Type:        "text",
				Placeholder: "My Integration Bot",
				MaxLength:   maxDisplayNameLen,
			},
			{
				DisplayName: "Purpose",
				Name:        fieldBotPurpose,
				Type:        "textarea",
				Placeholder: "What the bot does and why",
				HelpText:    "Required. This also becomes the bot's Mattermost profile description.",
				MaxLength:   maxBotPurposeLen,
			},
			{
				DisplayName: "Bot owner",
				Name:        fieldBotOwner,
				Type:        "select",
				DataSource:  "users",
				Optional:    true,
				HelpText:    "The user responsible for this bot. Defaults to you if blank.",
			},
			{
				DisplayName: "Backup owner",
				Name:        fieldBotBackupOwner,
				Type:        "select",
				DataSource:  "users",
				Optional:    true,
				HelpText:    "Optional. Someone other than the owner who can look after the bot when the owner can't.",
			},
		},
	}
	if c.BotComplianceRequired() {
		text := c.BotComplianceText()
		dialog.IntroductionText += "\n\n**Compliance statement**\n\n> " + strings.ReplaceAll(text, "\n", "\n> ")
		dialog.Elements = append(dialog.Elements, model.DialogElement{
			DisplayName: "Compliance",
			Name:        fieldBotCompliance,
			Type:        "bool",
			Placeholder: "I accept the compliance statement above",
		})
		dialog.State = complianceHash(text)
	}
	return dialog
}
