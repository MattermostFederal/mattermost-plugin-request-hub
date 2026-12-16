package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestSubmitBotManageRequest_RejectsWhenLiveOwnerDiverges(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true})
	stubLogLines(api)

	botID := model.NewId()
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "req"}, nil)
	entry := botIndexEntry{BotUserID: botID, Username: "svc", OwnerUserID: "u_req"}
	api.On("KVGet", kvBotIndexPrefix+botID).Return(mustJSON(t, entry), nil)
	api.On("GetBot", botID, true).Return(&model.Bot{UserId: botID, Username: "svc", OwnerId: "new-owner"}, nil)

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
	api.On("GetBot", botID, true).Return(&model.Bot{UserId: botID, Username: "svc", OwnerId: "owner1"}, nil)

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

// flakyOutgoingHooks answers outgoing webhook creation, failing the calls
// (numbered from 1) listed in failOn.
type flakyOutgoingHooks struct {
	failOn  map[int]bool
	calls   int
	created int
}

func (f *flakyOutgoingHooks) server(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/hooks/outgoing" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		f.calls++
		if f.failOn[f.calls] {
			http.Error(w, `{"message":"boom","status_code":500}`, http.StatusInternalServerError)
			return
		}
		f.created++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(model.OutgoingWebhook{Id: model.NewId()})
	}))
	t.Cleanup(ts.Close)
	return ts
}

// manageApprovalFixture seeds a bot update ticket for owner "u_req" that adds
// two outgoing webhooks, with the bot, its index entry and both channels in
// place, backed by an in-memory KV store.
func manageApprovalFixture(t *testing.T, hooks *flakyOutgoingHooks) (*Plugin, map[string][]byte, string) {
	t.Helper()
	api := &plugintest.API{}
	p := newTestPlugin(api)
	stubLogLines(api)
	store := fakeKV(api)
	stubBotExtras(api)
	stubSiteURL(api, hooks.server(t).URL)
	stubSystemAdmin(api)
	api.On("GetUser", "u_req").Return(regularUser(), nil)
	api.On("CreateSession", mock.Anything).Return(&model.Session{Id: "sess1", Token: "tok1"}, nil)
	api.On("RevokeSession", "sess1").Return(nil)
	api.On("CreatePost", mock.Anything).Return(&model.Post{Id: "extras"}, nil).Maybe()
	api.On("GetPost", mock.Anything).Return(requestCardPost(), nil).Maybe()
	api.On("GetDirectChannel", mock.Anything, mock.Anything).Return(&model.Channel{Id: "dm1"}, nil).Maybe()
	api.On("GetBot", manageTestBotID, true).Return(&model.Bot{UserId: manageTestBotID, Username: "svc"}, nil)
	for _, id := range []string{"ch1", "ch2"} {
		api.On("GetChannel", id).Return(&model.Channel{Id: id, Name: id, TeamId: "team1", Type: model.ChannelTypeOpen}, nil)
		api.On("GetChannelMember", id, "u_req").Return(&model.ChannelMember{}, nil)
		api.On("GetChannelMember", id, manageTestBotID).Return(&model.ChannelMember{}, nil)
	}

	store[kvBotIndexPrefix+manageTestBotID] = mustJSON(t, botIndexEntry{BotUserID: manageTestBotID, Username: "svc", OwnerUserID: "u_req"})
	req := &botManageRequest{
		ID: "r1", RequesterID: "u_req", BotUserID: manageTestBotID, BotUsername: "svc", ApprovalPostID: "post1",
		Webhooks: []botWebhookSpec{
			{Type: webhookTypeOutgoing, ChannelID: "ch1", DisplayName: "one", CallbackURL: "https://hooks.example.com/1"},
			{Type: webhookTypeOutgoing, ChannelID: "ch2", DisplayName: "two", CallbackURL: "https://hooks.example.com/2"},
		},
		WebhooksOriginally: 2,
	}
	key := kvBotManageRequestPrefix + req.ID
	store[key] = mustJSON(t, req)
	return p, store, key
}

