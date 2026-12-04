package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const testHomeChannelID = "home-ch"

const (
	testBotArchURL  = "https://docs.example/arch"
	testBotIntegURL = "https://ci.example/hooks/mm"
)

// declared returns in with a valid declaration and a home of home-ch in
// team1.
func declared(in botRequestInput) botRequestInput {
	in.Purpose = "Posts CI results"
	in.ArchitectureURL = testBotArchURL
	in.IntegrationURL = testBotIntegURL
	in.HostingEnv = hostingCICD
	in.HomeTeamID = "team1"
	in.HomeChannelID = testHomeChannelID
	return in
}

// stubBotHome makes home-ch a public channel of team1 that everyone is in.
func stubBotHome(api *plugintest.API) {
	api.On("GetTeamMember", "team1", mock.Anything).Return(&model.TeamMember{TeamId: "team1"}, nil).Maybe()
	api.On("GetChannel", testHomeChannelID).
		Return(&model.Channel{Id: testHomeChannelID, Name: "builds", DisplayName: "Builds", TeamId: "team1", Type: model.ChannelTypeOpen}, nil).Maybe()
	api.On("GetChannelMember", testHomeChannelID, mock.Anything).Return(&model.ChannelMember{}, nil).Maybe()
	api.On("GetTeam", "team1").Return(&model.Team{Id: "team1", DisplayName: "Ops"}, nil).Maybe()
}

