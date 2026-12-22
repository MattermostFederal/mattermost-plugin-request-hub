package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
	"github.com/pkg/errors"
)

const (
	// kvRequestPrefix namespaces pending requests in the KV store.
	kvRequestPrefix = "request_"

	// dialogCallbackID identifies submissions from the channel request dialog.
	dialogCallbackID = "channel_request"

	// Dialog element / action context field names.
	fieldDisplayName = "display_name"
	fieldName        = "name"
	fieldPurpose     = "purpose"
	fieldType        = "type"
	fieldMembers     = "members"
	fieldAdmins      = "admins"

	// actionContextRequestID carries the pending request ID on the approve/deny buttons.
	actionContextRequestID = "request_id"

	// fieldCategory is the optional sidebar category name the requester specifies.
	// On approval the new channel is placed in this category for the requester and
	// all designated members.
	fieldCategory = "category"

	// Channel type values as plain strings, for use in dialog options, comparisons, and storage.
	channelTypeOpen    = string(model.ChannelTypeOpen)
	channelTypePrivate = string(model.ChannelTypePrivate)

	// Server-side input bounds. The dialog enforces these client-side via
	// MaxLength, but the webapp JSON endpoint bypasses the dialog, so the
	// server must enforce them too.
	maxDisplayNameLen = 64
	maxPurposeLen     = 250

	// Bounds for the other request types' free-text fields.
	maxDescriptionLen = 500
	maxReasonLen      = 500
	maxEmailLen       = 128

	// Mattermost limits these in bytes, not characters.
	maxWebhookNameBytes        = 64
	maxWebhookDescriptionBytes = 500
	maxTeamDescriptionBytes    = model.TeamDescriptionMaxLength
	// Mattermost stores an outgoing webhook's callback list as JSON,
	// ["url"], in a 1024-byte column, leaving 1020 for a single URL. (Its
	// own check, on the list printed as [url], would let 1022 through and
	// then fail to save.)
	maxCallbackURLLen = 1020

	// maxMembersPerList caps the regular-member and channel-admin lists
	// independently so a single request can't fan out into thousands of
	// synchronous user-lookup and add-member API calls.
	maxMembersPerList = 100

	// channelAdminRoleString grants a channel member the Channel Admin
	// role. MM maps this classic role string to the appropriate scheme
	// role internally. Used both when creating a channel and when
	// promoting members on an existing one.
	channelAdminRoleString = "channel_user channel_admin"
)

// channelRequest is a pending request to create a channel, persisted in the KV store until a System
// Admin approves or denies it.
type channelRequest struct {
	ID          string   `json:"id"`
	RequesterID string   `json:"requester_id"`
	TeamID      string   `json:"team_id"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Purpose     string   `json:"purpose"`
	ChannelType string   `json:"channel_type"`
	MemberIDs   []string `json:"member_ids"`
	// AdminMemberIDs are the requester-designated Channel Admins. On
	// approval, these users get channel_admin scheme roles in the newly
	// created channel (in addition to being members).
	AdminMemberIDs []string `json:"admin_member_ids"`
	// CreatedAt is when the request was submitted, in milliseconds.
	// Requests saved by older versions get it from migratePendingRequests.
	CreatedAt int64 `json:"created_at,omitempty"`
	// Exercise marks a request seeded by exercise mode.
	Exercise bool `json:"exercise,omitempty"`

	// CategoryName is the optional sidebar category the requester wants the
	// new channel placed in on approval. Matched case-insensitively; if no
	// match exists for a user, a custom category with this name is created.
	CategoryName string `json:"category_name,omitempty"`

	// defaultsSkipped lists default members of the channel's prefix who
	// couldn't be added at approval, for the welcome message. Not stored.
	defaultsSkipped []skippedDefaultMember

	// Ticket messaging fields — set after the approval post and DM are created.
	// Used by the MessageHasBeenPosted hook to route thread replies in both directions.
	ApprovalPostID    string `json:"approval_post_id,omitempty"`
	ApprovalChannelID string `json:"approval_channel_id,omitempty"`
	DMRootPostID      string `json:"dm_root_post_id,omitempty"`
	DMChannelID       string `json:"dm_channel_id,omitempty"`
}

// requestExpired reports whether a request created at createdAt (ms) is
// older than days at now (ms). days == 0 means requests never expire. A
// request with no CreatedAt (saved by an older version and not yet
// migrated) is treated as new.
// nameFree turns the result of looking up a name that a request would
// create into a refusal when the name is taken, so the request doesn't
// reach approvers who could only watch it fail. appErr is the lookup's
// error: nil means the name exists.
func (p *Plugin) nameFree(appErr *model.AppError, taken, what string) error {
	if appErr == nil {
		return errors.New(taken)
	}
	if isNotFound(appErr) {
		return nil
	}
	p.API.LogWarn("failed to check whether a name is free", "name", what, "error", appErr.Error())
	return errors.New("could not check whether that name is free; try again")
}

func requestExpired(createdAt int64, days int, now int64) bool {
	if days <= 0 || createdAt <= 0 {
		return false
	}
	return now-createdAt > int64(days)*millisPerDay
}

const millisPerDay = int64(24 * time.Hour / time.Millisecond)

// requestInput is the normalized set of values gathered from either entry point (slash command
// dialog or webapp modal) before a request is created.
type requestInput struct {
	RequesterID string
	TeamID      string
	DisplayName string
	// Name holds ONLY THE SUFFIX (the part after the selected prefix);
	// server code prepends the prefix. May be blank, in which case the
	// suffix is generated from DisplayName.
	Name string
	// Prefix is the selected domain prefix (e.g., "team-", "project-").
	// Required — a request with no prefix is rejected by resolveChannelName.
	Prefix         string
	Purpose        string
	ChannelType    string
	MemberIDs      []string
	AdminMemberIDs []string
	// CategoryName is the optional sidebar category name to place the channel
	// in on approval. Passed through to channelRequest unchanged.
	CategoryName string
}

// promoteSoleMember applies the orphaned-channel guard: when no Channel
// Admins were designated and exactly one regular member was added, that
// member becomes the Channel Admin (returned as the admin list, with the
// member list emptied). In every other case the inputs pass through
// unchanged. A single-member channel with no admin has nobody who can
// manage it, which is the "No Channel Admin" orphan case.
func promoteSoleMember(memberIDs, adminIDs []string) (members, admins []string) {
	if len(adminIDs) == 0 && len(memberIDs) == 1 {
		return nil, memberIDs
	}
	return memberIDs, adminIDs
}

var invalidNameChars = regexp.MustCompile(`[^a-z0-9]+`)

// markdownSpecial matches characters that start Markdown syntax in a
// Mattermost post: emphasis, code, links, images, headings, quotes, tables,
// strikethrough, lists, HTML-ish brackets and the backslash itself. "." is
// included so bare domains aren't auto-linked. ":" is deliberately not: the
// emoticon parser ignores the escape, so "\:/" renders as a stray backslash
// and an emoji. escapeMarkdown breaks up bare URLs instead.
var markdownSpecial = regexp.MustCompile("([\\\\`*_\\[\\]()#~>|!<{}+\\-.])")

// escapeMarkdown makes requester-supplied text (display names, purposes,
// team names) render as typed in bot posts and approval cards: Markdown
// characters are backslash-escaped, a zero-width space inside "://" keeps
// bare URLs as text, and one after each @ keeps mentions as text.
func escapeMarkdown(s string) string {
	s = markdownSpecial.ReplaceAllString(s, `\$1`)
	s = strings.ReplaceAll(s, "://", ":\u200b//")
	return strings.ReplaceAll(s, "@", "@\u200b")
}

// inlineCode renders s in a code span, dropping backticks so the value
// can't close the span early.
func inlineCode(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "") + "`"
}

