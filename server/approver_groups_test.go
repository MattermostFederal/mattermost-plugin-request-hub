package main

import (
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestResolveApproverGroup_BlankNameIsAnError(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)

	_, err := p.resolveApproverGroup(" @ ")

	require.Error(t, err)
	api.AssertNotCalled(t, "GetGroupByName", mock.Anything)
}

func TestResolveApproverGroup_FoundBySearch(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	name := "sec"
	synced := &model.Group{Id: "g-plugin", Name: &name, Source: model.GroupSource("plugin_okta")}
	api.On("GetGroupByName", "sec").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{nil, synced}, nil)

	group, err := p.resolveApproverGroup("@sec")

	require.NoError(t, err)
	require.Equal(t, "g-plugin", group.Id)
	api.AssertNotCalled(t, "GetGroupsBySource", mock.Anything)
}

func TestResolveApproverGroup_DisplayNameMatches(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	other := "something-else"
	ldap := &model.Group{Id: "g-ldap", Name: &other, DisplayName: "Security Reviewers", Source: model.GroupSourceLdap}
	api.On("GetGroupByName", "security reviewers").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{ldap}, nil)

	group, err := p.resolveApproverGroup("security reviewers")

	require.NoError(t, err)
	require.Equal(t, "g-ldap", group.Id)
}

func TestResolveApproverGroup_CustomMatchesNameOnlyNotDisplayName(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowCustomApproverGroups: true})

	other := "custom-sec"
	custom := &model.Group{Id: "g-custom", Name: &other, DisplayName: "Security Reviewers", Source: model.GroupSourceCustom}
	api.On("GetGroupByName", "security reviewers").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{custom}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{}, nil)

	_, err := p.resolveApproverGroup("security reviewers")

	require.Error(t, err)
	require.Contains(t, err.Error(), "not found")
}

func TestResolveApproverGroup_PrefersLDAPOverCustomDisplayLookalike(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowCustomApproverGroups: true})

	customName := "other-custom"
	ldapName := "security-approvers"
	custom := &model.Group{Id: "g-custom", Name: &customName, DisplayName: "security-approvers", Source: model.GroupSourceCustom}
	ldap := &model.Group{Id: "g-ldap", Name: &ldapName, DisplayName: "Security Approvers", Source: model.GroupSourceLdap}
	api.On("GetGroupByName", "security-approvers").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{custom, ldap}, nil)

	group, err := p.resolveApproverGroup("security-approvers")

	require.NoError(t, err)
	require.Equal(t, "g-ldap", group.Id)
}

func TestResolveApproverGroup_DeletedGroupIsSkipped(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	name := "sec"
	deleted := &model.Group{Id: "g-old", Name: &name, Source: model.GroupSourceLdap, DeleteAt: 9}
	api.On("GetGroupByName", "sec").Return(deleted, nil)
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{deleted}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{deleted}, nil)

	_, err := p.resolveApproverGroup("sec")

	require.Error(t, err)
	api.AssertCalled(t, "LogWarn", "two-step channel access: could not resolve approver group", "group", "sec")
}

func TestResolveApproverGroup_LDAPListFailureIsAnError(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	api.On("GetGroupByName", "sec").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return(nil, testAppErr("ldap down"))

	_, err := p.resolveApproverGroup("sec")

	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to list LDAP groups")
}

func TestResolveApproverGroup_GetGroupsFailureIsAnError(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	api.On("GetGroupByName", "sec").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return(nil, testAppErr("search failed"))
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{}, nil)

	_, err := p.resolveApproverGroup("sec")

	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to search groups")
}

func TestUserInApproverGroup_BlankInputsAreNotMembers(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)

	in, err := p.userInApproverGroup("", "sec")
	require.NoError(t, err)
	require.False(t, in)

	in, err = p.userInApproverGroup("u1", "  ")
	require.NoError(t, err)
	require.False(t, in)

	api.AssertNotCalled(t, "GetGroupByName", mock.Anything)
}

func TestUserInApproverGroup_GroupListFailureIsAnError(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	stubSyncedGroup(api, "sec", "g-sec")
	api.On("GetGroupsForUser", "u1").Return(nil, testAppErr("db down"))

	in, err := p.userInApproverGroup("u1", "sec")

	require.Error(t, err)
	require.False(t, in)
}

func TestUserInApproverGroup_MatchesByIDOnly(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	stubSyncedGroup(api, "sec", "g-sec")
	// A different group that shares the name is not the configured group.
	sameName := "sec"
	api.On("GetGroupsForUser", "u1").Return([]*model.Group{nil, {Id: "g-custom", Name: &sameName}}, nil)

	in, err := p.userInApproverGroup("u1", "sec")

	require.NoError(t, err)
	require.False(t, in)
}

func TestUserInApproverGroup_MissingGroupIsAnError(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	api.On("GetGroupByName", "sec").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{}, nil)

	in, err := p.userInApproverGroup("u1", "sec")

	require.Error(t, err)
	require.False(t, in)
	api.AssertNotCalled(t, "GetGroupsForUser", mock.Anything)
}

func TestLinkTwoStepGroupsToChannel_SkipsUnresolvedGroup(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{TwoStepApproverMode: twoStepModeUserGroup, SecurityApproverGroup: "sec"})
	api.On("GetGroupByName", "sec").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{}, nil)

	p.linkTwoStepGroupsToChannel(pluginChannel("bot-ch", "mattermost-bot-requests"))

	api.AssertNotCalled(t, "UpsertGroupSyncable", mock.Anything)
	api.AssertNotCalled(t, "CreateDefaultSyncableMemberships", mock.Anything)
}