func TestDecideBotManageRequest_ParksAndRetriesAfterHookFailure(t *testing.T) {
	for _, tc := range []struct {
		name          string
		failOn        int
		wantRemaining int
	}{
		{"first hook fails", 1, 2},
		{"second hook fails", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hooks := &flakyOutgoingHooks{failOn: map[int]bool{tc.failOn: true}}
			p, store, key := manageApprovalFixture(t, hooks)

			first := p.decideBotManageRequest("admin1", "r1", "", true)

			require.Contains(t, first.Reply, "Click Approve to retry the remainder")
			var parked botManageRequest
			require.NoError(t, json.Unmarshal(store[key], &parked))
			require.True(t, parked.MembershipApplied)
			require.Len(t, parked.Webhooks, tc.wantRemaining)
			require.Equal(t, 2, parked.WebhooksOriginally)

			retry := p.decideBotManageRequest("admin1", "r1", "", true)

			require.NotContains(t, retry.Reply, "retry the remainder")
			require.NotEqual(t, alreadyHandledText, retry.Reply)
			require.NotContains(t, store, key, "a finished ticket is removed")
			require.Equal(t, 2, hooks.created)
			require.Equal(t, 3, hooks.calls, "only the failed and remaining hooks are tried again")
		})
	}
}

func TestDecideBotManageRequest_RetryBlockedAfterOwnershipTransfer(t *testing.T) {
	hooks := &flakyOutgoingHooks{failOn: map[int]bool{1: true}}
	p, store, key := manageApprovalFixture(t, hooks)
	require.Contains(t, p.decideBotManageRequest("admin1", "r1", "", true).Reply, "Click Approve to retry the remainder")
	store[kvBotIndexPrefix+manageTestBotID] = mustJSON(t, botIndexEntry{BotUserID: manageTestBotID, Username: "svc", OwnerUserID: "new-owner"})

	retry := p.decideBotManageRequest("admin1", "r1", "", true)

	require.Equal(t, "The requester no longer owns this bot. Deny this request instead.", retry.Reply)
	require.Contains(t, store, key, "the parked ticket stays so it can be denied")
	require.Equal(t, 1, hooks.calls)
}

func TestSubmitBotManageRequest_WebhookChannelACL(t *testing.T) {
	botID := manageTestBotID
	for _, tc := range []struct {
		name    string
		hook    botWebhookSpec
		channel *model.Channel
		member  bool
		want    string
	}{
		{
			"requester is not in the channel",
			botWebhookSpec{Type: webhookTypeIncoming, ChannelID: "ch1"},
			&model.Channel{Id: "ch1", Type: model.ChannelTypeOpen}, false,
			"webhook 1 channel: you must be a member of the channel to request a webhook for it",
		},
		{
			"incoming on a private channel the requester is not in",
			botWebhookSpec{Type: webhookTypeIncoming, ChannelID: "ch1"},
			&model.Channel{Id: "ch1", Type: model.ChannelTypePrivate}, false,
			"webhook 1 channel: you must be a member of the channel to request a webhook for it",
		},
		{
			"outgoing on a private channel",
			botWebhookSpec{Type: webhookTypeOutgoing, ChannelID: "ch1", CallbackURL: "https://hooks.example.com/out"},
			&model.Channel{Id: "ch1", Type: model.ChannelTypePrivate}, true,
			"webhook 1 channel: outgoing webhooks can only use public channels",
		},
		{
			"archived channel",
			botWebhookSpec{Type: webhookTypeIncoming, ChannelID: "ch1"},
			&model.Channel{Id: "ch1", Type: model.ChannelTypeOpen, DeleteAt: 1}, true,
			"webhook 1 channel: webhooks can't target an archived channel",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &plugintest.API{}
			p := newTestPlugin(api)
			stubLogLines(api)
			api.On("GetUser", "u_req").Return(regularUser(), nil)
			entry := botIndexEntry{BotUserID: botID, Username: "svc", OwnerUserID: "u_req", HomeTeamID: "team1", HomeChannelID: "ch1"}
			api.On("KVGet", kvBotIndexPrefix+botID).Return(mustJSON(t, entry), nil)
			api.On("GetBot", botID, true).Return(&model.Bot{UserId: botID, Username: "svc"}, nil)
			api.On("GetTeamsForUser", botID).Return([]*model.Team{{Id: "team1"}}, nil)
			api.On("GetChannelsForTeamForUser", "team1", botID, true).Return([]*model.Channel{{Id: "ch1", Type: model.ChannelTypeOpen, TeamId: "team1"}}, nil)
			api.On("GetChannel", "ch1").Return(tc.channel, nil)
			if tc.member {
				api.On("GetChannelMember", "ch1", "u_req").Return(&model.ChannelMember{}, nil)
			} else {
				api.On("GetChannelMember", "ch1", "u_req").Return(nil, notFoundErr())
			}

			_, err := p.submitBotManageRequest("u_req", botManageInput{BotUserID: botID, Webhooks: []botWebhookSpec{tc.hook}})

			require.EqualError(t, err, tc.want)
			api.AssertNotCalled(t, "KVSet", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvBotManageRequestPrefix) }), mock.Anything)
		})
	}
}
