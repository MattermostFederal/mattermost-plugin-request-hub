package main

import (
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
