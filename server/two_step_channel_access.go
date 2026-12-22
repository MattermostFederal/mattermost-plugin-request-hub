package main

import (
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
	"github.com/pkg/errors"
)

// twoStepChannelReconcileJobKey is the cluster job name for the periodic
// two-step / Team Admin visibility reconcile.
const twoStepChannelReconcileJobKey = "two_step_channel_reconcile"

// securityPoolMaxMembers caps usergroup / attribute security-pool listing so
// a misconfigured LDAP sync cannot expand into a runaway scan. Members past
// this cap can still approve (authz uses pool checks), but are not seeded into
// bot/webhook channels until login. Documented in docs/admin-guide.md.
const securityPoolMaxMembers = 75

// UserHasLoggedIn adds or evicts the user from bot/webhook/audit channels
// based on current pool / admin status. Mattermost has no plugin hook for
// custom-group membership changes, so login + periodic reconcile cover joins
// and demotions. Also reconciles primary-team Team Admin visibility (seed on
// promote, evict from root/team/audit on demote) and per-team channel-requests
// membership after a secondary-team demotion.
func (p *Plugin) UserHasLoggedIn(_ *plugin.Context, user *model.User) {
	if user == nil || user.Id == "" || user.Id == p.botUserID || user.IsBot || user.DeleteAt != 0 {
		return
	}
	go func() {
		defer p.logRecoveredPanic("login access reconcile")
		p.reconcileTwoStepAccessForUser(user)
		p.reconcilePrimaryTeamAdminVisibilityForUser(user)
		p.reconcilePerTeamApprovalAccessForUser(user)
	}()
}

// startTwoStepChannelReconciler periodically adds current pool members to the
// bot/webhook/audit channels and evicts demoted Team Admins from primary
// visibility channels and per-team channel-requests. Runs on one cluster node
// at a time.
func (p *Plugin) startTwoStepChannelReconciler() {
	p.stopTwoStepChannelReconciler()
	run := func() {
		defer p.logRecoveredPanic("two-step channel reconcile")
		p.reconcileTwoStepApproverChannels()
		p.evictStalePrimaryTeamAdminChannelMembers()
		p.evictStalePerTeamApprovalChannelMembers()
		// Light managed-category pass: known approver sets only (no
		// GetUsersInChannel paging). Keeps RH channels in the sidebar
		// category if a user cleared them without a heavy member walk.
		p.reconcileManagedSidebarCategoriesLight()
	}
	// Immediate pass on every node at activation (Schedule waits for the first
	// interval). Overlap with the cluster job and OnActivate sync is intentional:
	// those paths are idempotent (CAS seed ledger) and we prefer a fresh pass
	// over delaying until the first interval on a single node.
	go run()
	job, err := cluster.Schedule(p.API, twoStepChannelReconcileJobKey, cluster.MakeWaitForInterval(twoStepChannelReconcileInterval), run)
	if err != nil {
		p.API.LogError("failed to schedule two-step channel reconcile", "error", err.Error())
		return
	}
	p.twoStepReconcileJob = job
}

// warnSecurityPoolCapOnce logs when listing hits securityPoolMaxMembers.
// Keyed by pool label (not count): at the cap the member count is always the
// max, so a count fingerprint would never change. Callers also pass complete
// under-cap listings, which clear the flag so a new overrun warns again.
// Failed listings must not call it. sync.Map-safe across reconcile / config /
// request goroutines.
func (p *Plugin) warnSecurityPoolCapOnce(pool string, members int) {
	if pool == "" {
		return
	}
	if members < securityPoolMaxMembers {
		p.securityPoolCapWarned.Delete(pool)
		return
	}
	if _, loaded := p.securityPoolCapWarned.LoadOrStore(pool, struct{}{}); loaded {
		return
	}
	p.API.LogWarn("two-step channel access: security pool listing hit member cap; extra members can still approve but are not seeded into bot/webhook/audit until login",
		"pool", pool, "members", members, "max_members", securityPoolMaxMembers)
}

func (p *Plugin) stopTwoStepChannelReconciler() {
	if p.twoStepReconcileJob == nil {
		return
	}
	if err := p.twoStepReconcileJob.Close(); err != nil {
		p.API.LogWarn("failed to stop two-step channel reconcile", "error", err.Error())
	}
	p.twoStepReconcileJob = nil
}

