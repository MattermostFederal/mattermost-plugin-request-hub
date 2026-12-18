package main

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestSubmitUserGroupManageRequest_Disabled(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	p.setConfiguration(&configuration{AllowUserGroupRequests: false})
	_, err := p.submitUserGroupManageRequest("u_req", userGroupManageInput{GroupID: model.NewId(), Action: userGroupManageActionAdd})
	require.Error(t, err)
	require.Contains(t, err.Error(), "disabled")
}

func TestSubmitUserGroupManageRequest_RejectsSyncedGroup(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowUserGroupRequests: true})

	groupID := model.NewId()
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "reqer"}, nil)
	api.On("GetGroup", groupID).Return(&model.Group{Id: groupID, Source: model.GroupSourceLdap}, nil)

	_, err := p.submitUserGroupManageRequest("u_req", userGroupManageInput{
		GroupID: groupID, Action: userGroupManageActionAdd, NomineeIDs: []string{testNomineeID},
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "custom user groups")
}

func TestSubmitUserGroupManageRequest_RejectsSecurityPool(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{
		AllowUserGroupRequests: true,
		SecurityApproverGroup:  defaultSecurityApproverGroup,
	})

	groupID := model.NewId()
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "reqer"}, nil)
	api.On("GetGroup", groupID).Return(&model.Group{
		Id: groupID, Source: model.GroupSourceCustom, Name: model.NewPointer(defaultSecurityApproverGroup),
	}, nil)

	_, err := p.submitUserGroupManageRequest("u_req", userGroupManageInput{
		GroupID: groupID, Action: userGroupManageActionAdd, NomineeIDs: []string{testNomineeID},
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "reserved for the security approver pool")
}

func TestSubmitUserGroupManageRequest_ModifyNeedsAChange(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowUserGroupRequests: true})

	groupID := model.NewId()
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "reqer"}, nil)
	api.On("GetGroup", groupID).Return(&model.Group{Id: groupID, Source: model.GroupSourceCustom, Name: model.NewPointer("ops")}, nil)

	_, err := p.submitUserGroupManageRequest("u_req", userGroupManageInput{GroupID: groupID, Action: userGroupManageActionModify})
	require.Error(t, err)
	require.Contains(t, err.Error(), "display name and/or description")
}

func TestUserGroupManageActionLabel(t *testing.T) {
	require.Equal(t, "Add members", userGroupManageActionLabel(userGroupManageActionAdd))
	require.Equal(t, "Remove members", userGroupManageActionLabel(userGroupManageActionRemove))
	require.Equal(t, "Edit details", userGroupManageActionLabel(userGroupManageActionModify))
}

func TestFulfillUserGroupManageRequest_Modify(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)

	groupID := model.NewId()
	api.On("GetGroup", groupID).Return(&model.Group{Id: groupID, Source: model.GroupSourceCustom, Name: model.NewPointer("ops"), DisplayName: "Old"}, nil)
	api.On("UpdateGroup", mock.MatchedBy(func(g *model.Group) bool {
		return g.DisplayName == "New Ops" && g.Description == "desc"
	})).Return(&model.Group{Id: groupID}, nil)

	summary, failed, err := p.fulfillUserGroupManageRequest(&userGroupManageRequest{
		GroupID: groupID, GroupName: "ops", Action: userGroupManageActionModify,
		NewDisplayName: "New Ops", NewDescription: "desc", SetDescription: true,
	})
	require.NoError(t, err)
	require.Nil(t, failed)
	require.Contains(t, summary, "ops")
}

func TestFulfillUserGroupManageRequest_Add(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)

	groupID := model.NewId()
	api.On("UpsertGroupMembers", groupID, []string{"m1"}).Return([]*model.GroupMember{}, nil)
	api.On("UpsertGroupMembers", groupID, []string{"m2"}).Return([]*model.GroupMember{}, nil)
	api.On("GetUser", "m1").Return(&model.User{Id: "m1", Username: "a"}, nil)
	api.On("GetUser", "m2").Return(&model.User{Id: "m2", Username: "b"}, nil)

	summary, failed, err := p.fulfillUserGroupManageRequest(&userGroupManageRequest{
		GroupID: groupID, GroupName: "ops", Action: userGroupManageActionAdd, NomineeIDs: []string{"m1", "m2"},
	})
	require.NoError(t, err)
	require.Empty(t, failed)
	require.Contains(t, summary, "ops")
}

func TestFulfillUserGroupManageRequest_AddPartial(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)

	groupID := model.NewId()
	api.On("UpsertGroupMembers", groupID, []string{"m1"}).Return([]*model.GroupMember{}, nil)
	api.On("UpsertGroupMembers", groupID, []string{"m2"}).Return(nil, &model.AppError{Message: "nope"})
	api.On("GetUser", "m1").Return(&model.User{Id: "m1", Username: "a"}, nil)

	summary, failed, err := p.fulfillUserGroupManageRequest(&userGroupManageRequest{
		GroupID: groupID, GroupName: "ops", Action: userGroupManageActionAdd, NomineeIDs: []string{"m1", "m2"},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"m2"}, failed)
	require.Contains(t, summary, "ops")
}