// slugify converts a free-form string into a valid channel URL name.
func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = invalidNameChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > model.ChannelNameMaxLength {
		s = s[:model.ChannelNameMaxLength]
	}
	return s
}

// resolveChannelName derives the final channel URL name from the
// request using the admin's configured prefix list. Requires at least
// one prefix to be defined; returns an error otherwise so the admin
// notices the misconfiguration instead of silently permitting free-form
// channel names.
func (p *Plugin) resolveChannelName(config *configuration, in requestInput) (string, error) {
	if !config.UsesPrefixList() {
		return "", errors.New("plugin is not configured: an admin must define at least one channel prefix in System Console -> Plugins -> Mattermost Request Hub")
	}
	return resolvePrefixedName(config.Prefixes(), in)
}

// findPrefix returns the prefix named selected. An exact match wins;
// otherwise "eng" finds "eng-", since people often leave off the hyphen.
func findPrefix(prefixes []channelPrefix, selected string) *channelPrefix {
	for i := range prefixes {
		if prefixes[i].Prefix == selected {
			return &prefixes[i]
		}
	}
	for i := range prefixes {
		if prefixes[i].Prefix == selected+"-" {
			return &prefixes[i]
		}
	}
	return nil
}

// resolvePrefixedName joins the selected prefix with a slugified suffix.
// The suffix is slugified BEFORE joining so users can type "My Team" and
// get "team-my-team".
func resolvePrefixedName(prefixes []channelPrefix, in requestInput) (string, error) {
	selected := strings.TrimSpace(in.Prefix)
	if selected == "" {
		return "", errors.New("please pick a channel prefix (e.g., team-, project-, ops-) from the dropdown")
	}
	entry := findPrefix(prefixes, selected)
	if entry == nil {
		allowed := make([]string, len(prefixes))
		for i := range prefixes {
			allowed[i] = prefixes[i].Prefix
		}
		return "", errors.Errorf("prefix %s is not in the list of allowed prefixes: %s", inlineCode(selected), strings.Join(allowed, ", "))
	}

	suffix := strings.TrimSpace(in.Name)
	if suffix == "" {
		// Fall back to slugifying the display name so users who leave
		// the URL field blank still get a sensible suffix.
		suffix = in.DisplayName
	}
	suffix = slugify(suffix)
	// Requesters sometimes double-type the prefix; strip it so
	// "team-marketing" under prefix "team-" doesn't become "team-team-marketing".
	suffix = strings.TrimPrefix(suffix, strings.TrimSuffix(entry.Prefix, "-")+"-")
	suffix = strings.Trim(suffix, "-")

	if suffix == "" {
		return "", errors.New("channel name suffix is required (letters/numbers, becomes the part after the prefix)")
	}

	// The compiled pattern is anchored (^(?:...)$) so it must match the
	// whole suffix. Error messages surface the raw pattern text so users
	// see what the admin wrote, not our anchored rewrite.
	if entry.SuffixPattern != nil && !entry.SuffixPattern.MatchString(suffix) {
		return "", errors.Errorf("suffix %q doesn't match the required pattern for prefix %q (%s)", suffix, entry.Prefix, entry.SuffixPatternRaw)
	}

	name := entry.Prefix + suffix
	// IsValidChannelIdentifier doesn't check the upper bound, and a name the
	// database can't hold would only fail at approval time.
	if len(name) > model.ChannelNameMaxLength || !model.IsValidChannelIdentifier(name) {
		return "", errors.Errorf("%q is not a valid channel URL name; combined prefix + suffix must be 2-64 lowercase letters, numbers, or hyphens", name)
	}
	// With nested prefixes ("team-" and "team-ops-"), require the most
	// specific one so its suffix rule applies.
	for i := range prefixes {
		other := prefixes[i].Prefix
		if len(other) > len(entry.Prefix) && strings.HasPrefix(name, other) {
			return "", errors.Errorf("%q starts with the prefix %q; pick that prefix instead", name, other)
		}
	}
	return name, nil
}

// validateRequestInput checks the caller-supplied fields that require no
// API calls, returning a user-facing error for the first problem. It is
// pure so it can be unit-tested without mocks. Side-effecting checks —
// team membership (authorization) and prefix/name resolution (needs
// config) — happen in submitRequest after this passes.
func validateRequestInput(in requestInput) error {
	if strings.TrimSpace(in.DisplayName) == "" {
		return errors.New("a channel name is required")
	}
	// Count runes on the trimmed value to match the dialog's MaxLength
	// (which counts characters), so a multibyte name the UI accepts isn't
	// rejected server-side by a byte-length check.
	if utf8.RuneCountInString(strings.TrimSpace(in.DisplayName)) > maxDisplayNameLen {
		return errors.Errorf("channel name must be %d characters or fewer", maxDisplayNameLen)
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Purpose)) > maxPurposeLen {
		return errors.Errorf("purpose must be %d characters or fewer", maxPurposeLen)
	}
	if len(in.MemberIDs) > maxMembersPerList || len(in.AdminMemberIDs) > maxMembersPerList {
		return errors.Errorf("too many members: at most %d members and %d channel admins per request", maxMembersPerList, maxMembersPerList)
	}
	// The dialog submits raw IDs; reject anything that isn't one.
	for _, id := range append(append([]string{}, in.MemberIDs...), in.AdminMemberIDs...) {
		if !model.IsValidId(id) {
			return errors.New("members and channel admins must be valid users")
		}
	}
	if strings.TrimSpace(in.TeamID) == "" {
		return errors.New("a team is required")
	}
	return nil
}