// reconcileTwoStepApproverChannels is the periodic path: group/attribute member
// listing only.
func (p *Plugin) reconcileTwoStepApproverChannels() {
	cfg := p.getConfiguration()
	switch cfg.twoStepMode() {
	case twoStepModeSystemAdmin:
		return
	case twoStepModeUserGroup, twoStepModeAttribute:
		// continue
	default:
		return
	}
	ids := p.listTwoStepApproverUserIDs()
	if len(ids) == 0 {
		return
	}
	p.API.LogInfo("two-step channel access: periodic reconcile", "count", len(ids))
	for _, userID := range ids {
		if userID == "" || userID == p.botUserID {
			continue
		}
		p.addUserToTwoStepApprovalChannels(userID)
	}
	p.evictStaleTwoStepApproverChannelMembers()
}

// twoStepApproverChannels are the private channels the security pool is seeded
// into: bot + webhook approval, plus the audit channel so reviewers can follow
// the trail without a System Admin seat. New audit seeds are held back while
// an open bug card is still posted there (see addUserToTwoStepApprovalChannel);
// demotion eviction still walks this full list.
func (p *Plugin) twoStepApproverChannels() []*model.Channel {
	out := make([]*model.Channel, 0, 3)
	for _, ch := range []*model.Channel{
		p.ensureBotApprovalChannel(),
		p.ensureWebhookApprovalChannel(),
		p.ensureAuditChannel(),
	} {
		if ch != nil {
			out = append(out, ch)
		}
	}
	return out
}

// syncTwoStepApproverChannels reseeds every current security/system pool
// member into bot + webhook + audit channels (idempotent). Also links
// LDAP/plugin syncable groups as channel AutoAdd syncables when supported.
// Custom user groups are not syncable in Mattermost — those members are
// added via explicit AddChannelMember below (and on login / periodic reconcile).
// In System Admin mode there is no pool to seed; instead drop former
// security reviewers from bot/webhook after a mode switch (activation /
// OnConfigurationChange).
func (p *Plugin) syncTwoStepApproverChannels() {
	if p.getConfiguration().twoStepMode() == twoStepModeSystemAdmin {
		p.evictStaleTwoStepApproverChannelMembers()
		return
	}
	for _, ch := range p.twoStepApproverChannels() {
		p.linkTwoStepGroupsToChannel(ch)
	}
	ids := p.listTwoStepApproverUserIDs()
	p.API.LogInfo("two-step channel access: reseeding approvers into bot/webhook/audit channels",
		"count", len(ids))
	if len(ids) == 0 {
		p.warnNoSecurityApprovers()
		// An empty or missing pool is not a confident "everyone is out" —
		// skip eviction so hand-added observers and SIEM bots stay put.
		return
	}
	for _, userID := range ids {
		if userID == "" || userID == p.botUserID {
			continue
		}
		p.addUserToTwoStepApprovalChannels(userID)
	}
	p.evictStaleTwoStepApproverChannelMembers()
}

// linkTwoStepGroupsToChannel attaches a syncable (LDAP/plugin) security
// group to the channel with AutoAdd. Custom user groups are skipped —
// Mattermost only syncs LDAP/plugin group sources (custom members are
// added individually via listTwoStepApproverUserIDs).
// warnNoSecurityApprovers logs, once per sync (activation and each change
// to the pool settings), that the security pool has nobody in it. Bot and
// webhook requests then wait at the security step: System Admins don't
// cover it in attribute or usergroup mode.
func (p *Plugin) warnNoSecurityApprovers() {
	cfg := p.getConfiguration()
	switch cfg.twoStepMode() {
	case twoStepModeUserGroup:
		p.API.LogWarn("two-step approvals: the security approver group has no usable members, so bot and webhook requests can't get a security approval. "+
			"Create the group and add members, or, for a custom group, turn on Allow custom approver groups.",
			"group", cfg.approverGroupName(stepSecurity))
	case twoStepModeAttribute:
		p.API.LogWarn("two-step approvals: nobody holds the security approver attribute, so bot and webhook requests can't get a security approval. "+
			"Create the attribute (admin-managed or synced) and set it on the security reviewers.",
			"attribute", cfg.approverAttributeName(stepSecurity))
	}
}

