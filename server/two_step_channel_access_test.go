package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// stubTwoStepSeedChannels returns bot/webhook/audit channel fixtures and
// registers GetChannelByName for each under team tid.
func stubTwoStepSeedChannels(api *plugintest.API, teamID, creator string) (bot, webhook, audit *model.Channel) {
	bot = &model.Channel{Type: model.ChannelTypePrivate, CreatorId: creator, Id: "bot-ch", TeamId: teamID, Name: "mattermost-bot-requests"}
	webhook = &model.Channel{Type: model.ChannelTypePrivate, CreatorId: creator, Id: "wh-ch", TeamId: teamID, Name: "mattermost-webhook-requests"}
	audit = &model.Channel{Type: model.ChannelTypePrivate, CreatorId: creator, Id: "audit-ch", TeamId: teamID, Name: "mattermost-audit-requests"}
	api.On("GetChannelByName", teamID, "mattermost-bot-requests", true).Return(bot, nil)
	api.On("GetChannelByName", teamID, "mattermost-webhook-requests", true).Return(webhook, nil)
	api.On("GetChannelByName", teamID, "mattermost-audit-requests", true).Return(audit, nil)
	return bot, webhook, audit
}

// stubTwoStepSeedAdds stubs GetUser + ensureTwoStepSeededMember ledger writes
// for addUserToTwoStepApprovalChannels / sync paths.
func stubTwoStepSeedAdds(api *plugintest.API, userIDs ...string) {
	stubNoOpenRequests(api)
	notFound := model.NewAppError("test", "not_found", nil, "", http.StatusNotFound)
	for _, id := range userIDs {
		api.On("GetUser", id).Return(&model.User{Id: id}, nil).Maybe()
		api.On("GetChannelMember", mock.Anything, id).Return(nil, notFound).Maybe()
	}
	api.On("KVGet", mock.MatchedBy(func(key string) bool {
		return strings.HasPrefix(key, kvTAVisibilitySeededPrefix)
	})).Return(nil, nil).Maybe()
	api.On("KVCompareAndSet", mock.MatchedBy(func(key string) bool {
		return strings.HasPrefix(key, kvTAVisibilitySeededPrefix)
	}), mock.Anything, mock.Anything).Return(true, nil).Maybe()
}

func TestAddUserToTwoStepApprovalChannels_AddsTeamAndChannelMembers(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})

	team := &model.Team{Id: "tid", Name: "appteam"}
	api.On("GetTeamByName", "appteam").Return(team, nil)
	stubApprovalTeamRecord(api)
	botCh, _, _ := stubTwoStepSeedChannels(api, "tid", "bot-user-id")
	stubTwoStepSeedAdds(api, "groot")
	api.On("CreateTeamMember", "tid", "groot").Return(&model.TeamMember{}, nil).Times(3)
	api.On("AddChannelMember", "bot-ch", "groot").Return(&model.ChannelMember{}, nil).Once()
	api.On("AddChannelMember", "wh-ch", "groot").Return(&model.ChannelMember{}, nil).Once()
	api.On("AddChannelMember", "audit-ch", "groot").Return(&model.ChannelMember{}, nil).Once()
	// Sidebar category helpers may call GetChannel / GetUsers / etc.
	api.On("GetChannel", mock.Anything).Return(botCh, nil).Maybe()
	api.On("GetChannelSidebarCategories", mock.Anything, mock.Anything).Return(nil, testAppErr("none")).Maybe()
	api.On("CreateChannelSidebarCategory", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()

	p.addUserToTwoStepApprovalChannels("groot")

	api.AssertCalled(t, "AddChannelMember", "bot-ch", "groot")
	api.AssertCalled(t, "AddChannelMember", "wh-ch", "groot")
	api.AssertCalled(t, "AddChannelMember", "audit-ch", "groot")
}