func TestResolveApproverGroup_SearchHitWithOtherNameIsSkipped(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)

	similar := "sec-team"
	exact := "sec"
	api.On("GetGroupByName", "sec").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).
		Return([]*model.Group{{Id: "g-similar", Name: &similar, DisplayName: "Sec Team", Source: model.GroupSourceLdap}}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).
		Return([]*model.Group{{Id: "g-sec", Name: &exact, Source: model.GroupSourceLdap}}, nil)

	group, err := p.resolveApproverGroup("sec")

	require.NoError(t, err)
	require.Equal(t, "g-sec", group.Id)
}

func TestEnsureApproverSecurityGroup_CreatesWhenMissing(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		TwoStepApproverMode:       twoStepModeUserGroup,
		AllowCustomApproverGroups: true,
		SecurityApproverGroup:     "Security Approvers",
	})
	api.On("GetGroupByName", "Security Approvers").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{}, nil)
	api.On("CreateGroup", mock.MatchedBy(func(g *model.Group) bool {
		return g != nil && g.Name != nil && *g.Name == "security-approvers" &&
			g.DisplayName == "Security Approvers" &&
			g.Source == model.GroupSourceCustom && g.AllowReference
	})).Return(&model.Group{Id: "g-new", DisplayName: "Security Approvers"}, nil).Once()

	p.ensureApproverSecurityGroup()

	api.AssertExpectations(t)
}

func TestEnsureApproverSecurityGroup_SkipsWhenResolvable(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		TwoStepApproverMode:       twoStepModeUserGroup,
		AllowCustomApproverGroups: true,
		SecurityApproverGroup:     "security-approvers",
	})
	name := "security-approvers"
	existing := &model.Group{Id: "g-existing", Name: &name, Source: model.GroupSourceCustom}
	api.On("GetGroupByName", "security-approvers").Return(existing, nil)

	p.ensureApproverSecurityGroup()

	api.AssertNotCalled(t, "CreateGroup", mock.Anything)
}

func TestEnsureApproverSecurityGroup_SkipsWhenNotUserGroupMode(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		TwoStepApproverMode:       twoStepModeAttribute,
		AllowCustomApproverGroups: true,
		SecurityApproverGroup:     "security-approvers",
	})

	p.ensureApproverSecurityGroup()

	api.AssertNotCalled(t, "GetGroupByName", mock.Anything)
	api.AssertNotCalled(t, "CreateGroup", mock.Anything)
}

func TestEnsureApproverSecurityGroup_SkipsWhenCustomDisallowed(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		TwoStepApproverMode:       twoStepModeUserGroup,
		AllowCustomApproverGroups: false,
		SecurityApproverGroup:     "security-approvers",
	})

	p.ensureApproverSecurityGroup()

	api.AssertNotCalled(t, "GetGroupByName", mock.Anything)
	api.AssertNotCalled(t, "CreateGroup", mock.Anything)
}

func TestEnsureApproverSecurityGroup_SkipsOnLookupError(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		TwoStepApproverMode:       twoStepModeUserGroup,
		AllowCustomApproverGroups: true,
		SecurityApproverGroup:     "security-approvers",
	})
	api.On("GetGroupByName", "security-approvers").Return(nil, testAppErr("not found"))
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return(nil, testAppErr("search failed"))
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{}, nil)

	p.ensureApproverSecurityGroup()

	api.AssertNotCalled(t, "CreateGroup", mock.Anything)
}

func TestEnsureApproverSecurityGroup_CreateFailureQuietWhenNowResolvable(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	defer api.AssertExpectations(t)
	p.setConfiguration(&configuration{
		TwoStepApproverMode:       twoStepModeUserGroup,
		AllowCustomApproverGroups: true,
		SecurityApproverGroup:     "security-approvers",
	})
	name := "security-approvers"
	existing := &model.Group{Id: "g-race", Name: &name, Source: model.GroupSourceCustom}

	// First pass: missing. After CreateGroup fails, re-lookup finds the
	// concurrent create and stays quiet (no LogWarn).
	api.On("GetGroupByName", "security-approvers").Return(nil, testAppErr("not found")).Once()
	api.On("GetGroups", 0, 100, mock.Anything, mock.Anything).Return([]*model.Group{}, nil)
	api.On("GetGroupsBySource", model.GroupSourceLdap).Return([]*model.Group{}, nil)
	api.On("CreateGroup", mock.Anything).Return(nil, testAppErr("already exists")).Once()
	api.On("GetGroupByName", "security-approvers").Return(existing, nil).Once()

	p.ensureApproverSecurityGroup()

	api.AssertNotCalled(t, "LogWarn", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestSlugifyGroupName(t *testing.T) {
	cases := map[string]string{
		"security-approvers": "security-approvers",
		"Security Approvers": "security-approvers",
		"  @Sec Team!!  ":    "sec-team",
		"a--b__c.d":          "a-b__c.d",
		"----":               "",
		"!!!":                "",
		"":                   "",
	}
	for in, want := range cases {
		require.Equalf(t, want, slugifyGroupName(in), "slugifyGroupName(%q)", in)
	}

	long := strings.Repeat("a", model.GroupNameMaxLength+10)
	require.Len(t, slugifyGroupName(long), model.GroupNameMaxLength)
}