// checkTextLen returns a user-facing error when the trimmed s is longer
// than limit characters.
func checkTextLen(field, s string, limit int) error {
	if utf8.RuneCountInString(strings.TrimSpace(s)) > limit {
		return errors.Errorf("%s must be %d characters or fewer", field, limit)
	}
	return nil
}

// checkByteLen is checkTextLen for fields Mattermost limits in bytes, where
// a character outside basic Latin counts as more than one.
func checkByteLen(field, s string, limit int) error {
	if len(strings.TrimSpace(s)) > limit {
		return errors.Errorf("%s must be %d bytes or fewer (some characters count as more than one)", field, limit)
	}
	return nil
}

// checkIDList bounds a caller-supplied list of user or channel IDs and
// rejects anything that isn't an ID. noun names the list in the error.
func checkIDList(ids []string, noun string) error {
	if len(ids) > maxMembersPerList {
		return errors.Errorf("too many %s: at most %d per request", noun, maxMembersPerList)
	}
	for _, id := range ids {
		if !model.IsValidId(id) {
			return errors.Errorf("%s must be picked from the list", noun)
		}
	}
	return nil
}

// checkCallbackURL requires an outgoing webhook callback to be an http or
// https address Mattermost accepts.
func checkCallbackURL(raw string) error {
	if err := checkByteLen("the callback URL", raw, maxCallbackURLLen); err != nil {
		return err
	}
	if !model.IsValidHTTPURL(strings.TrimSpace(raw)) {
		return errors.New("the callback URL must be an http or https address")
	}
	return nil
}

// nomineeRules says who may be nominated by a request.
type nomineeRules struct {
	role        string // what nominees become, for messages ("a Team Admin")
	allowBots   bool
	allowGuests bool
	teamID      string // when set, nominees must be active members of this team
	channelID   string // when set, nominees must be members of this channel (approve only)

	// notTeamAdmin, with teamID, refuses nominees who are already Team
	// Admins of that team: approving would change nothing.
	notTeamAdmin bool

	// notInTeamID, when set, refuses nominees who are already active members
	// of that team.
	notInTeamID string
}

// checkNominees loads each nominee and returns a user-facing error for the
// first who can't be nominated: unknown, deactivated, or excluded by rules.
func (p *Plugin) checkNominees(ids []string, rules nomineeRules) error {
	for _, id := range ids {
		user, appErr := p.API.GetUser(id)
		if appErr != nil || user == nil {
			return errors.New("one of the people you picked could not be found")
		}
		if user.DeleteAt != 0 {
			return errors.Errorf("@%s is deactivated and can't be made %s", user.Username, rules.role)
		}
		if user.IsBot && !rules.allowBots {
			return errors.Errorf("@%s is a bot and can't be made %s", user.Username, rules.role)
		}
		if user.IsGuest() && !rules.allowGuests {
			return errors.Errorf("@%s is a guest and can't be made %s", user.Username, rules.role)
		}
		if rules.teamID != "" {
			member, appErr := p.API.GetTeamMember(rules.teamID, id)
			if appErr != nil || member == nil || member.DeleteAt != 0 {
				return errors.Errorf("@%s isn't a member of this team", user.Username)
			}
			if rules.notTeamAdmin && isTeamAdminMember(member) {
				return errors.Errorf("@%s is already a Team Admin of this team", user.Username)
			}
		}
		if rules.notInTeamID != "" {
			member, appErr := p.API.GetTeamMember(rules.notInTeamID, id)
			if appErr == nil && member != nil && member.DeleteAt == 0 {
				return errors.Errorf("@%s is already a member of this team", user.Username)
			}
		}
	}
	return nil
}