func (p *Plugin) linkTwoStepGroupsToChannel(ch *model.Channel) {
	if ch == nil || p.getConfiguration().twoStepMode() != twoStepModeUserGroup {
		return
	}
	name := p.getConfiguration().approverGroupName(stepSecurity)
	if name == "" {
		return
	}
	group, err := p.resolveApproverGroup(name)
	if err != nil || !group.IsSyncable() {
		return
	}
	if ch.TeamId != "" {
		if _, err := p.API.UpsertGroupSyncable(model.NewGroupTeam(group.Id, ch.TeamId, true)); err != nil {
			p.API.LogDebug("two-step channel access: group→team syncable skipped",
				"group", name, "team_id", ch.TeamId, "error", err.Error())
		}
	}
	if _, err := p.API.UpsertGroupSyncable(model.NewGroupChannel(group.Id, ch.Id, true)); err != nil {
		p.API.LogDebug("two-step channel access: group→channel syncable skipped",
			"group", name, "channel_id", ch.Id, "error", err.Error())
		return
	}
	if syncErr := p.API.CreateDefaultSyncableMemberships(model.CreateDefaultMembershipParams{
		ReAddRemovedMembers: true,
		ScopedChannelID:     &ch.Id,
	}); syncErr != nil {
		p.API.LogDebug("two-step channel access: CreateDefaultSyncableMemberships skipped",
			"channel_id", ch.Id, "error", syncErr.Error())
	}
}

// ensureTwoStepApproverChannelAccess adds user to bot/webhook channels when
// they qualify for either two-step pool (security or system).
func (p *Plugin) ensureTwoStepApproverChannelAccess(user *model.User) {
	p.reconcileTwoStepAccessForUser(user)
}

// reconcileTwoStepAccessForUser adds the user when they still qualify, or
// removes them from bot/webhook/audit channels when demoted (unless System
// Admin or Team Admin on the approval team). Only runs in User Groups /
// Attributes mode. Audit eviction is ledger-only (hand-added observers stay);
// bot/webhook remove anyone who no longer qualifies. Guests are skipped.
func (p *Plugin) reconcileTwoStepAccessForUser(user *model.User) {
	if user == nil || user.Id == "" || user.Id == p.botUserID || user.IsBot || user.IsGuest() || user.DeleteAt != 0 {
		return
	}
	switch p.getConfiguration().twoStepMode() {
	case twoStepModeUserGroup, twoStepModeAttribute:
		// continue
	default:
		return
	}
	for _, ch := range p.twoStepApproverChannels() {
		if p.userShouldSeedIntoTwoStepChannel(user, ch.TeamId) {
			p.addUserToTwoStepApprovalChannel(ch, user.Id)
			continue
		}
		retain, confident := p.shouldRetainTwoStepApprovalChannelAccess(user, ch.TeamId)
		if !confident || retain {
			continue
		}
		audit := ch.Name == "mattermost-audit-requests"
		if audit && !p.isTAVisibilitySeeded(ch.Id, user.Id) {
			continue
		}
		if audit {
			evicted, delErr := p.evictSeededMember(ch, user.Id, func() bool {
				keep, ok := p.shouldRetainTwoStepApprovalChannelAccess(user, ch.TeamId)
				return ok && keep
			})
			if delErr != nil {
				p.API.LogDebug("two-step channel access: evict on login/reconcile",
					"channel_id", ch.Id, "user_id", user.Id, "error", delErr.Error())
				continue
			}
			if evicted {
				p.API.LogInfo("two-step channel access: evicted demoted approver",
					"user_id", user.Id, "username", user.Username, "channel_id", ch.Id)
			}
			continue
		}
		if delErr := p.API.DeleteChannelMember(ch.Id, user.Id); delErr != nil && !isNotFound(delErr) {
			p.API.LogDebug("two-step channel access: evict on login/reconcile",
				"channel_id", ch.Id, "user_id", user.Id, "error", delErr.Error())
			continue
		}
		_ = p.clearTAVisibilitySeeded(ch.Id, user.Id)
		p.API.LogInfo("two-step channel access: evicted demoted approver",
			"user_id", user.Id, "username", user.Username, "channel_id", ch.Id)
	}
}

// evictStaleTwoStepApproverChannelMembers removes channel members who are no
// longer in a two-step pool and are not System Admin / Team Admin. Bot and
// webhook use a full member walk (pre-ledger behavior). Audit is ledger-only
// so hand-added observers stay. In System Admin mode, bot/webhook still drop
// anyone who is not a System Admin after a mode switch from usergroup/attr.
func (p *Plugin) evictStaleTwoStepApproverChannelMembers() {
	cfg := p.getConfiguration()
	switch cfg.twoStepMode() {
	case twoStepModeSystemAdmin:
		for _, ch := range []*model.Channel{p.ensureBotApprovalChannel(), p.ensureWebhookApprovalChannel()} {
			p.evictNonSystemAdminsFromApprovalChannel(ch)
		}
		return
	case twoStepModeUserGroup, twoStepModeAttribute:
		// continue
	default:
		return
	}
	for _, ch := range p.twoStepApproverChannels() {
		p.evictStaleMembersFromTwoStepChannel(ch)
	}
}