func TestSyncTwoStepApproverChannels_SeedsSecurityGroupMembers(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})

	secName := "security-approvers"
	team := &model.Team{Id: "tid", Name: "appteam"}
	secGroup := &model.Group{Id: "g-sec", Name: &secName, Source: model.GroupSourceLdap, DeleteAt: 0}

	api.On("GetTeamByName", "appteam").Return(team, nil)
	stubApprovalTeamRecord(api)
	botCh, _, _ := stubTwoStepSeedChannels(api, "tid", "bot-user-id")
	api.On("GetGroupByName", "security-approvers").Return(secGroup, nil)
	api.On("GetGroupByName", "system-approvers").Return(nil, testAppErr("missing")).Maybe()
	api.On("GetGroups", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Group{}, nil).Maybe()
	api.On("GetGroupsBySource", mock.Anything).Return([]*model.Group{}, nil).Maybe()
	// The synced group is linked to the approval team and channels.
	api.On("UpsertGroupSyncable", mock.Anything).Return(&model.GroupSyncable{}, nil).Maybe()
	api.On("CreateDefaultSyncableMemberships", mock.Anything).Return(nil).Maybe()
	api.On("GetGroupMemberUsers", "g-sec", 0, 100).Return([]*model.User{{Id: "groot"}, {Id: "dual"}}, nil)
	// system-approvers missing → user-scan fallback
	api.On("GetUsers", mock.Anything).Return([]*model.User{}, nil).Maybe()
	stubTwoStepSeedAdds(api, "groot", "dual")
	api.On("CreateTeamMember", "tid", mock.Anything).Return(&model.TeamMember{}, nil).Maybe()
	api.On("AddChannelMember", mock.Anything, mock.Anything).Return(&model.ChannelMember{}, nil).Maybe()
	api.On("GetChannel", mock.Anything).Return(botCh, nil).Maybe()
	api.On("GetChannelSidebarCategories", mock.Anything, mock.Anything).Return(nil, testAppErr("none")).Maybe()
	api.On("CreateChannelSidebarCategory", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	api.On("GetChannelMembers", mock.Anything, mock.Anything, mock.Anything).Return(model.ChannelMembers{}, nil).Maybe()

	p.syncTwoStepApproverChannels()

	api.AssertCalled(t, "AddChannelMember", "bot-ch", "groot")
	api.AssertCalled(t, "AddChannelMember", "bot-ch", "dual")
	api.AssertCalled(t, "AddChannelMember", "audit-ch", "groot")
	api.AssertCalled(t, "AddChannelMember", "audit-ch", "dual")
}

func TestListApproverGroupMemberIDs_IgnoresCustomGroups(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	secName := "security-approvers"
	custom := &model.Group{Id: "g-custom", Name: &secName, Source: model.GroupSourceCustom}
	api.On("GetGroupByName", "security-approvers").Return(custom, nil)
	api.On("GetGroups", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Group{custom}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{}, nil)

	require.Empty(t, p.listApproverGroupMemberIDs("@security-approvers"))
	api.AssertNotCalled(t, "GetGroupMemberUsers", mock.Anything, mock.Anything, mock.Anything)
}

func TestListApproverGroupMemberIDs_UsesCustomGroupsWhenAllowed(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowCustomApproverGroups: true})

	secName := "security-approvers"
	custom := &model.Group{Id: "g-custom", Name: &secName, Source: model.GroupSourceCustom}
	api.On("GetGroupByName", "security-approvers").Return(custom, nil)
	api.On("GetGroupMemberUsers", "g-custom", 0, 100).Return([]*model.User{{Id: "u1"}}, nil)

	require.Equal(t, []string{"u1"}, p.listApproverGroupMemberIDs("@security-approvers"))
}

func TestResolveApproverGroup_UsesCustomGroupsWhenAllowed(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowCustomApproverGroups: true})

	secName := "security-approvers"
	custom := &model.Group{Id: "g-custom", Name: &secName, Source: model.GroupSourceCustom}
	api.On("GetGroupByName", "security-approvers").Return(custom, nil)

	group, err := p.resolveApproverGroup("@security-approvers")
	require.NoError(t, err)
	require.Equal(t, "g-custom", group.Id)
}