// submitRequest validates the input, stores a pending request and posts it to the approval channel.
// It returns a message suitable for showing to the requester.
func (p *Plugin) submitRequest(in requestInput) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindChannel, in.RequesterID)
	defer sa.done(&submitErr)

	config := p.getConfiguration()

	if err := validateRequestInput(in); err != nil {
		return "", err
	}

	requester, appErr := p.API.GetUser(in.RequesterID)
	if appErr != nil {
		p.API.LogError("failed to load requesting user", "user_id", in.RequesterID, "error", appErr.Error())
		return "", errors.New("could not load your account; try again")
	}

	// System Admins can create channels in any team (they administer all
	// of them). Everyone else —
	// must belong to the target team, so a client-supplied TeamID can't be
	// used to plant channels in a team the requester has no access to.
	if !requester.IsSystemAdmin() {
		// GetTeamMember returns soft-deleted rows (a user who LEFT the team
		// still has a TeamMembers row with DeleteAt != 0), so an error isn't
		// enough — require an active membership.
		member, appErr := p.API.GetTeamMember(in.TeamID, in.RequesterID)
		if appErr != nil || member == nil || member.DeleteAt != 0 {
			return "", errors.New("you must be a member of the team to request a channel in it")
		}
	}

	if in.ChannelType != channelTypeOpen && in.ChannelType != channelTypePrivate {
		in.ChannelType = channelTypeOpen
	}
	// Display names are single-line.
	in.DisplayName = strings.Join(strings.Fields(in.DisplayName), " ")
	in.MemberIDs = dedupeNonEmpty(in.MemberIDs)
	in.AdminMemberIDs = dedupeNonEmpty(in.AdminMemberIDs)

	// Guard against orphaned channels: when the requester adds exactly one
	// member and names no Channel Admins, that lone member is promoted to
	// Channel Admin so the channel always has someone who can manage it.
	// Applied here (before the request is built) so the approval card and
	// welcome message reflect the promotion too — not just the created
	// channel.
	in.MemberIDs, in.AdminMemberIDs = promoteSoleMember(in.MemberIDs, in.AdminMemberIDs)

	name, err := p.resolveChannelName(config, in)
	if err != nil {
		return "", err
	}
	_, lookupErr := p.API.GetChannelByName(in.TeamID, name, true)
	if err = p.nameFree(lookupErr, fmt.Sprintf("a channel named ~%s already exists in this team; choose another name", name), "channel "+name); err != nil {
		return "", err
	}

	req := &channelRequest{
		ID:             model.NewId(),
		RequesterID:    in.RequesterID,
		TeamID:         in.TeamID,
		Name:           name,
		DisplayName:    strings.TrimSpace(in.DisplayName),
		Purpose:        strings.TrimSpace(in.Purpose),
		ChannelType:    in.ChannelType,
		MemberIDs:      in.MemberIDs,
		AdminMemberIDs: in.AdminMemberIDs,
		CategoryName:   strings.TrimSpace(in.CategoryName),
		CreatedAt:      model.GetMillis(),
	}
	// The prefix's defaults may force the visibility or fill a blank
	// purpose; apply them now so the approval card shows the real channel.
	config.applyPrefixDefaultsAtSubmit(req)

	entry := newPendingEntry(req)
	sa.built(req, requester)
	if err = p.reservePending(pendingKindChannel, req.RequesterID, entry, config); err != nil {
		return "", err
	}

	// Store the request before posting the approval message so the approve/deny
	// handlers can find it by ID the moment the post is live.
	if storeErr := p.storeRequest(req); storeErr != nil {
		p.releasePending(pendingKindChannel, req.RequesterID, req.ID)
		p.API.LogError("failed to store channel request", "error", storeErr.Error())
		return "", errors.New("could not save your request; try again")
	}
	sa.markStored()
	rawBefore, snapErr := json.Marshal(req)
	if snapErr != nil {
		p.deletePendingRequestKV(kvRequestPrefix + req.ID)
		p.releasePending(pendingKindChannel, req.RequesterID, req.ID)
		return "", errors.Wrap(snapErr, "failed to snapshot channel request")
	}

	approvalPostID, approvalChannelID, err := p.postApprovalRequest(req, requester)
	if err != nil {
		// Roll back the stored request so it isn't orphaned without an approval message.
		p.deletePendingRequestKV(kvRequestPrefix + req.ID)
		p.releasePending(pendingKindChannel, req.RequesterID, req.ID)
		p.API.LogError("failed to post channel request for approval", "error", err.Error())
		return "", errors.New("could not send your request to the approvers; try again or contact a System Admin")
	}
	if approvalPostID == "" {
		// The card went to System Admins as direct-message copies.
		p.resolveCardsIfHandled(pendingKindChannel, req.ID)
	}

	req.ApprovalPostID = approvalPostID
	req.ApprovalChannelID = approvalChannelID

	dmRootPostID, dmChannelID := p.sendTicketCreatedDM(req, requester)
	req.DMRootPostID = dmRootPostID
	req.DMChannelID = dmChannelID

	p.persistTicketPosts(ticketPersist{
		KVKey: kvRequestPrefix + req.ID, RawBefore: rawBefore, Record: req,
		RequestID: req.ID, Label: "channel request",
		Thread: ticketThread{
			ApprovalPostID: approvalPostID, ApprovalChannelID: approvalChannelID,
			DMRootPostID: dmRootPostID, DMChannelID: dmChannelID,
			Kind: requestTypeChannel, ScopeID: req.TeamID,
		},
	})

	return "Your channel request has been submitted for approval. You'll be notified once an admin responds.", nil
}

// sendTicketCreatedDM posts the channel-request pending card as the requester's
// ticket DM root (shared postTicketCreatedDM path).
func (p *Plugin) sendTicketCreatedDM(req *channelRequest, requester *model.User) (dmRootPostID, dmChannelID string) {
	return p.postTicketCreatedDM(
		req.RequesterID,
		p.approvalAttachment(req, requester),
		ticketSubmittedIntro("channel request"),
		req.ID,
	)
}

// postWelcomeMessage posts a bot message in the newly-created channel announcing who requested it
// and who approved, then @-mentions the added members and channel admins so everyone who was
// added is notified they're in the channel.
func (p *Plugin) postWelcomeMessage(channel *model.Channel, req *channelRequest, requester, approver *model.User) {
	body := fmt.Sprintf("Welcome — this channel was requested by @%s", requester.Username)
	if approver != nil && approver.Id != requester.Id {
		body += fmt.Sprintf(" and approved by @%s", approver.Username)
	}
	body += ". Adjust the header + purpose to fit."

	// Mention the added users so they get notified. The requester is the
	// creator and already here, so only call out the designated members
	// and admins. mentionList returns "" for an empty list.
	if members := p.mentionList(req.MemberIDs); members != "" {
		body += "\nAdded: " + members
	}
	if admins := p.mentionList(req.AdminMemberIDs); admins != "" {
		body += "\nChannel admins: " + admins
	}
	if skipped := skippedDefaultMembersLine(req.defaultsSkipped); skipped != "" {
		body += "\n" + skipped
	}

	if _, appErr := p.API.CreatePost(&model.Post{
		UserId:    p.botUserID,
		ChannelId: channel.Id,
		Message:   body,
	}); appErr != nil {
		p.API.LogWarn("failed to post welcome message", "channel_id", channel.Id, "error", appErr.Error())
	}
}

// auditOutcome selects the colored card styling for an audit-channel post.
type auditOutcome int

const (
	auditApproved     auditOutcome = iota // green ✅
	auditDenied                           // red ❌
	auditWithdrawn                        // gray: requester cancelled before final decision
	auditAcknowledged                     // green: SysAdmin ack of a bug/feedback report
	auditExpired                          // gray: closed unreviewed after the expiry period
	auditSubmitted                        // amber: a new request
	auditStepApproved                     // green: one step of two approved
	auditPartial                          // amber: approved, but part of it failed
	auditFailed                           // red: something went wrong
	auditRefused                          // gray: an Approve or Deny that was refused
	auditMessage                          // gray: a message relayed in a ticket thread
	auditClosed                           // gray: request closed (teardown / reconcile)
	auditFailedNote                       // red side note: approve/attach failure under the card
	auditNote                             // gray: anything else
)

// auditCardLockTimeout bounds the wait for another node's card update for the
// same request. On timeout the write still proceeds so an audit event is not
// dropped; the rank check remains the safety net for stale overwrites.
var auditCardLockTimeout = 5 * time.Second

// withAuditCardLock serializes one request's card lookup / rank / write across
// nodes. If the lock cannot be taken, fn still runs so the event is not lost.
func (p *Plugin) withAuditCardLock(requestID string, fn func()) {
	mu, err := cluster.NewMutex(p.API, "audit_card_"+requestID)
	if err != nil {
		p.API.LogWarn("audit card: failed to create lock; continuing without it",
			"request_id", requestID, "error", err.Error())
		fn()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), auditCardLockTimeout)
	defer cancel()
	if err := mu.LockWithContext(ctx); err != nil {
		p.API.LogWarn("audit card: timed out waiting for lock; continuing without it",
			"request_id", requestID, "error", err.Error())
		fn()
		return
	}
	defer mu.Unlock()
	fn()
}