func (p *Plugin) evictStaleMembersFromTwoStepChannel(ch *model.Channel) {
	if ch == nil {
		return
	}
	ledgerOnly := ch.Name == "mattermost-audit-requests"
	var seeded map[string]struct{}
	if ledgerOnly {
		seeded = p.loadTAVisibilitySeededSet(ch.Id)
		if len(seeded) == 0 {
			return
		}
	}
	const perPage = 100
	for page := 0; ; page++ {
		members, appErr := p.API.GetChannelMembers(ch.Id, page, perPage)
		if appErr != nil {
			p.API.LogWarn("two-step channel access: GetChannelMembers failed",
				"channel_id", ch.Id, "error", appErr.Error())
			return
		}
		for i := range members {
			m := &members[i]
			if m.UserId == "" || m.UserId == p.botUserID {
				continue
			}
			if ledgerOnly {
				if _, ok := seeded[m.UserId]; !ok {
					continue
				}
			}
			user, uErr := p.API.GetUser(m.UserId)
			if uErr != nil || user == nil || user.IsBot {
				continue
			}
			retain, confident := p.shouldRetainTwoStepApprovalChannelAccess(user, ch.TeamId)
			if !confident || retain {
				continue
			}
			if ledgerOnly {
				evicted, delErr := p.evictSeededMember(ch, m.UserId, func() bool {
					keep, ok := p.shouldRetainTwoStepApprovalChannelAccess(user, ch.TeamId)
					return ok && keep
				})
				if delErr != nil {
					p.API.LogWarn("two-step channel access: failed to evict demoted approver",
						"channel_id", ch.Id, "user_id", m.UserId, "error", delErr.Error())
					continue
				}
				if evicted {
					p.API.LogInfo("two-step channel access: evicted demoted approver",
						"user_id", m.UserId, "username", user.Username, "channel_id", ch.Id)
				}
				continue
			}
			// Bot/webhook: full member walk; clear a ledger entry when present.
			if delErr := p.API.DeleteChannelMember(ch.Id, m.UserId); delErr != nil && !isNotFound(delErr) {
				p.API.LogWarn("two-step channel access: failed to evict demoted approver",
					"channel_id", ch.Id, "user_id", m.UserId, "error", delErr.Error())
				continue
			}
			_ = p.clearTAVisibilitySeeded(ch.Id, m.UserId)
			p.API.LogInfo("two-step channel access: evicted demoted approver",
				"user_id", m.UserId, "username", user.Username, "channel_id", ch.Id)
		}
		if len(members) < perPage {
			return
		}
	}
}

// evictNonSystemAdminsFromApprovalChannel drops everyone except the bot,
// System Admins, and approval-team Team Admins (same retain rule as
// shouldRetainTwoStepApprovalChannelAccess). Used for bot/webhook after
// switching to System Admin mode.
func (p *Plugin) evictNonSystemAdminsFromApprovalChannel(ch *model.Channel) {
	if ch == nil {
		return
	}
	const perPage = 100
	for page := 0; ; page++ {
		members, appErr := p.API.GetChannelMembers(ch.Id, page, perPage)
		if appErr != nil {
			p.API.LogWarn("two-step channel access: GetChannelMembers failed",
				"channel_id", ch.Id, "error", appErr.Error())
			return
		}
		for i := range members {
			m := &members[i]
			if m.UserId == "" || m.UserId == p.botUserID {
				continue
			}
			user, uErr := p.API.GetUser(m.UserId)
			if uErr != nil || user == nil || user.IsBot || user.IsSystemAdmin() {
				continue
			}
			if ch.TeamId != "" && p.userIsTeamAdmin(ch.TeamId, user.Id) {
				continue
			}
			if delErr := p.API.DeleteChannelMember(ch.Id, m.UserId); delErr != nil && !isNotFound(delErr) {
				p.API.LogWarn("two-step channel access: failed to evict after System Admin mode switch",
					"channel_id", ch.Id, "user_id", m.UserId, "error", delErr.Error())
				continue
			}
			_ = p.clearTAVisibilitySeeded(ch.Id, m.UserId)
			p.API.LogInfo("two-step channel access: evicted after System Admin mode switch",
				"user_id", m.UserId, "username", user.Username, "channel_id", ch.Id)
		}
		if len(members) < perPage {
			return
		}
	}
}

