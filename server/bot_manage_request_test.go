package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestOwnedBotFilter_OwnerOnlyNotBackup(t *testing.T) {
	// Mirror listOwnedBotsForUser's filter without KV: owner_id == me, not retired.
	entries := []botIndexEntry{
		{BotUserID: "a", OwnerUserID: "me", Username: "a"},
		{BotUserID: "b", OwnerUserID: "other", Username: "b"},
		{BotUserID: "c", OwnerUserID: "me", Username: "c", RetiredAt: 9},
		{BotUserID: "d", RequesterID: "me", Username: "d"}, // legacy: requester is owner
	}
	var kept []string
	for _, e := range entries {
		if e.RetiredAt != 0 {
			continue
		}
		if botIndexOwner(e) != "me" {
			continue
		}
		kept = append(kept, e.BotUserID)
	}
	require.Equal(t, []string{"a", "d"}, kept)
}

func TestSubmitBotManageRequest_RejectsNonOwner(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true})
	stubLogLines(api)

	botID := model.NewId()
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "req"}, nil)
	entry := botIndexEntry{BotUserID: botID, Username: "svc", OwnerUserID: "real-owner"}
	api.On("KVGet", kvBotIndexPrefix+botID).Return(mustJSON(t, entry), nil)
	api.On("GetBot", botID, true).Return(&model.Bot{UserId: botID, Username: "svc"}, nil)

	_, err := p.submitBotManageRequest("u_req", botManageInput{BotUserID: botID, IssueToken: true})
	require.EqualError(t, err, "only the bot's owner can update it here")
}

func TestSubmitBotManageRequest_RequiresAChange(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true})
	stubLogLines(api)

	botID := model.NewId()
	api.On("GetUser", "owner1").Return(&model.User{Id: "owner1", Username: "owner"}, nil)
	entry := botIndexEntry{BotUserID: botID, Username: "svc", OwnerUserID: "owner1", HomeTeamID: "t1", HomeChannelID: model.NewId()}
	api.On("KVGet", kvBotIndexPrefix+botID).Return(mustJSON(t, entry), nil)
	api.On("GetBot", botID, true).Return(&model.Bot{UserId: botID, Username: "svc"}, nil)

	_, err := p.submitBotManageRequest("owner1", botManageInput{BotUserID: botID})
	require.EqualError(t, err, "pick at least one change: issue a token, add webhooks, change membership or home, or disable the bot")
}

func TestHandleOwnedBots_EmptyWhenDisabled(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: false})
	w := callHandler(p.handleOwnedBots, http.MethodGet, "/api/v1/owned_bots", "u1", "")
	require.Equal(t, http.StatusOK, w.Code)
	var out []ownedBotDTO
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Empty(t, out)
}

func TestFulfillBotManage_IssuesTokenWithoutRevoke(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true, BotTokenLifetimeMonths: "12"})
	stubLogLines(api)
	fakeKV(api)

	botID := model.NewId()
	state := twoStepState{SecurityApproverID: "sec1", SecurityApprovedAt: 1, SystemApproverID: "sys1", SystemApprovedAt: 2}
	req := &botManageRequest{
		ID: model.NewId(), RequesterID: "owner1", BotUserID: botID, BotUsername: "svc",
		IssueToken: true, MembershipApplied: true,
		DMChannelID: "dm1", DMRootPostID: "dmroot",
		twoStepState: state,
	}
	acting := &model.User{Id: "sys1", Username: "sys", Roles: "system_user system_admin"}
	requester := &model.User{Id: "owner1", Username: "owner"}
	cards := newDecisionCards(req.ID, "", "post1").withSubject(pendingKindBotManage, req.RequesterID, acting, req, false)

	api.On("GetUser", acting.Id).Return(acting, nil)
	api.On("CreateSession", mock.Anything).Return(&model.Session{Id: "sess1", Token: "sess-tok"}, nil)
	api.On("RevokeSession", "sess1").Return(nil).Maybe()
	tok := &model.UserAccessToken{Id: "tok1", UserId: botID, Token: "secret-token", ExpiresAt: model.GetMillis() + 1000}
	api.On("CreateUserAccessToken", mock.Anything).Return(tok, nil)
	api.On("CreatePost", mock.Anything).Return(&model.Post{Id: "secret-post"}, nil).Maybe()
	api.On("UpdatePost", mock.Anything).Return(&model.Post{}, nil).Maybe()
	api.On("GetPost", mock.Anything).Return(&model.Post{Id: "post1"}, nil).Maybe()
	api.AssertNotCalled(t, "RevokeUserAccessToken", mock.Anything)

	result := p.fulfillBotManageRequest(req, acting, requester, cards, kvBotManageRequestPrefix+req.ID, "")
	require.True(t, req.TokenIssued, "token flag should be set after issue")
	require.NotEmpty(t, result.Outcome+result.Reply)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}