// postAuditCard posts or updates the colored attachment card for a request in
// the auto-created audit channel. When requestID is set, the first channel-
// visible event CreatePost-s a card and later events UpdatePost that same
// card (submit → step → approve/deny all share one message). Events with no
// requestID still CreatePost each time. When threadPostID is set (usually the
// approval-card root), the card includes an "Open ticket thread" markdown
// link. No-op when ApprovalTeam is unset. Use recordEvent, which also keeps
// the request history and the server audit log.
func (p *Plugin) postAuditCard(kind auditOutcome, body, threadPostID, requestID string) {
	ch := p.ensureAuditChannel()
	if ch == nil {
		return
	}

	color, title := auditCardStyle(kind)
	text := strings.TrimSpace(body)
	if link := p.postPermalink(threadPostID); link != "" {
		text = text + "\n\n[Open ticket thread](" + link + ")"
	}

	// Leave Message empty — the attachment Title already carries Approved or
	// Denied. Duplicating it as the post body made every audit card show the
	// status twice.
	post := &model.Post{
		UserId:    p.botUserID,
		ChannelId: ch.Id,
	}
	model.ParseMessageAttachment(post, []*model.MessageAttachment{{
		Color: color,
		Title: title,
		Text:  text,
	}})

	if requestID == "" {
		if _, appErr := p.API.CreatePost(post); appErr != nil {
			p.API.LogError("audit post failed", "channel_id", ch.Id, "error", appErr.Error())
		}
		return
	}

	p.withAuditCardLock(requestID, func() {
		key := kvAuditCardPrefix + requestID
		raw, appErr := p.API.KVGet(key)
		if appErr != nil {
			p.API.LogError("audit card lookup failed", "request_id", requestID, "error", appErr.Error())
			return
		}
		if len(raw) > 0 {
			existingID := string(raw)
			existing, getErr := p.API.GetPost(existingID)
			switch {
			case getErr == nil && existing != nil && existing.ChannelId == ch.Id:
				// Side notes (token reminders, questionnaire attach, approve
				// failures) must not replace the one card — especially not a
				// final decision. Post them as thread replies under the card.
				if auditCardIsSideNote(kind) {
					p.postAuditCardSideNote(ch.Id, existingID, kind, text)
					return
				}
				// Lower-rank lifecycle events must not replace higher-rank
				// cards. Refused sits below step so a later step can clear it.
				if auditCardRank(kind) < auditCardRankFromPost(existing) {
					return
				}
				post.Id = existingID
				if _, updErr := p.API.UpdatePost(post); updErr != nil {
					p.API.LogError("audit post update failed", "channel_id", ch.Id, "post_id", existingID, "error", updErr.Error())
				}
				return
			case getErr != nil && !isNotFound(getErr):
				p.API.LogError("audit card get failed", "request_id", requestID, "post_id", existingID, "error", getErr.Error())
				return
			}
			// Confirmed missing (or moved out of the audit channel): replace below.
		}
		// Side notes before the first lifecycle card would raise the rank and
		// drop Submitted / Step — skip the channel post; history still has it.
		if auditCardIsSideNote(kind) {
			return
		}
		created, createErr := p.API.CreatePost(post)
		if createErr != nil {
			p.API.LogError("audit post failed", "channel_id", ch.Id, "error", createErr.Error())
			return
		}
		if created != nil && created.Id != "" {
			// Create-if-absent when no mapping; replace when the mapped post
			// was gone / moved (OldValue = stale id). Never use nil against
			// a present key — that CAS always fails and every later event
			// would create-then-delete.
			expected := raw
			if len(expected) == 0 {
				expected = nil
			}
			ok, setErr := p.API.KVSetWithOptions(key, []byte(created.Id), model.PluginKVSetOptions{
				Atomic:   true,
				OldValue: expected,
			})
			if setErr != nil {
				p.API.LogError("failed to store audit card lookup", "request_id", requestID, "post_id", created.Id, "error", setErr.Error())
				if delErr := p.API.DeletePost(created.Id); delErr != nil {
					p.API.LogError("failed to roll back audit card after lookup store failure", "post_id", created.Id, "error", delErr.Error())
				}
				return
			}
			if !ok {
				if delErr := p.API.DeletePost(created.Id); delErr != nil {
					p.API.LogError("failed to roll back losing audit card after concurrent create", "post_id", created.Id, "error", delErr.Error())
				}
			}
		}
	})
}

// auditCardIsSideNote reports kinds that annotate a request without moving
// its lifecycle card title (token reminders, attach notes, approve failures).
func auditCardIsSideNote(kind auditOutcome) bool {
	switch kind {
	case auditNote, auditMessage, auditFailedNote:
		return true
	default:
		return false
	}
}

// postAuditCardSideNote posts a short reply under the request's audit card.
func (p *Plugin) postAuditCardSideNote(channelID, cardPostID string, kind auditOutcome, text string) {
	_, title := auditCardStyle(kind)
	body := strings.TrimSpace(text)
	if body == "" {
		body = title
	} else {
		body = title + " — " + body
	}
	reply := &model.Post{
		UserId:    p.botUserID,
		ChannelId: channelID,
		RootId:    cardPostID,
		Message:   body,
	}
	if _, err := p.API.CreatePost(reply); err != nil {
		p.API.LogError("audit card side note failed", "channel_id", channelID, "root_id", cardPostID, "error", err.Error())
	}
}

func auditCardStyle(kind auditOutcome) (color, title string) {
	switch kind {
	case auditApproved:
		return colorApproved, "✅ Approved"
	case auditDenied:
		return colorDenied, "❌ Denied"
	case auditWithdrawn:
		return colorWithdrawn, "↩️ Withdrawn"
	case auditAcknowledged:
		return colorApproved, "✅ Acknowledged"
	case auditExpired:
		return colorExpired, "⌛ Expired"
	case auditSubmitted:
		return colorPending, "📨 Submitted"
	case auditStepApproved:
		return colorApproved, "☑️ Step approved"
	case auditPartial:
		return colorPending, "⚠️ Approved with problems"
	case auditFailed:
		return colorDenied, "⚠️ Failed"
	case auditFailedNote:
		return colorDenied, "⚠️ Failed"
	case auditRefused:
		return colorExpired, "🚫 Refused"
	case auditMessage:
		return colorExpired, "💬 Message"
	case auditClosed:
		return colorWithdrawn, "⏹️ Closed"
	default:
		return colorPending, "• Audit"
	}
}