func TestTwoStepPoolFingerprint_ChangesWithSecurityGroup(t *testing.T) {
	a := &configuration{TwoStepApproverMode: twoStepModeUserGroup, SecurityApproverGroup: "a"}
	b := &configuration{TwoStepApproverMode: twoStepModeUserGroup, SecurityApproverGroup: "b"}
	require.NotEqual(t, twoStepPoolFingerprint(a), twoStepPoolFingerprint(b))
}

func TestTwoStepPoolFingerprint_ChangesWithCustomGroupSetting(t *testing.T) {
	off := &configuration{TwoStepApproverMode: twoStepModeUserGroup, SecurityApproverGroup: "s"}
	on := &configuration{TwoStepApproverMode: twoStepModeUserGroup, SecurityApproverGroup: "s", AllowCustomApproverGroups: true}
	require.NotEqual(t, twoStepPoolFingerprint(off), twoStepPoolFingerprint(on))
}

func TestReconcileTwoStepApproverChannels_UsesGroupMembersOnly(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.botUserID = "bot"
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})

	secName := "security-approvers"
	team := &model.Team{Id: "tid", Name: "appteam"}
	secGroup := &model.Group{Id: "g-sec", Name: &secName, Source: model.GroupSourceLdap, DeleteAt: 0}

	api.On("GetTeamByName", "appteam").Return(team, nil)
	stubApprovalTeamRecord(api)
	botCh, _, _ := stubTwoStepSeedChannels(api, "tid", "bot")
	api.On("GetGroupByName", "security-approvers").Return(secGroup, nil)
	api.On("GetGroupByName", "system-approvers").Return(nil, testAppErr("missing")).Maybe()
	api.On("GetGroups", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]*model.Group{}, nil).Maybe()
	api.On("GetGroupsBySource", mock.Anything).Return([]*model.Group{}, nil).Maybe()
	api.On("GetGroupMemberUsers", "g-sec", 0, 100).Return([]*model.User{{Id: "readded"}}, nil)
	stubTwoStepSeedAdds(api, "readded")
	// Must not fall back to GetUsers on the light path.
	api.On("CreateTeamMember", "tid", "readded").Return(&model.TeamMember{}, nil).Maybe()
	api.On("AddChannelMember", "bot-ch", "readded").Return(&model.ChannelMember{}, nil).Once()
	api.On("AddChannelMember", "wh-ch", "readded").Return(&model.ChannelMember{}, nil).Once()
	api.On("AddChannelMember", "audit-ch", "readded").Return(&model.ChannelMember{}, nil).Once()
	api.On("GetChannel", mock.Anything).Return(botCh, nil).Maybe()
	api.On("GetChannelSidebarCategories", mock.Anything, mock.Anything).Return(nil, testAppErr("none")).Maybe()
	api.On("CreateChannelSidebarCategory", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	api.On("GetTeamMember", "tid", "readded").Return(&model.TeamMember{UserId: "readded", Roles: model.TeamUserRoleId}, nil).Maybe()
	api.On("GetGroupsForUser", "readded").Return([]*model.Group{{Id: "g-sec", Name: &secName}}, nil).Maybe()
	// Eviction walks bot/webhook members; empty ledger skips audit.
	api.On("KVGet", taVisibilitySeededKey("audit-ch")).Return(nil, nil).Maybe()
	api.On("GetChannelMembers", "bot-ch", 0, 100).Return(model.ChannelMembers{}, nil).Maybe()
	api.On("GetChannelMembers", "wh-ch", 0, 100).Return(model.ChannelMembers{}, nil).Maybe()

	p.reconcileTwoStepApproverChannels()

	api.AssertCalled(t, "AddChannelMember", "bot-ch", "readded")
	api.AssertCalled(t, "AddChannelMember", "wh-ch", "readded")
	api.AssertCalled(t, "AddChannelMember", "audit-ch", "readded")
	api.AssertNotCalled(t, "GetUsers", mock.Anything)
	api.AssertNotCalled(t, "DeleteChannelMember", mock.Anything, mock.Anything)
}