// stubBotIndexWrite accepts the bot index entry written on approval.
func stubBotIndexWrite(api *plugintest.API) {
	api.On("KVGet", mock.MatchedBy(func(key string) bool { return strings.HasPrefix(key, kvBotIndexPrefix) })).Return(nil, nil).Maybe()
	api.On("KVCompareAndSet", mock.MatchedBy(func(key string) bool { return strings.HasPrefix(key, kvBotIndexPrefix) }), mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVSet", mock.MatchedBy(func(key string) bool { return strings.HasPrefix(key, kvBotIndexPrefix) }), mock.Anything).Return(nil).Maybe()
	api.On("KVGet", kvBotIndexKeys).Return(nil, nil).Maybe()
	api.On("KVCompareAndSet", kvBotIndexKeys, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVSet", kvBotIndexKeys, mock.Anything).Return(nil).Maybe()
}

// stubWebhookIndexWrite accepts the webhook index entry written on approval.
func stubWebhookIndexWrite(api *plugintest.API) {
	api.On("KVGet", mock.MatchedBy(func(key string) bool { return strings.HasPrefix(key, kvWebhookIndexPrefix) })).Return(nil, nil).Maybe()
	api.On("KVCompareAndSet", mock.MatchedBy(func(key string) bool { return strings.HasPrefix(key, kvWebhookIndexPrefix) }), mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVSet", mock.MatchedBy(func(key string) bool { return strings.HasPrefix(key, kvWebhookIndexPrefix) }), mock.Anything).Return(nil).Maybe()
	api.On("KVGet", kvWebhookIndexKeys).Return(nil, nil).Maybe()
	api.On("KVCompareAndSet", kvWebhookIndexKeys, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVSet", kvWebhookIndexKeys, mock.Anything).Return(nil).Maybe()
	api.On("KVGet", mock.MatchedBy(func(key string) bool { return strings.HasPrefix(key, kvWebhookTransferHandlePrefix) })).Return(nil, nil).Maybe()
	api.On("KVCompareAndSet", mock.MatchedBy(func(key string) bool { return strings.HasPrefix(key, kvWebhookTransferHandlePrefix) }), mock.Anything, mock.Anything).Return(true, nil).Maybe()
}

// homeBotApproval is a request with its security step done, a full
// declaration and a home of home-ch in team1.
func homeBotApproval() *botRequest {
	return finalBotApproval(botRequest{
		Purpose: "Posts CI results", Description: "Posts CI results",
		ArchitectureURL: testBotArchURL, IntegrationURL: testBotIntegURL,
		PrivilegeLevel: privilegeUserEquivalent, MMPrivilege: mmPrivilegeMemberUserOnly,
		DataIngestion: defaultChannelAccessNote, HostingEnv: hostingCICD,
		HomeTeamID: "team1", HomeChannelID: testHomeChannelID, DMChannelID: "dm1", DMRootPostID: "dm-root",
		Compliance: &botCompliance{AcceptedAt: 5, TextSHA256: "abc", Text: "Be good."},
	})
}

func TestCheckBotDeclaration_Required(t *testing.T) {
	_, err := checkBotDeclaration(nil, botDeclaration{})
	require.ErrorContains(t, err, "purpose is required")

	d := botDeclaration{Purpose: "Posts", IntegrationURL: testBotIntegURL, HostingEnv: hostingCICD}
	got, err := checkBotDeclaration(nil, d)
	require.NoError(t, err)
	require.Equal(t, privilegeUserEquivalent, got.PrivilegeLevel)
	require.Equal(t, mmPrivilegeMemberUserOnly, got.MMPrivilege)
	require.Equal(t, defaultChannelAccessNote, got.DataIngestion)

	_, err = checkBotDeclaration(nil, botDeclaration{Purpose: "Posts", HostingEnv: hostingCICD})
	require.ErrorContains(t, err, "integration endpoint is required")

	_, err = checkBotDeclaration(nil, botDeclaration{
		Purpose: "Posts", IntegrationURL: "http://ci.example/hook", HostingEnv: hostingCICD,
	})
	require.ErrorContains(t, err, "https://")

	_, err = checkBotDeclaration(nil, botDeclaration{
		Purpose: "Posts", IntegrationURL: "javascript:alert(1)", HostingEnv: hostingCICD,
	})
	require.ErrorContains(t, err, "script or data")

	_, err = checkBotDeclaration(nil, botDeclaration{
		Purpose: "Posts", ArchitectureURL: "http://docs.example/arch",
		IntegrationURL: testBotIntegURL, HostingEnv: hostingCICD,
	})
	require.ErrorContains(t, err, "https://")

	credURL := "https://" + "user:secret@" + "docs.example/arch" // intentional credentials case
	_, err = checkBotDeclaration(nil, botDeclaration{
		Purpose: "Posts", ArchitectureURL: credURL,
		IntegrationURL: testBotIntegURL, HostingEnv: hostingCICD,
	})
	require.ErrorContains(t, err, "credentials")

	require.Equal(t, "[https://docs\\.example/arch](https://docs.example/arch)", markdownHTTPSLink("https://docs.example/arch"))
	parenURL := markdownHTTPSLink("https://docs.example/?x=)")
	require.Contains(t, parenURL, "](https://docs.example/?x=%29)", "unbalanced ) in the query must not truncate the href")
	require.True(t, strings.HasPrefix(parenURL, "["), parenURL)
	unsafe := markdownHTTPSLink("javascript:alert(1)")
	require.NotContains(t, unsafe, "](", "unsafe URLs must not become markdown links")
	require.Equal(t, escapeMarkdown("javascript:alert(1)"), unsafe)

	got, err = checkBotDeclaration(nil, botDeclaration{
		Purpose: "Posts", ArchitectureURL: testBotArchURL,
		IntegrationURL: testBotIntegURL, HostingEnv: hostingOther, HostingOtherDetail: "air-gapped",
	})
	require.NoError(t, err)
	require.Equal(t, "air-gapped", got.HostingOtherDetail)
}

func TestCheckSecureHTTPSURL_SchemeOnly(t *testing.T) {
	for _, ok := range []string{
		"https://ci.example/hook",
		"HTTPS://ci.example/hook",
		"https://ci.example/hook?next=data:x&from=file:y",
	} {
		require.NoError(t, checkSecureHTTPSURL("URL", ok, maxBotURLLen), ok)
	}
	for _, bad := range []string{
		"javascript:alert(1)",
		"data:text/html,x",
		"file:///etc/passwd",
		"http://ci.example/hook",
		"https://",
		"ci.example/hook",
	} {
		require.Error(t, checkSecureHTTPSURL("URL", bad, maxBotURLLen), bad)
	}
}

func TestBotApprovalAttachment_ShowsTheDeclarationAndHome(t *testing.T) {
	api := &plugintest.API{}
	stubBotHome(api)
	p := newTestPlugin(api)

	req := homeBotApproval()
	req.twoStepState = twoStepState{}
	att := p.botApprovalAttachment(req, &model.User{Username: "reqer"})

	require.Empty(t, att.Text, "card content lives in Fields for spacing, not a dense Text wall")

	fieldByTitle := map[string]string{}
	order := make([]string, 0, len(att.Fields))
	for _, f := range att.Fields {
		v, _ := f.Value.(string)
		fieldByTitle[f.Title] = v
		order = append(order, f.Title)
	}
	require.Equal(t, "• Ops", fieldByTitle["Teams"])
	require.Equal(t, "• Builds (~builds)", fieldByTitle["Channels"])
	require.Equal(t, "Posts CI results", fieldByTitle["Purpose"])
	require.Equal(t, markdownHTTPSLink(testBotArchURL), fieldByTitle["Architecture link"])
	require.Equal(t, markdownHTTPSLink(testBotIntegURL), fieldByTitle["Integration endpoint"])
	require.Equal(t, "CI/CD pipeline", fieldByTitle["Runs from"])
	require.Contains(t, fieldByTitle["Mattermost role"], "never Team Admin or System Admin")
	require.Less(t, indexOf(order, "Teams"), indexOf(order, "Requested by"), "placement before identity")
	require.Less(t, indexOf(order, "Channels"), indexOf(order, "Purpose"))
	require.Less(t, indexOf(order, "Purpose"), indexOf(order, "Architecture link"))
	require.Less(t, indexOf(order, "Integration endpoint"), indexOf(order, "Approvals"))
}

func indexOf(items []string, want string) int {
	for i, s := range items {
		if s == want {
			return i
		}
	}
	return -1
}

func TestBotHomeFields_EmptyAndFallback(t *testing.T) {
	api := &plugintest.API{}
	p := newTestPlugin(api)

	require.Nil(t, p.botHomeFields(&botRequest{}))

	api.On("GetChannel", "gone").Return(nil, testAppErr("missing"))
	api.On("GetTeam", "team1").Return(&model.Team{Id: "team1", DisplayName: "Ops"}, nil)
	fields := p.botHomeFields(&botRequest{HomeTeamID: "team1", HomeChannelID: "gone"})
	require.Len(t, fields, 2)
	require.Equal(t, "Teams", fields[0].Title)
	require.Equal(t, "• Ops", fields[0].Value)
	require.Equal(t, "Channels", fields[1].Title)
	require.Equal(t, "• gone", fields[1].Value)
}

func TestBotHomeFields_TeamsAndChannels(t *testing.T) {
	api := &plugintest.API{}
	stubBotHome(api)
	api.On("GetChannel", "alerts").Return(&model.Channel{Id: "alerts", Name: "alerts", DisplayName: "Alerts", TeamId: "team1"}, nil)
	api.On("GetTeam", "team2").Return(&model.Team{Id: "team2", DisplayName: "Crimson"}, nil)
	p := newTestPlugin(api)

	fields := p.botHomeFields(&botRequest{
		HomeTeamID: "team1", HomeChannelID: testHomeChannelID,
		JoinTeamIDs: []string{"team2", "team1"}, JoinChannelIDs: []string{"alerts", testHomeChannelID, "alerts"},
	})
	byTitle := map[string]string{}
	for _, f := range fields {
		v, _ := f.Value.(string)
		byTitle[f.Title] = v
	}
	require.Equal(t, "• Ops\n• Crimson", byTitle["Teams"])
	require.Equal(t, "• Builds (~builds)\n• Alerts (~alerts)", byTitle["Channels"])
}

func TestNormalizeBotJoinChannels(t *testing.T) {
	api := &plugintest.API{}
	stubBotHome(api)
	api.On("GetChannel", "alerts").Return(&model.Channel{Id: "alerts", Name: "alerts", TeamId: "team1", Type: model.ChannelTypeOpen}, nil).Maybe()
	api.On("GetChannelMember", "alerts", "u_req").Return(&model.ChannelMember{}, nil).Maybe()
	p := newTestPlugin(api)
	requester := &model.User{Id: "u_req", Username: "reqer"}

	got, err := p.normalizeBotJoinChannels(requester, "team1", testHomeChannelID, nil, []string{testHomeChannelID, "alerts", "alerts", ""})
	require.NoError(t, err)
	require.Equal(t, []string{"alerts"}, got)
}

func TestBotRequestDialog_HasTheDeclarationAndHome(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	p.setConfiguration(&configuration{})

	d := p.botRequestDialog("#builds (Team: Ops)")

	require.Contains(t, d.IntroductionText, "**Home:** #builds (Team: Ops).")
	byName := map[string]model.DialogElement{}
	for _, el := range d.Elements {
		byName[el.Name] = el
	}
	for _, name := range []string{fieldBotPurpose, fieldBotIntegrationURL, fieldBotHostingEnv} {
		require.Contains(t, byName, name)
		require.False(t, byName[name].Optional, name)
	}
	require.Contains(t, byName, fieldBotArchitectureURL)
	require.True(t, byName[fieldBotArchitectureURL].Optional)
	require.Equal(t, hostingCICD, byName[fieldBotHostingEnv].Options[0].Value)
}

func TestBotRequestCommand_RefusesOutsideATeamChannel(t *testing.T) {
	for name, channel := range map[string]*model.Channel{
		"direct message": {Id: testHomeChannelID, Type: model.ChannelTypeDirect},
		"group message":  {Id: testHomeChannelID, Type: model.ChannelTypeGroup},
	} {
		t.Run(name, func(t *testing.T) {
			api := &plugintest.API{}
			p := newTestPlugin(api)
			api.On("GetChannel", testHomeChannelID).Return(channel, nil)

			resp, appErr := p.ExecuteCommand(nil, commandArgs("bot"))

			require.Nil(t, appErr)
			require.Equal(t, botHomeMissingMsg, resp.Text)
			api.AssertNotCalled(t, "OpenInteractiveDialog", mock.Anything)
		})
	}
}

func TestWriteAndLoadBotIndex(t *testing.T) {
	api := &plugintest.API{}
	stubLogLines(api)
	stubBotHome(api)
	store := memKV(api)
	p := newTestPlugin(api)

	req := homeBotApproval()
	req.OwnerUserID = ""
	req.RequestToken = true
	req.IncomingWebhookChannelID = "wh-ch"
	require.NoError(t, p.writeBotIndex(req, &model.Bot{UserId: "b1", Username: "svcbot"}, "approver", true, true, false))

	stored := store[kvBotIndexPrefix+"b1"]
	require.NotEmpty(t, stored)
	var index botIndexEntry
	require.NoError(t, json.Unmarshal(stored, &index))
	require.Equal(t, "b1", index.BotUserID)
	require.Equal(t, req.ID, index.RequestID)
	require.Equal(t, "Posts CI results", index.Purpose)
	require.Equal(t, hostingCICD, index.HostingEnv)
	require.Equal(t, testBotIntegURL, index.IntegrationURL)
	require.Equal(t, req.RequesterID, index.OwnerUserID, "empty owner is stored as the requester")
	require.True(t, index.HasToken)
	require.True(t, index.HasIncomingWebhook)
	require.False(t, index.HasOutgoingWebhook)
}

func TestMMPrivilegeLabel_NeverAdmin(t *testing.T) {
	require.Contains(t, mmPrivilegeLabel(mmPrivilegeMemberUserOnly), "never Team Admin or System Admin")
	require.Contains(t, mmPrivilegeLabel(""), "never Team Admin or System Admin")
}