// auditCardRank orders lifecycle card updates. A lower-rank event must not
// overwrite a higher-rank card (e.g. delayed Submitted after Approved).
// Refused sits below step so a valid step can replace a refused attempt, and a
// refused attempt cannot replace an approved step. Partial / Failed are final
// outcomes (rank 30). Side notes use auditCardIsSideNote and never compete.
func auditCardRank(kind auditOutcome) int {
	switch kind {
	case auditSubmitted:
		return 10
	case auditRefused:
		return 15
	case auditStepApproved:
		return 20
	case auditApproved, auditDenied, auditWithdrawn, auditAcknowledged, auditExpired, auditPartial, auditFailed, auditClosed:
		return 30
	default:
		return 15
	}
}

func auditCardRankFromPost(post *model.Post) int {
	att := extractFirstAttachment(post)
	if att == nil {
		return 0
	}
	switch att.Title {
	case "📨 Submitted":
		return 10
	case "🚫 Refused":
		return 15
	case "☑️ Step approved":
		return 20
	case "✅ Approved", "❌ Denied", "↩️ Withdrawn", "✅ Acknowledged", "⌛ Expired",
		"⚠️ Approved with problems", "⚠️ Failed", "⏹️ Closed":
		return 30
	default:
		return 0
	}
}

// postPermalink builds a Mattermost /{team}/pl/{postID} URL for a post in a
// team channel. Returns "" when SiteURL is unset, the post/channel/team cannot
// be loaded, or the channel has no team (DM/GM).
func (p *Plugin) postPermalink(postID string) string {
	postID = strings.TrimSpace(postID)
	if postID == "" {
		return ""
	}
	base := strings.TrimRight(p.siteURL(), "/")
	if base == "" {
		return ""
	}
	post, appErr := p.API.GetPost(postID)
	if appErr != nil || post == nil || post.ChannelId == "" {
		return ""
	}
	ch, appErr := p.API.GetChannel(post.ChannelId)
	if appErr != nil || ch == nil || ch.TeamId == "" {
		return ""
	}
	team, appErr := p.API.GetTeam(ch.TeamId)
	if appErr != nil || team == nil || team.Name == "" {
		return ""
	}
	return fmt.Sprintf("%s/%s/pl/%s", base, team.Name, postID)
}

// createChannelForRequest creates the channel described by req, adds the requester and any
// designated members, promotes anyone in AdminMemberIDs to channel_admin, and returns the
// created channel. Add-and-promote failures on individual users are logged but don't fail
// the overall operation — a partially-populated channel is better than nothing.
func (p *Plugin) createChannelForRequest(req *channelRequest) (*model.Channel, error) {
	// The prefix's defaults, read now: the setting may have changed since
	// the request was made.
	defaults, _ := p.getConfiguration().defaultsForChannelName(req.Name)
	channel, appErr := p.API.CreateChannel(&model.Channel{
		TeamId:      req.TeamID,
		Name:        req.Name,
		DisplayName: req.DisplayName,
		Type:        model.ChannelType(req.ChannelType),
		Purpose:     req.Purpose,
		Header:      defaults.Header,
		CreatorId:   req.RequesterID,
	})
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to create channel")
	}

	// The plugin bot joins every channel it creates, so it can post the
	// welcome message and later notices as a member. Best-effort: a channel
	// without the bot still beats a failed approval.
	if err := p.joinBotToCreatedChannel(req.TeamID, channel.Id); err != nil {
		p.API.LogWarn("failed to add the plugin bot to created channel",
			"channel_id", channel.Id, "error", err.Error())
	}

	// Union of everyone who should be a member: requester + regular + admin sets.
	// If no explicit Channel Admins were designated, the requester is promoted
	// automatically — a channel with no admin has nobody who can manage it.
	adminIDs := req.AdminMemberIDs
	if len(adminIDs) == 0 {
		adminIDs = []string{req.RequesterID}
	}
	adminSet := map[string]bool{}
	for _, uid := range adminIDs {
		if uid != "" {
			adminSet[uid] = true
		}
	}

	// The prefix's default members join as plain members, if they are
	// active and on the team. They aren't nominees, so a default member
	// who left the team never blocks the approval.
	var defaultIDs []string
	defaultIDs, req.defaultsSkipped = p.resolveDefaultMembers(defaults.Members, req.TeamID)
	for _, skipped := range req.defaultsSkipped {
		p.API.LogWarn("default member from the channel's prefix defaults was not added",
			"channel_id", channel.Id, "username", skipped.Username, "reason", skipped.Reason)
	}
	for _, id := range defaultIDs {
		// The requester is already listed as the requester.
		if id != req.RequesterID && !slices.Contains(req.MemberIDs, id) {
			req.MemberIDs = append(req.MemberIDs, id)
		}
	}

	seen := map[string]bool{}
	addedOK := map[string]bool{}
	promotedOK := map[string]bool{}
	for _, userID := range append(append([]string{req.RequesterID}, req.MemberIDs...), req.AdminMemberIDs...) {
		if userID == "" || seen[userID] {
			continue
		}
		seen[userID] = true
		if _, appErr := p.API.AddChannelMember(channel.Id, userID); appErr != nil {
			p.API.LogWarn("failed to add member to created channel", "channel_id", channel.Id, "user_id", userID, "error", appErr.Error())
			continue
		}
		addedOK[userID] = true
		// Promote to channel admin if they were designated as such.
		// "channel_user channel_admin" is the classic role string;
		// MM handles the scheme-role mapping internally.
		if adminSet[userID] {
			if _, appErr := p.API.UpdateChannelMemberRoles(channel.Id, userID, channelAdminRoleString); appErr != nil {
				p.API.LogWarn("failed to promote member to channel admin",
					"channel_id", channel.Id, "user_id", userID, "error", appErr.Error())
				continue
			}
			promotedOK[userID] = true
		}
	}

	// Trim the request's lists to who was actually added (and, for admins,
	// actually promoted) so the welcome message doesn't claim users were
	// added when the API call failed — e.g. a user who isn't a team member
	// can't be added to the channel.
	req.MemberIDs = filterIDs(req.MemberIDs, addedOK)
	req.AdminMemberIDs = filterIDs(req.AdminMemberIDs, promotedOK)

	return channel, nil
}