func TestEvictStaleTwoStepApproverChannelMembers_RemovesDemotedKeepsAdmins(t *testing.T) {
	api := &plugintest.API{}
	// Ledger stubs must land before stubLogs: stubLogs registers a catch-all
	// ta_vis_seeded KVGet that returns nil, and testify takes the first match.
	// Bot/webhook use a full member walk; audit is ledger-only.
	auditSeed := []byte(`["demoted"]`)
	api.On("KVGet", taVisibilitySeededKey("bot-ch")).Return(nil, nil).Maybe()
	api.On("KVGet", taVisibilitySeededKey("wh-ch")).Return(nil, nil).Maybe()
	api.On("KVGet", taVisibilitySeededKey("audit-ch")).Return(auditSeed, nil)
	api.On("KVCompareAndSet", taVisibilitySeededKey("audit-ch"), auditSeed, []byte(`[]`)).Return(true, nil).Maybe()
	api.On("KVCompareAndSet", taVisibilitySeededKey("bot-ch"), mock.Anything, mock.Anything).Return(true, nil).Maybe()

	stubLogs(api)
	p := newTestPlugin(api)
	p.botUserID = "bot"
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})

	secName := "security-approvers"
	team := &model.Team{Id: "tid", Name: "appteam"}

	api.On("GetTeamByName", "appteam").Return(team, nil)
	stubApprovalTeamRecord(api)
	stubSyncedGroup(api, "security-approvers", "g-sec")
	stubSyncedGroup(api, "system-approvers", "g-sys")
	stubTwoStepSeedChannels(api, "tid", "bot")

	api.On("GetChannelMembers", "bot-ch", 0, 100).Return(model.ChannelMembers{
		{UserId: "bot"},
		{UserId: "demoted"},
		{UserId: "hand-added"},
		{UserId: "sysadmin"},
		{UserId: "teamadmin"},
		{UserId: "still-in"},
	}, nil)
	api.On("GetChannelMembers", "wh-ch", 0, 100).Return(model.ChannelMembers{}, nil)
	api.On("GetChannelMembers", "audit-ch", 0, 100).Return(model.ChannelMembers{
		{UserId: "bot"},
		{UserId: "demoted"},
		{UserId: "hand-added"},
	}, nil)

	api.On("GetUser", "demoted").Return(&model.User{Id: "demoted", Username: "demoted"}, nil)
	api.On("GetUser", "hand-added").Return(&model.User{Id: "hand-added", Username: "observer"}, nil)
	api.On("GetUser", "sysadmin").Return(&model.User{Id: "sysadmin", Username: "sys", Roles: model.SystemAdminRoleId}, nil)
	api.On("GetUser", "teamadmin").Return(&model.User{Id: "teamadmin", Username: "tadmin"}, nil)
	api.On("GetUser", "still-in").Return(&model.User{Id: "still-in", Username: "ok"}, nil)

	api.On("GetTeamMember", "tid", "demoted").Return(&model.TeamMember{UserId: "demoted", Roles: model.TeamUserRoleId}, nil)
	api.On("GetTeamMember", "tid", "hand-added").Return(&model.TeamMember{UserId: "hand-added", Roles: model.TeamUserRoleId}, nil)
	api.On("GetTeamMember", "tid", "teamadmin").Return(&model.TeamMember{UserId: "teamadmin", SchemeAdmin: true, Roles: model.TeamAdminRoleId}, nil)
	api.On("GetTeamMember", "tid", "still-in").Return(&model.TeamMember{UserId: "still-in", Roles: model.TeamUserRoleId}, nil).Maybe()
	api.On("GetTeamMember", "tid", "sysadmin").Return(&model.TeamMember{UserId: "sysadmin", Roles: model.TeamUserRoleId}, nil).Maybe()

	api.On("GetGroupsForUser", "demoted").Return([]*model.Group{}, nil)
	api.On("GetGroupsForUser", "hand-added").Return([]*model.Group{}, nil)
	api.On("GetGroupsForUser", "still-in").Return([]*model.Group{{Id: "g-sec", Name: &secName}}, nil)
	api.On("GetGroupsForUser", "teamadmin").Return([]*model.Group{}, nil).Maybe()

	api.On("DeleteChannelMember", "bot-ch", "demoted").Return(nil).Once()
	api.On("DeleteChannelMember", "bot-ch", "hand-added").Return(nil).Once()
	api.On("DeleteChannelMember", "audit-ch", "demoted").Return(nil).Once()
	api.On("GetChannelMember", "bot-ch", "demoted").Return(nil, model.NewAppError("test", "not_found", nil, "", http.StatusNotFound)).Maybe()
	api.On("GetChannelMember", "audit-ch", "demoted").Return(nil, model.NewAppError("test", "not_found", nil, "", http.StatusNotFound)).Maybe()

	p.evictStaleTwoStepApproverChannelMembers()

	api.AssertCalled(t, "DeleteChannelMember", "bot-ch", "demoted")
	api.AssertCalled(t, "DeleteChannelMember", "bot-ch", "hand-added")
	api.AssertCalled(t, "DeleteChannelMember", "audit-ch", "demoted")
	api.AssertNotCalled(t, "DeleteChannelMember", "audit-ch", "hand-added")
	api.AssertNotCalled(t, "DeleteChannelMember", "bot-ch", "sysadmin")
	api.AssertNotCalled(t, "DeleteChannelMember", "bot-ch", "teamadmin")
	api.AssertNotCalled(t, "DeleteChannelMember", "bot-ch", "still-in")
	api.AssertNotCalled(t, "DeleteChannelMember", "bot-ch", "bot")
}