// shouldRetainTwoStepApprovalChannelAccess reports whether user should stay in
// bot/webhook/audit channels. confident=false means a pool lookup failed or
// the pool is empty/missing — caller must not evict (fail closed). Team Admins
// are retained (not evicted) but are not auto-seeded — see
// userShouldSeedIntoTwoStepChannel.
func (p *Plugin) shouldRetainTwoStepApprovalChannelAccess(user *model.User, teamID string) (retain, confident bool) {
	if user == nil || user.Id == "" || user.Id == p.botUserID || user.IsBot {
		return true, true
	}
	if user.DeleteAt != 0 || user.IsGuest() {
		return false, true
	}
	if user.IsSystemAdmin() {
		return true, true
	}
	if p.userIsTeamAdmin(teamID, user.Id) {
		return true, true
	}
	return p.userInSecurityApproverPool(user)
}

// userShouldSeedIntoTwoStepChannel reports whether login / sync should add the
// user to bot/webhook/audit. Security-pool members qualify. System Admins are
// seeded by addSystemAdminsToChannel (unrecorded existing seats). Team Admins
// alone do not — TA watch-only seating is owned by primary visibility toggles.
func (p *Plugin) userShouldSeedIntoTwoStepChannel(user *model.User, _ string) bool {
	if user == nil || user.Id == "" || user.Id == p.botUserID || user.IsBot || user.IsGuest() || user.DeleteAt != 0 {
		return false
	}
	if user.IsSystemAdmin() {
		return false
	}
	inPool, confident := p.userInSecurityApproverPool(user)
	return confident && inPool
}

// userInSecurityApproverPool reports whether user is in the configured
// security group / attribute pool. confident=false means the lookup failed or
// the pool is unset — callers must not treat that as "out of pool".
func (p *Plugin) userInSecurityApproverPool(user *model.User) (inPool, confident bool) {
	if user == nil {
		return false, false
	}
	cfg := p.getConfiguration()
	switch cfg.twoStepMode() {
	case twoStepModeSystemAdmin:
		// Login reconcile is gated off in this mode; periodic eviction is too.
		// Keep hand-added audit members until an admin removes them.
		return true, true
	case twoStepModeUserGroup:
		name := cfg.approverGroupName(stepSecurity)
		if name == "" {
			return false, false
		}
		in, err := p.userInApproverGroup(user.Id, name)
		if err != nil {
			return false, false
		}
		return in, true
	case twoStepModeAttribute:
		attr := cfg.approverAttributeName(stepSecurity)
		if attr == "" {
			return false, false
		}
		ok, err := p.userIsApprover(user, attr)
		if err != nil {
			return false, false
		}
		return ok, true
	default:
		return false, false
	}
}

func (p *Plugin) userIsTeamAdmin(teamID, userID string) bool {
	if teamID == "" || userID == "" {
		return false
	}
	m, appErr := p.API.GetTeamMember(teamID, userID)
	if appErr != nil || m == nil || m.DeleteAt != 0 {
		return false
	}
	return isTeamAdminMember(m)
}

// addUserToTwoStepApprovalChannels ensures the user is on the approval team and
// a member of the bot + webhook + audit private channels. Guests, bots and
// deactivated users are skipped — the audit channel shows every team's trail.
func (p *Plugin) addUserToTwoStepApprovalChannels(userID string) {
	if userID == "" || userID == p.botUserID {
		return
	}
	user, appErr := p.API.GetUser(userID)
	if appErr != nil || user == nil || user.DeleteAt != 0 || user.IsBot || user.IsGuest() {
		return
	}
	for _, ch := range p.twoStepApproverChannels() {
		p.addUserToTwoStepApprovalChannel(ch, userID)
	}
}

