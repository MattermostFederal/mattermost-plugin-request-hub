package main

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestCheckBotBackupOwner_Optional(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	require.NoError(t, p.checkBotBackupOwner("u_req", "", ""))
	require.NoError(t, p.checkBackupOwnerOnTeam("", "team1"))

	api.On("GetUser", testBackupOwnerID).Return(&model.User{Id: testBackupOwnerID, Username: "backup"}, nil)
	require.NoError(t, p.checkBotBackupOwner("u_req", "", testBackupOwnerID))
}

// TestSubmitBotRequest_NoBackupOwnerSucceeds covers the optional backup-owner
// path end to end: submit without one, and the approval card omits the field.
func TestSubmitBotRequest_NoBackupOwnerSucceeds(t *testing.T) {
	api := &plugintest.API{}
	stubNamesFree(api)
	stubPendingLists(api)
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{TwoStepApproverMode: twoStepModeSystemAdmin, ApprovalTeam: "appteam", AllowBotTokenRequests: true})

	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "reqer", Roles: "system_user"}, nil)
	api.On("KVSet", mock.Anything, mock.Anything).Return(nil)
	api.On("GetTeamByName", "appteam").Return(&model.Team{Id: "appteam-id", DisplayName: "App Team"}, nil)
	stubApprovalTeamRecord(api)
	api.On("GetChannelByName", "appteam-id", "mattermost-bot-requests", true).
		Return(&model.Channel{Type: model.ChannelTypePrivate, CreatorId: "bot-user-id", Id: "bots-ch"}, nil)

	var approvalPost *model.Post
	api.On("CreatePost", mock.MatchedBy(func(post *model.Post) bool {
		return post.ChannelId == "bots-ch"
	})).Run(func(args mock.Arguments) {
		approvalPost = args.Get(0).(*model.Post)
	}).Return(&model.Post{Id: "approval-1"}, nil)

	api.On("GetDirectChannel", "u_req", "bot-user-id").Return(&model.Channel{Id: "dm-ch"}, nil)
	api.On("CreatePost", mock.Anything).Return(&model.Post{Id: "dm-1"}, nil)

	stubBotHome(api)
	msg, err := p.submitBotRequest("u_req", botRequestInput{
		Username: "solo-bot", DisplayName: "Solo Bot", Purpose: "Posts CI results",
		HomeTeamID: "team1", HomeChannelID: testHomeChannelID,
	})

	require.NoError(t, err)
	require.Contains(t, msg, "submitted for approval")
	require.NotNil(t, approvalPost)
	require.NotEmpty(t, approvalPost.Attachments())
	require.Empty(t, cardField(approvalPost.Attachments()[0], "Backup owner"))
}