func TestReconcileTwoStepAccessForUser_LeavesUnseededAuditObserver(t *testing.T) {
	api := &plugintest.API{}
	api.On("KVGet", taVisibilitySeededKey("bot-ch")).Return(nil, nil)
	api.On("KVGet", taVisibilitySeededKey("wh-ch")).Return(nil, nil)
	api.On("KVGet", taVisibilitySeededKey("audit-ch")).Return(nil, nil)
	api.On("DeleteChannelMember", "bot-ch", "observer").Return(nil).Once()
	api.On("DeleteChannelMember", "wh-ch", "observer").Return(nil).Once()

	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})
	team := &model.Team{Id: "tid", Name: "appteam"}
	api.On("GetTeamByName", "appteam").Return(team, nil)
	stubApprovalTeamRecord(api)
	stubSyncedGroup(api, "security-approvers", "g-sec")
	stubSyncedGroup(api, "system-approvers", "g-sys")
	stubTwoStepSeedChannels(api, "tid", "bot-user-id")
	api.On("GetTeamMember", "tid", "observer").Return(&model.TeamMember{UserId: "observer", Roles: model.TeamUserRoleId}, nil)
	api.On("GetGroupsForUser", "observer").Return([]*model.Group{}, nil)

	p.reconcileTwoStepAccessForUser(&model.User{Id: "observer", Username: "observer"})

	api.AssertCalled(t, "DeleteChannelMember", "bot-ch", "observer")
	api.AssertCalled(t, "DeleteChannelMember", "wh-ch", "observer")
	api.AssertNotCalled(t, "DeleteChannelMember", "audit-ch", "observer")
}

func TestReconcileTwoStepAccessForUser_EvictsWhenDemoted(t *testing.T) {
	api := &plugintest.API{}
	// Before stubLogs so these beat the catch-all empty-ledger KVGet.
	notFound := model.NewAppError("test", "not_found", nil, "", http.StatusNotFound)
	for _, ch := range []string{"bot-ch", "wh-ch", "audit-ch"} {
		api.On("KVGet", taVisibilitySeededKey(ch)).Return([]byte(`["demoted"]`), nil)
		api.On("KVCompareAndSet", taVisibilitySeededKey(ch), []byte(`["demoted"]`), []byte(`[]`)).Return(true, nil)
		api.On("DeleteChannelMember", ch, "demoted").Return(nil).Once()
		api.On("GetChannelMember", ch, "demoted").Return(nil, notFound).Maybe()
		api.On("GetUser", "demoted").Return(&model.User{Id: "demoted", Username: "demoted"}, nil).Maybe()
	}

	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})

	team := &model.Team{Id: "tid", Name: "appteam"}

	api.On("GetTeamByName", "appteam").Return(team, nil)
	stubApprovalTeamRecord(api)
	stubSyncedGroup(api, "security-approvers", "g-sec")
	stubSyncedGroup(api, "system-approvers", "g-sys")
	stubTwoStepSeedChannels(api, "tid", "bot-user-id")
	api.On("GetTeamMember", "tid", "demoted").Return(&model.TeamMember{UserId: "demoted", Roles: model.TeamUserRoleId}, nil)
	api.On("GetGroupsForUser", "demoted").Return([]*model.Group{}, nil)

	p.reconcileTwoStepAccessForUser(&model.User{Id: "demoted", Username: "demoted"})

	api.AssertCalled(t, "DeleteChannelMember", "bot-ch", "demoted")
	api.AssertCalled(t, "DeleteChannelMember", "wh-ch", "demoted")
	api.AssertCalled(t, "DeleteChannelMember", "audit-ch", "demoted")
}