// addUserToTwoStepApprovalChannel seeds userID into a bot/webhook/audit
// channel and claims an already-present membership into the seed ledger.
// Audit seeding waits while an open bug report card is still in that channel
// (same gate as primary TA visibility).
func (p *Plugin) addUserToTwoStepApprovalChannel(ch *model.Channel, userID string) {
	if ch == nil || userID == "" {
		return
	}
	if ch.Name == "mattermost-audit-requests" && p.auditChannelHasOpenBugCards(ch.Id) {
		return
	}
	if ch.TeamId != "" {
		if _, appErr := p.API.CreateTeamMember(ch.TeamId, userID); appErr != nil {
			p.API.LogDebug("two-step channel access: CreateTeamMember",
				"team_id", ch.TeamId, "user_id", userID, "error", appErr.Error())
		}
	}
	// Bot/webhook claim already-present members (pre-ledger upgrade). Audit
	// is new seeding in this PR — leave hand-added observers unrecorded.
	seeded := false
	if ch.Name == "mattermost-audit-requests" {
		seeded = p.ensureSeededMember(ch.Id, userID)
	} else {
		seeded = p.ensureTwoStepSeededMember(ch.Id, userID)
	}
	if !seeded {
		return
	}
	if ch.TeamId != "" {
		p.addChannelToPermissionsCategory(userID, ch.TeamId, ch.Id)
	}
}

func (p *Plugin) addUserToApprovalChannel(ch *model.Channel, userID string) {
	if ch == nil || userID == "" {
		return
	}
	if ch.TeamId != "" {
		if _, appErr := p.API.CreateTeamMember(ch.TeamId, userID); appErr != nil {
			p.API.LogDebug("two-step channel access: CreateTeamMember",
				"team_id", ch.TeamId, "user_id", userID, "error", appErr.Error())
		}
	}
	if !p.ensureSeededMember(ch.Id, userID) {
		return
	}
	if ch.TeamId != "" {
		p.addChannelToPermissionsCategory(userID, ch.TeamId, ch.Id)
	}
}

// addUserToApprovalChannelIfTeamMember adds userID to ch only when they are
// already an active member of ch's team. Used for SysAdmin visibility on login
// so we do not silently join them to the Approval team. Memberships this
// path adds are recorded as plugin-seeded so losing System Admin evicts them;
// existing (possibly hand-added) memberships are left unrecorded.
func (p *Plugin) addUserToApprovalChannelIfTeamMember(ch *model.Channel, userID string) {
	if ch == nil || userID == "" {
		return
	}
	if ch.TeamId != "" {
		m, appErr := p.API.GetTeamMember(ch.TeamId, userID)
		if appErr != nil || m == nil || m.DeleteAt != 0 {
			return
		}
	}
	if !p.ensureSeededMember(ch.Id, userID) {
		return
	}
	if ch.TeamId != "" {
		p.addChannelToPermissionsCategory(userID, ch.TeamId, ch.Id)
	}
}

// listTwoStepApproverUserIDs returns pool member IDs.
func (p *Plugin) listTwoStepApproverUserIDs() []string {
	cfg := p.getConfiguration()
	seen := map[string]struct{}{}
	var out []string
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}

	switch cfg.twoStepMode() {
	case twoStepModeSystemAdmin:
		return nil
	case twoStepModeUserGroup:
		for _, id := range p.listApproverGroupMemberIDs(cfg.approverGroupName(stepSecurity)) {
			add(id)
		}
	default:
		for _, id := range p.listApproverAttributeUserIDs(cfg.approverAttributeName(stepSecurity)) {
			add(id)
		}
	}
	return out
}

// normalizeApproverGroupName trims whitespace and a leading @ so admins can
// paste either "security-approvers" or "@security-approvers".
func normalizeApproverGroupName(groupName string) string {
	groupName = strings.TrimSpace(groupName)
	return strings.TrimPrefix(groupName, "@")
}