// joinBotToCreatedChannel puts the plugin bot on the channel's team and in
// the channel.
func (p *Plugin) joinBotToCreatedChannel(teamID, channelID string) error {
	if p.botUserID == "" {
		return errors.New("plugin bot is not set up")
	}
	if err := p.ensureTeamMember(teamID, p.botUserID); err != nil {
		return errors.Wrap(err, "add bot to team")
	}
	if _, appErr := p.API.AddChannelMember(channelID, p.botUserID); appErr != nil {
		return errors.Wrap(appErr, "add bot to channel")
	}
	return nil
}

// filterIDs returns the elements of ids present in keep, preserving order.
func filterIDs(ids []string, keep map[string]bool) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if keep[id] {
			out = append(out, id)
		}
	}
	return out
}

func (p *Plugin) storeRequest(req *channelRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return errors.Wrap(err, "failed to marshal request")
	}
	if err := p.putPendingRequestKV(kvRequestPrefix+req.ID, data); err != nil {
		return errors.Wrap(err, "failed to store request")
	}
	return nil
}

// loadRequest returns the stored request and its raw KV bytes. The raw
// bytes let callers do an atomic KVCompareAndDelete against exactly what
// was read, rather than re-marshaling (which would silently stop matching
// if the struct ever gained a map field or the on-disk schema evolved).
func (p *Plugin) loadRequest(id string) (*channelRequest, []byte, error) {
	data, appErr := p.API.KVGet(kvRequestPrefix + id)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load request")
	}
	if data == nil {
		return nil, nil, nil
	}
	var req channelRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, nil, errors.Wrap(err, "failed to unmarshal request")
	}
	return &req, data, nil
}

// postApprovalRequest posts a channel-creation request (with Approve/Deny buttons) for an admin to
// act on. Returns the created post's ID and channel ID, which are empty in fallback mode (when the
// request is DM'd to system admins instead of posted to a channel).
// Exercise requests mention nobody, so seeding doesn't notify the channel.
func (p *Plugin) postApprovalRequest(req *channelRequest, requester *model.User) (postID, channelID string, err error) {
	approvalChannel, teamLabel := p.resolveApprovalChannel(req.TeamID)
	// Seed request-team TAs only into that team's own per-team channel (never
	// root fallback). See seedRequestTeamApproversForCard.
	if !req.Exercise {
		p.seedRequestTeamApproversForCard(req.TeamID, approvalChannel)
	}
	header := "@channel — a new channel request needs your review."
	if req.Exercise {
		header = exerciseMarker + ": a new channel request needs your review."
	}
	return p.postApprovalAttachment(req.ID, p.approvalAttachment(req, requester), teamLabel+header, approvalChannel)
}

// postApprovalAttachment delivers an approval attachment to the reviewers. When approvalChannel is
// non-nil, the post goes there; otherwise it falls back to DMing every System Admin so requests are
// never silently dropped. Shared by the channel-creation and channel-admin request flows.
//
// Returns (postID, channelID, error). postID and channelID are empty in fallback mode — in that case
// the ticket messaging features (thread reply forwarding) are unavailable, but approve/deny notifications
// still reach the requester via a new DM root post. Every card posted is recorded under requestID so
// its buttons are recognized as the request's cards; if that record can't be saved, the cards are
// deleted again and the error is returned so the caller drops the request.
func (p *Plugin) postApprovalAttachment(requestID string, attachment *model.MessageAttachment, headerMessage string, approvalChannel *model.Channel) (postID, channelID string, err error) {
	var cardIDs []string
	if approvalChannel != nil {
		post := &model.Post{
			UserId:    p.botUserID,
			ChannelId: approvalChannel.Id,
			Message:   headerMessage,
		}
		model.ParseMessageAttachment(post, []*model.MessageAttachment{attachment})
		created, postErr := p.API.CreatePost(post)
		if postErr != nil {
			return "", "", errors.Wrap(postErr, "failed to post approval request")
		}
		postID, channelID = created.Id, approvalChannel.Id
		cardIDs = []string{created.Id}
	} else {
		cardIDs, err = p.postApprovalToSystemAdmins(attachment)
		if err != nil {
			return "", "", err
		}
	}

	if err := p.saveApprovalCards(requestID, cardIDs); err != nil {
		p.API.LogError("failed to record approval cards", "request_id", requestID, "error", err.Error())
		p.deleteApprovalCardPosts(cardIDs)
		return "", "", err
	}
	return postID, channelID, nil
}

// postApprovalToSystemAdmins DMs the approval request to every System Admin. Any admin can act on
// it; once one does, the others' copies resolve to an "already handled" message. Returns the IDs of
// the posts it created.
func (p *Plugin) postApprovalToSystemAdmins(attachment *model.MessageAttachment) ([]string, error) {
	admins, appErr := p.API.GetUsers(&model.UserGetOptions{Role: model.SystemAdminRoleId, Active: true, Page: 0, PerPage: 100})
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to list System Admins")
	}

	var posted []string
	for _, admin := range admins {
		if !isNotifiableUser(admin) || admin.Id == p.botUserID {
			continue
		}
		dm, appErr := p.API.GetDirectChannel(admin.Id, p.botUserID)
		if appErr != nil {
			p.API.LogWarn("failed to open DM with System Admin", "user_id", admin.Id, "error", appErr.Error())
			continue
		}
		post := &model.Post{UserId: p.botUserID, ChannelId: dm.Id}
		model.ParseMessageAttachment(post, []*model.MessageAttachment{attachment})
		created, appErr := p.API.CreatePost(post)
		if appErr != nil {
			p.API.LogWarn("failed to DM approval request to System Admin", "user_id", admin.Id, "error", appErr.Error())
			continue
		}
		posted = append(posted, created.Id)
	}

	if len(posted) == 0 {
		return nil, errors.New("no System Admins are available to receive the approval request")
	}
	return posted, nil
}

// isNotifiableUser reports whether u should receive approval notifications:
// an active, local, human account.
func isNotifiableUser(u *model.User) bool {
	return u != nil && !u.IsBot && u.DeleteAt == 0 && !u.IsRemote()
}