func TestReconcileTwoStepAccessForUser_SkipsGuests(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})

	p.reconcileTwoStepAccessForUser(&model.User{Id: "guest1", Username: "guest1", Roles: model.SystemGuestRoleId})

	api.AssertNotCalled(t, "AddChannelMember", mock.Anything, mock.Anything)
	api.AssertNotCalled(t, "DeleteChannelMember", mock.Anything, mock.Anything)
	api.AssertNotCalled(t, "GetTeamByName", mock.Anything)
}

func TestEnsureTwoStepSeededMember_ClaimsExistingMembership(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	api.On("GetChannelMember", "bot-ch", "pool").Return(&model.ChannelMember{UserId: "pool"}, nil)
	api.On("KVGet", taVisibilitySeededKey("bot-ch")).Return(nil, nil)
	api.On("KVCompareAndSet", taVisibilitySeededKey("bot-ch"), []byte(nil), []byte(`["pool"]`)).Return(true, nil)

	require.True(t, p.ensureTwoStepSeededMember("bot-ch", "pool"))
	api.AssertNotCalled(t, "AddChannelMember", mock.Anything, mock.Anything)
}

func TestReconcileTwoStepAccessForUser_TeamAdminAloneIsNotSeeded(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})
	team := &model.Team{Id: "tid", Name: "appteam"}
	api.On("GetTeamByName", "appteam").Return(team, nil)
	stubApprovalTeamRecord(api)
	stubSyncedGroup(api, "security-approvers", "g-sec")
	stubTwoStepSeedChannels(api, "tid", "bot-user-id")
	api.On("GetTeamMember", "tid", "ta1").Return(&model.TeamMember{UserId: "ta1", SchemeAdmin: true, Roles: model.TeamAdminRoleId}, nil)
	api.On("GetGroupsForUser", "ta1").Return([]*model.Group{}, nil).Maybe()
	api.On("KVGet", mock.MatchedBy(func(key string) bool {
		return strings.HasPrefix(key, kvTAVisibilitySeededPrefix)
	})).Return(nil, nil).Maybe()

	p.reconcileTwoStepAccessForUser(&model.User{Id: "ta1", Username: "ta1"})

	api.AssertNotCalled(t, "AddChannelMember", mock.Anything, mock.Anything)
}