// lookupApproverGroup does the quiet search for the security approver pool.
// LDAP and plugin-synced groups match by name or display name and are
// preferred. A custom group matches by name only (its display name is chosen
// by whoever manages it), and only while AllowCustomApproverGroups is on.
// It returns the match, or nil with customBlocked set when the only match is
// a custom group while that setting is off. It neither warns nor returns a
// not-found error, so callers decide how to react: resolveApproverGroup
// reports, ensureApproverSecurityGroup heals.
func (p *Plugin) lookupApproverGroup(groupName string) (match *model.Group, customBlocked bool, err error) {
	groupName = normalizeApproverGroupName(groupName)
	if groupName == "" {
		return nil, false, nil
	}

	want := strings.ToLower(groupName)
	// ensureApproverSecurityGroup creates the custom group under this slug.
	wantCustomName := slugifyGroupName(groupName)
	allowCustom := p.getConfiguration().AllowCustomApproverGroups
	var customMatch *model.Group

	// consider returns g when it is a preferred (non-custom) match. A custom
	// match is only remembered as the fallback.
	consider := func(g *model.Group) *model.Group {
		if g == nil || g.DeleteAt != 0 {
			return nil
		}
		name := ""
		if g.Name != nil {
			name = strings.ToLower(*g.Name)
		}
		if g.Source == model.GroupSourceCustom {
			if name == "" || (name != want && name != wantCustomName) {
				return nil
			}
			if !allowCustom {
				customBlocked = true
			} else if customMatch == nil {
				customMatch = g
			}
			return nil
		}
		if name == want || strings.ToLower(g.DisplayName) == want {
			return g
		}
		return nil
	}

	// Group names are unique, so an exact-name hit is final even for a custom
	// group; the LDAP preference only breaks ties among search results.
	if group, appErr := p.API.GetGroupByName(groupName); appErr == nil {
		if m := consider(group); m != nil {
			return m, false, nil
		}
		if customMatch != nil {
			return customMatch, false, nil
		}
	}

	groups, searchErr := p.API.GetGroups(0, 100, model.GroupSearchOpts{Q: groupName, FilterAllowReference: true}, nil)
	if searchErr != nil {
		p.API.LogDebug("two-step channel access: GetGroups failed", "group", groupName, "error", searchErr.Error())
	} else {
		for _, g := range groups {
			if m := consider(g); m != nil {
				return m, false, nil
			}
		}
	}

	bySource, appErr := p.API.GetGroupsBySource(model.GroupSourceLdap)
	if appErr != nil {
		if customMatch != nil {
			return customMatch, false, nil
		}
		return nil, customBlocked, errors.Wrap(appErr, "failed to list LDAP groups")
	}
	for _, g := range bySource {
		if m := consider(g); m != nil {
			return m, false, nil
		}
	}

	if customMatch != nil {
		return customMatch, false, nil
	}

	// GetGroups failed and LDAP found nothing: treat as lookup failure, not a
	// clean miss (ensureApproverSecurityGroup must not CreateGroup).
	if searchErr != nil {
		return nil, customBlocked, errors.Wrap(searchErr, "failed to search groups")
	}

	return nil, customBlocked, nil
}

// resolveApproverGroup finds the group configured as the security approver
// pool. LDAP and plugin-synced groups match by name or display name; a custom
// group matches by name only and is accepted only when AllowCustomApproverGroups is on,
// because a custom group's managers choose its members. Returns an error
// when no usable group can be found; it never returns (nil, nil).
func (p *Plugin) resolveApproverGroup(groupName string) (*model.Group, error) {
	name := normalizeApproverGroupName(groupName)
	if name == "" {
		return nil, errors.New("no approver group is configured")
	}

	group, customBlocked, err := p.lookupApproverGroup(name)
	if err != nil {
		return nil, err
	}
	if group != nil {
		return group, nil
	}

	if customBlocked {
		p.API.LogWarn("two-step channel access: the approver group is a custom group; turn on Allow custom approver groups to use it, or name an LDAP or plugin-synced group",
			"group", name)
	} else {
		p.API.LogWarn("two-step channel access: could not resolve approver group", "group", name)
	}
	return nil, errors.Errorf("approver group %q not found", name)
}

// ensureApproverSecurityGroup creates the custom security-approver group when
// two-step runs in user-group mode with custom groups allowed and the
// configured pool cannot be resolved. It is idempotent: a resolvable group is
// left untouched, and only custom groups are created (LDAP and plugin-synced
// groups are managed outside the plugin). Failures are logged, never fatal.
func (p *Plugin) ensureApproverSecurityGroup() {
	cfg := p.getConfiguration()
	if cfg.twoStepMode() != twoStepModeUserGroup || !cfg.AllowCustomApproverGroups {
		return
	}
	name := cfg.approverGroupName(stepSecurity)
	if name == "" {
		return
	}

	group, _, err := p.lookupApproverGroup(name)
	if err != nil {
		// Can't confirm the pool (e.g. LDAP listing failed); don't risk a
		// duplicate. Recovery needs a plugin/server restart or a two-step
		// pool settings change that re-runs ensure.
		p.API.LogDebug("two-step channel access: skipped security group auto-create; lookup failed",
			"group", name, "error", err.Error())
		return
	}
	if group != nil {
		return
	}

	slug := slugifyGroupName(name)
	if slug == "" {
		p.API.LogWarn("two-step channel access: cannot derive a group name to auto-create the security approver pool",
			"group", name)
		return
	}

	created, appErr := p.API.CreateGroup(&model.Group{
		Name:           &slug,
		DisplayName:    name,
		Source:         model.GroupSourceCustom,
		AllowReference: true,
	})
	if appErr != nil {
		// A concurrent create (another node, a racing save) is benign when the
		// pool now resolves.
		if again, _, lookupErr := p.lookupApproverGroup(name); lookupErr == nil && again != nil {
			return
		}
		p.API.LogWarn("two-step channel access: failed to auto-create security approver group",
			"group", name, "error", appErr.Error())
		return
	}
	p.API.LogInfo("two-step channel access: created custom security approver group for the two-step pool",
		"display_name", created.DisplayName, "name", slug, "id", created.Id)
}