// approvalAttachment builds the Slack attachment (with Approve/Deny buttons) describing a request.
// Team is first and full-width so approvers scanning root or per-team queues see which
// team the channel will live in without relying on the message preamble alone.
// Members and Channel Admins stay in Fields (always visible). Purpose and prefix
// notes go in Text so Mattermost's "Show more" collapses long prose.
func (p *Plugin) approvalAttachment(req *channelRequest, requester *model.User) *model.MessageAttachment {
	visibility := "Public"
	if req.ChannelType == channelTypePrivate {
		visibility = "Private"
	}

	teamName := p.teamDisplayName(req.TeamID)
	fields := []*model.MessageAttachmentField{
		{Title: "Team", Value: escapeMarkdown(teamName), Short: false},
		{Title: "Requested by", Value: fmt.Sprintf("@%s", requester.Username), Short: true},
		{Title: "Visibility", Value: visibility, Short: true},
		{Title: "Channel name", Value: escapeMarkdown(req.DisplayName), Short: true},
		{Title: "URL", Value: req.Name, Short: true},
	}
	if req.CategoryName != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Sidebar category", Value: escapeMarkdown(req.CategoryName), Short: true})
	}
	if list := p.mentionBulletList(req.MemberIDs); list != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Members to add", Value: list, Short: false})
	}
	if list := p.mentionBulletList(req.AdminMemberIDs); list != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Channel Admins to add", Value: list, Short: false})
	}

	var details []string
	if req.Purpose != "" {
		details = append(details, fmt.Sprintf("**Purpose:** %s", escapeMarkdown(req.Purpose)))
	}
	if d, ok := p.getConfiguration().defaultsForChannelName(req.Name); ok {
		if summary := prefixDefaultsSummary(d); summary != "" {
			details = append(details, "**Prefix defaults:** "+summary)
		}
	}

	title := "Channel creation request"
	if teamName != "" && teamName != "(unknown team)" {
		title = fmt.Sprintf("Channel creation request — %s", escapeMarkdown(teamName))
	}

	siteURL := "/plugins/" + manifest.Id
	return &model.MessageAttachment{
		Title:   exerciseLabel(req.Exercise) + title,
		Color:   "#0058CC",
		Fields:  fields,
		Text:    strings.Join(details, "\n"),
		Footer:  requestIDFooter(req.ID),
		Actions: p.approvalActions(req.ID, siteURL),
	}
}

// requestIDFooter names the request on its approval card, so an approver
// can act on it with the approve or deny subcommand.
func requestIDFooter(requestID string) string {
	return "Request ID: " + requestID
}

// teamDisplayName returns the team's display name for approval cards.
// Falls back to the team ID when lookup fails so the Team field is never blank.
func (p *Plugin) teamDisplayName(teamID string) string {
	if teamID == "" {
		return "(unknown team)"
	}
	team, appErr := p.API.GetTeam(teamID)
	if appErr != nil || team == nil {
		return teamID
	}
	if name := strings.TrimSpace(team.DisplayName); name != "" {
		return name
	}
	if name := strings.TrimSpace(team.Name); name != "" {
		return name
	}
	return teamID
}

func (p *Plugin) approvalActions(requestID, siteURL string) []*model.PostAction {
	return []*model.PostAction{
		{
			Id:    "approve",
			Name:  "Approve",
			Type:  model.PostActionTypeButton,
			Style: "primary",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeApprove,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
		{
			Id:    "deny",
			Name:  "Deny",
			Type:  model.PostActionTypeButton,
			Style: "danger",
			Integration: &model.PostActionIntegration{
				URL:     siteURL + routeDeny,
				Context: map[string]any{actionContextRequestID: requestID},
			},
		},
	}
}

// addChannelToSidebarCategory places the newly-created channel in the
// requester's chosen sidebar category for all relevant users (requester +
// members + channel admins). Best-effort: failures are logged and don't
// block the overall approval flow.
func (p *Plugin) addChannelToSidebarCategory(channelID, teamID string, req *channelRequest) {
	if req.CategoryName == "" {
		return
	}
	seen := map[string]bool{}
	for _, uid := range append([]string{req.RequesterID}, append(req.MemberIDs, req.AdminMemberIDs...)...) {
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		if err := p.placeChannelInCategory(uid, teamID, channelID, req.CategoryName); err != nil {
			p.API.LogWarn("failed to place channel in sidebar category",
				"user_id", uid, "category", req.CategoryName, "error", fmt.Sprintf("%v", err))
		}
	}
}

// placeChannelInCategory adds channelID to the named sidebar category for a
// single user. Match is case-insensitive against existing custom/display names.
// If nothing matches, a new custom category is created with that display name
// (so requesters can type a new bucket in the same form field).
//
// Never return a typed-nil *model.AppError as error — that interfaces as
// non-nil and panics on .Error() (which broke Approve squash after create).
func (p *Plugin) placeChannelInCategory(userID, teamID, channelID, categoryName string) error {
	categoryName = strings.TrimSpace(categoryName)
	if categoryName == "" {
		return nil
	}
	cats, appErr := p.API.GetChannelSidebarCategories(userID, teamID)
	if appErr != nil {
		// Never return a typed-nil *model.AppError as error — interfaces as non-nil.
		return errors.New(appErr.Error())
	}
	if cats != nil {
		for _, cat := range cats.Categories {
			if cat == nil || !strings.EqualFold(cat.DisplayName, categoryName) {
				continue
			}
			if slices.Contains(cat.Channels, channelID) {
				return nil // already in this category
			}
			cat.Channels = append(cat.Channels, channelID)
			if _, updateErr := p.API.UpdateChannelSidebarCategories(userID, teamID, []*model.SidebarCategoryWithChannels{cat}); updateErr != nil {
				return errors.New(updateErr.Error())
			}
			return nil
		}
	}

	if _, createErr := p.API.CreateChannelSidebarCategory(userID, teamID, &model.SidebarCategoryWithChannels{
		UserId:      userID,
		TeamId:      teamID,
		DisplayName: categoryName,
		Type:        model.SidebarCategoryCustom,
		Channels:    []string{channelID},
	}); createErr != nil {
		return errors.New(createErr.Error())
	}
	return nil
}

// mentionList renders a list of user IDs as @mentions for display.
func (p *Plugin) mentionList(userIDs []string) string {
	mentions := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if user, appErr := p.API.GetUser(id); appErr == nil {
			mentions = append(mentions, "@"+user.Username)
		}
	}
	return strings.Join(mentions, ", ")
}

// mentionBulletList is mentionList as one @user per line for approval-card
// Fields so nominated people stay readable when several are requested.
// Usernames only — cards also go to requesters, so full names must not
// bypass PrivacySettings.ShowFullName.
func (p *Plugin) mentionBulletList(userIDs []string) string {
	lines := make([]string, 0, len(userIDs))
	seen := map[string]bool{}
	for _, id := range userIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		user, appErr := p.API.GetUser(id)
		if appErr != nil || user == nil {
			lines = append(lines, "• "+id)
			continue
		}
		lines = append(lines, "• @"+user.Username)
	}
	return strings.Join(lines, "\n")
}