func TestEnsureTwoStepApproverChannelAccess_SecurityGroupMember(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		ApprovalTeam:          "appteam",
		TwoStepApproverMode:   twoStepModeUserGroup,
		SecurityApproverGroup: "security-approvers",
	})

	secName := "security-approvers"
	team := &model.Team{Id: "tid", Name: "appteam"}

	api.On("GetGroupsForUser", "groot").Return([]*model.Group{{Id: "g-sec", Name: &secName}}, nil)
	api.On("GetTeamMember", "tid", "groot").Return(&model.TeamMember{UserId: "groot", Roles: model.TeamUserRoleId}, nil).Maybe()
	api.On("GetTeamByName", "appteam").Return(team, nil)
	stubApprovalTeamRecord(api)
	stubSyncedGroup(api, "security-approvers", "g-sec")
	stubSyncedGroup(api, "system-approvers", "g-sys")
	botCh, _, _ := stubTwoStepSeedChannels(api, "tid", "bot-user-id")
	stubTwoStepSeedAdds(api, "groot")
	api.On("CreateTeamMember", "tid", "groot").Return(&model.TeamMember{}, nil).Maybe()
	api.On("AddChannelMember", "bot-ch", "groot").Return(&model.ChannelMember{}, nil).Once()
	api.On("AddChannelMember", "wh-ch", "groot").Return(&model.ChannelMember{}, nil).Once()
	api.On("AddChannelMember", "audit-ch", "groot").Return(&model.ChannelMember{}, nil).Once()
	api.On("GetChannel", mock.Anything).Return(botCh, nil).Maybe()
	api.On("GetChannelSidebarCategories", mock.Anything, mock.Anything).Return(nil, testAppErr("none")).Maybe()
	api.On("CreateChannelSidebarCategory", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()

	p.ensureTwoStepApproverChannelAccess(&model.User{Id: "groot", Username: "groot"})

	api.AssertCalled(t, "AddChannelMember", "bot-ch", "groot")
	api.AssertCalled(t, "AddChannelMember", "wh-ch", "groot")
	api.AssertCalled(t, "AddChannelMember", "audit-ch", "groot")
}

func TestListApproverAttributeUserIDs_AffirmativeOnly(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	field := &model.PropertyField{
		ID: "fld-security_approver", GroupID: "grp", Name: "security_approver",
		Type: model.PropertyFieldTypeText,
		Attrs: model.StringInterface{
			model.CustomProfileAttributesPropertyAttrsManaged: "admin",
		},
	}
	api.On("GetPropertyGroup", model.AccessControlPropertyGroupName).Return(&model.PropertyGroup{ID: "grp"}, nil)
	api.On("GetPropertyFieldByName", "grp", "", "security_approver").Return(field, nil)
	api.On("SearchPropertyValues", "grp", mock.Anything).Return([]*model.PropertyValue{
		{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaa", TargetID: "uyes01aaaaaaaaaaaaaaaaaaaa", Value: json.RawMessage(`"yes"`), CreateAt: 1},
		{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbb", TargetID: "uno02aaaaaaaaaaaaaaaaaaaaa", Value: json.RawMessage(`"no"`), CreateAt: 2},
		{ID: "cccccccccccccccccccccccccc", TargetID: "uemptyaaaaaaaaaaaaaaaaaaaa", Value: json.RawMessage(`""`), CreateAt: 3},
	}, nil)

	ids := p.listApproverAttributeUserIDs("security_approver")
	require.Equal(t, []string{"uyes01aaaaaaaaaaaaaaaaaaaa"}, ids)
}

func TestWarnNoSecurityApprovers_PerMode(t *testing.T) {
	for _, tc := range []struct {
		mode string
		key  string
	}{
		{twoStepModeUserGroup, "group"},
		{twoStepModeAttribute, "attribute"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			api := &plugintest.API{}
			p := newTestPlugin(api)
			p.setConfiguration(&configuration{TwoStepApproverMode: tc.mode})
			api.On("LogWarn", mock.MatchedBy(func(msg string) bool {
				return strings.Contains(msg, "can't get a security approval")
			}), tc.key, mock.Anything).Return().Once()
			p.warnNoSecurityApprovers()
			api.AssertExpectations(t)
		})
	}

	api := &plugintest.API{}
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{TwoStepApproverMode: twoStepModeSystemAdmin})
	p.warnNoSecurityApprovers()
	api.AssertNotCalled(t, "LogWarn", mock.Anything, mock.Anything, mock.Anything)
}

func TestLogRecoveredPanic_LogsAndSurvivesALoggingPanic(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	api.On("LogError", mock.Anything, "task", "t", "panic", "boom").Return().Once()
	require.NotPanics(t, func() {
		defer p.logRecoveredPanic("t")
		panic("boom")
	})
	api.AssertExpectations(t)

	// A mock with no LogError expectation panics when called; that panic is
	// swallowed too.
	quiet := newTestPlugin(&plugintest.API{})
	require.NotPanics(t, func() {
		defer quiet.logRecoveredPanic("t")
		panic("boom")
	})
}