// slugifyGroupName turns an admin-entered pool name into a group Name that
// satisfies the server's [a-z0-9._-] rule: lowercased, spaces and runs of
// dashes collapsed to one dash, invalid characters dropped, capped to the
// group name length limit. Returns "" when nothing usable remains.
func slugifyGroupName(name string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_':
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == ' ':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if len(slug) > model.GroupNameMaxLength {
		slug = strings.TrimRight(slug[:model.GroupNameMaxLength], "-")
	}
	return slug
}

func (p *Plugin) listApproverGroupMemberIDs(groupName string) []string {
	group, err := p.resolveApproverGroup(groupName)
	if err != nil {
		return nil
	}
	// Group exists — trust GetGroupMemberUsers even when empty.
	return p.listGroupMemberIDsByGroupID(group.Id, groupName)
}

func (p *Plugin) listGroupMemberIDsByGroupID(groupID, label string) []string {
	const perPage = 100
	var ids []string
	for page := 0; ; page++ {
		users, listErr := p.API.GetGroupMemberUsers(groupID, page, perPage)
		if listErr != nil {
			p.API.LogWarn("two-step channel access: GetGroupMemberUsers failed",
				"group", label, "error", listErr.Error())
			return ids
		}
		for _, u := range users {
			if u == nil {
				continue
			}
			ids = append(ids, u.Id)
			if len(ids) >= securityPoolMaxMembers {
				p.warnSecurityPoolCapOnce("group:"+label, len(ids))
				return ids[:securityPoolMaxMembers]
			}
		}
		if len(users) < perPage {
			p.warnSecurityPoolCapOnce("group:"+label, len(ids))
			return ids
		}
	}
}

func (p *Plugin) listApproverAttributeUserIDs(attrName string) []string {
	attrName = strings.TrimSpace(attrName)
	if attrName == "" {
		return nil
	}
	field, err := p.loadApproverAttributeField(attrName)
	if err != nil || field == nil {
		if err != nil {
			p.API.LogWarn("two-step channel access: load attribute field failed",
				"attr", attrName, "error", err.Error())
		}
		return nil
	}
	groupID := field.GroupID
	if groupID == "" {
		group, gErr := p.API.GetPropertyGroup(model.AccessControlPropertyGroupName)
		if gErr != nil || group == nil {
			return nil
		}
		groupID = group.ID
	}

	const perPage = 100
	var ids []string
	var cursor model.PropertyValueSearchCursor
	for {
		values, searchErr := p.API.SearchPropertyValues(groupID, model.PropertyValueSearchOpts{
			GroupID:    groupID,
			TargetType: model.PropertyValueTargetTypeUser,
			FieldID:    field.ID,
			Cursor:     cursor,
			PerPage:    perPage,
		})
		if searchErr != nil {
			p.API.LogWarn("two-step channel access: SearchPropertyValues failed",
				"attr", attrName, "error", searchErr.Error())
			return ids
		}
		for _, v := range values {
			if v == nil || v.TargetID == "" {
				continue
			}
			if attributeValueIsSet(v.Value, field) {
				ids = append(ids, v.TargetID)
				if len(ids) >= securityPoolMaxMembers {
					p.warnSecurityPoolCapOnce("attr:"+attrName, len(ids))
					return ids[:securityPoolMaxMembers]
				}
			}
			cursor = model.PropertyValueSearchCursor{
				PropertyValueID: v.ID,
				CreateAt:        v.CreateAt,
			}
		}
		if len(values) < perPage {
			p.warnSecurityPoolCapOnce("attr:"+attrName, len(ids))
			return ids
		}
	}
}
