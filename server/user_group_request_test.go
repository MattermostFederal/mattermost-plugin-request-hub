package main

import (
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestSubmitUserGroupRequest_Disabled(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	p.setConfiguration(&configuration{AllowUserGroupRequests: false})
	_, err := p.submitUserGroupRequest("u_req", userGroupInput{DisplayName: "Reviewers", Name: "reviewers"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "disabled")
}

func TestSubmitUserGroupRequest_Validation(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	p.setConfiguration(&configuration{AllowUserGroupRequests: true})

	cases := []struct {
		name string
		in   userGroupInput
		want string
	}{
		{"missing display name", userGroupInput{Name: "reviewers"}, "display name is required"},
		{"missing handle", userGroupInput{DisplayName: "Reviewers"}, "handle (name) is required"},
		{"bad handle chars", userGroupInput{DisplayName: "Reviewers", Name: "Review Team!"}, "lowercase letters"},
		{"missing members", userGroupInput{DisplayName: "Reviewers", Name: "reviewers"}, "at least one member"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := p.submitUserGroupRequest("u_req", tc.in)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestNormalizeUserGroupName(t *testing.T) {
	cases := []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{"Reviewers", "reviewers", false},
		{"  security-reviewers  ", "security-reviewers", false},
		{"team.ops_1", "team.ops_1", false},
		{"", "", true},
		{"has space", "", true},
		{"emoji😀", "", true},
	}
	for _, tc := range cases {
		got, err := normalizeUserGroupName(tc.raw)
		if tc.wantErr {
			require.Error(t, err, tc.raw)
			continue
		}
		require.NoError(t, err, tc.raw)
		require.Equal(t, tc.want, got)
	}
}

func TestDecideUserGroupRequest_PermissionDenied(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	// TA approvals off, so a non-admin cannot approve.
	p.setConfiguration(&configuration{AllowUserGroupRequests: true, AllowTeamAdminApprovers: false})
	api.On("GetUser", "u_actor").Return(&model.User{Id: "u_actor", Username: "bob", Roles: "system_user"}, nil)

	res := p.decideUserGroupRequest("u_actor", model.NewId(), "post1", true)
	require.Contains(t, res.Reply, "permission")
}

func TestSubmitUserGroupRequest_RejectsSecurityPoolHandle(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	p.setConfiguration(&configuration{
		AllowUserGroupRequests: true,
		SecurityApproverGroup:  defaultSecurityApproverGroup,
	})
	_, err := p.submitUserGroupRequest("u_req", userGroupInput{
		DisplayName: "Security Approvers",
		Name:        defaultSecurityApproverGroup,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "reserved for the security approver pool")
}

func TestReservedSecurityApproverGroupName(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	p.setConfiguration(&configuration{SecurityApproverGroup: "Security Approvers"})
	require.True(t, p.reservedSecurityApproverGroupName("security-approvers"))
	require.True(t, p.reservedSecurityApproverGroupName("Security Approvers"))
	require.False(t, p.reservedSecurityApproverGroupName("ops-reviewers"))
}

func TestCreateUserGroup_AddsMembersIndividually(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)

	groupID := model.NewId()
	api.On("GetGroupByName", "dev-team").Return(nil, testAppErr("not found"))
	api.On("CreateGroup", mock.Anything).Return(&model.Group{Id: groupID, Name: model.NewPointer("dev-team")}, nil)
	api.On("UpsertGroupMembers", groupID, []string{"u1"}).Return([]*model.GroupMember{}, nil)
	api.On("UpsertGroupMembers", groupID, []string{"u2"}).Return([]*model.GroupMember{}, nil)

	group, failed, err := p.createUserGroup(&userGroupRequest{
		Name: "dev-team", DisplayName: "Development Team", MemberIDs: []string{"u1", "u2"},
	})
	require.NoError(t, err)
	require.Equal(t, groupID, group.Id)
	require.Empty(t, failed)
}

func TestUserGroupNameTakenMsg_IgnoresSoftDeletedCustom(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)

	name := "blue-team"
	api.On("GetGroupByName", name).Return(&model.Group{
		Id: "g1", Name: &name, Source: model.GroupSourceCustom, DeleteAt: 9,
	}, nil)

	require.Empty(t, p.userGroupNameTakenMsg(name))
}

func TestUserGroupNameTakenMsg_LiveGroupBlocks(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)

	name := "blue-team"
	api.On("GetGroupByName", name).Return(&model.Group{
		Id: "g1", Name: &name, Source: model.GroupSourceCustom, DeleteAt: 0,
	}, nil)

	require.Contains(t, p.userGroupNameTakenMsg(name), "already exists")
}

func TestCreateUserGroup_FreesSoftDeletedCustomHandle(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)

	name := "blue-team"
	oldID := model.NewId()
	newID := model.NewId()
	tombstone := &model.Group{Id: oldID, Name: &name, Source: model.GroupSourceCustom, DeleteAt: 9, DisplayName: "Old"}

	api.On("GetGroupByName", name).Return(tombstone, nil)
	api.On("UpdateGroup", mock.MatchedBy(func(g *model.Group) bool {
		return g.Id == oldID && g.GetName() == freedUserGroupHandle(oldID) && g.DeleteAt == 9
	})).Return(tombstone, nil)
	api.On("CreateGroup", mock.MatchedBy(func(g *model.Group) bool {
		return g.GetName() == name && g.DisplayName == "Blue Team"
	})).Return(&model.Group{Id: newID, Name: &name, DisplayName: "Blue Team"}, nil)
	api.On("UpsertGroupMembers", newID, []string{"u1"}).Return([]*model.GroupMember{}, nil)

	group, failed, err := p.createUserGroup(&userGroupRequest{
		Name: name, DisplayName: "Blue Team", MemberIDs: []string{"u1"},
	})
	require.NoError(t, err)
	require.Equal(t, newID, group.Id)
	require.Empty(t, failed)
}

func TestFreedUserGroupHandle(t *testing.T) {
	id := model.NewId()
	got := freedUserGroupHandle(id)
	require.True(t, strings.HasPrefix(got, "zdel-"))
	require.LessOrEqual(t, len(got), model.GroupNameMaxLength)
	require.Contains(t, got, strings.ToLower(id)[:8])
}
