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

func bugReportPlugin(t *testing.T) (*Plugin, *plugintest.API, map[string][]byte) {
	t.Helper()
	api := &plugintest.API{}
	stubLogLines(api)
	p := newTestPlugin(api)
	p.auditSink = nil
	p.setConfiguration(&configuration{
		AllowBugReportRequests: true,
		AuditChannelDetail:     "decisions",
	})
	store := fakeKV(api)
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "req"}, nil).Maybe()
	api.On("GetUser", "admin1").Return(sysadmin("admin1"), nil).Maybe()
	api.On("GetUser", "u_plain").Return(&model.User{Id: "u_plain", Username: "plain"}, nil).Maybe()
	return p, api, store
}

func storedBugReport(t *testing.T, store map[string][]byte) *bugReportRequest {
	t.Helper()
	req := &bugReportRequest{
		ID: model.NewId(), RequesterID: "u_req", Category: bugReportCategoryBug,
		AboutKind: pendingKindChannel, AboutOptions: "prefix ops-", Description: "mobile buttons noop",
		CreatedAt:      model.GetMillis(),
		ApprovalPostID: "card1", ApprovalChannelID: "auditch", DMRootPostID: "dmroot", DMChannelID: "dm1",
	}
	store[kvBugReportRequestPrefix+req.ID] = recordJSON(t, req)
	store[pendingListKey(pendingKindBugReport, "u_req")] = recordJSON(t, []pendingEntry{newPendingEntry(req)})
	store[kvHistoryPrefix+req.ID] = recordJSON(t, requestHistory{
		RequestID: req.ID, Kind: pendingKindBugReport, RequesterID: "u_req", Status: historyPending,
		Events: []auditEvent{{At: 1, Event: eventSubmitted}},
	})
	return req
}

func stubBugReportChannel(api *plugintest.API) {
	api.On("GetTeamByName", "appteam").Return(&model.Team{Id: "appteam-id", Name: "appteam"}, nil).Maybe()
	api.On("GetChannelByName", "appteam-id", "mattermost-bug-reports", true).
		Return(pluginChannel("bugch", "mattermost-bug-reports"), nil).Maybe()
	api.On("GetUsers", mock.Anything).Return([]*model.User{sysadmin("admin1")}, nil).Maybe()
	api.On("GetChannelMember", "bugch", mock.Anything).Return(&model.ChannelMember{}, nil).Maybe()
	api.On("GetSidebarCategories", mock.Anything, "appteam-id").Return(&model.OrderedSidebarCategories{}, nil).Maybe()
	api.On("CreateSidebarCategory", mock.Anything, "appteam-id", mock.Anything).
		Return(&model.SidebarCategoryWithChannels{Id: "cat1"}, nil).Maybe()
	api.On("UpdateSidebarCategories", mock.Anything, "appteam-id", mock.Anything).Return(nil, nil).Maybe()
}

// Open cards still in the audit channel (or SA DMs) move into Mattermost: Bug Reports.
func TestRedactBugReportAuditCards_MovesChannelCardsToBugReports(t *testing.T) {
	p, api, store := bugReportPlugin(t)
	cfg := *p.getConfiguration()
	cfg.ApprovalTeam = "appteam"
	p.setConfiguration(&cfg)
	stubBugReportChannel(api)

	req := storedBugReport(t, store)
	store[kvApprovalCardsPrefix+req.ID] = recordJSON(t, []string{"card1"})
	store[kvOpenRequestIndex] = recordJSON(t, []string{kvBugReportRequestPrefix + req.ID})

	var deleted []string
	api.On("DeletePost", mock.Anything).Return(func(id string) *model.AppError {
		deleted = append(deleted, id)
		return nil
	}).Maybe()
	var postedChannels []string
	api.On("CreatePost", mock.Anything).Return(func(post *model.Post) (*model.Post, *model.AppError) {
		postedChannels = append(postedChannels, post.ChannelId)
		return &model.Post{Id: "bug-card", ChannelId: post.ChannelId}, nil
	}).Maybe()

	require.True(t, p.redactBugReportAuditCards())

	require.Equal(t, []string{"card1"}, deleted, "the audit copy goes")
	require.Contains(t, postedChannels, "bugch")

	var moved bugReportRequest
	require.NoError(t, json.Unmarshal(store[kvBugReportRequestPrefix+req.ID], &moved))
	require.Equal(t, "bugch", moved.ApprovalChannelID)
	require.Equal(t, "bug-card", moved.ApprovalPostID)

	deleted, postedChannels = nil, nil
	require.True(t, p.redactBugReportAuditCards())
	require.Empty(t, deleted)
	require.Empty(t, postedChannels)
}

// Cards already in Mattermost: Bug Reports are left alone.
func TestRedactBugReportAuditCards_LeavesCardsAlreadyInBugReports(t *testing.T) {
	p, api, store := bugReportPlugin(t)
	cfg := *p.getConfiguration()
	cfg.ApprovalTeam = "appteam"
	p.setConfiguration(&cfg)
	stubBugReportChannel(api)

	req := storedBugReport(t, store)
	req.ApprovalChannelID = "bugch"
	req.ApprovalPostID = "card1"
	store[kvBugReportRequestPrefix+req.ID] = recordJSON(t, req)
	store[kvApprovalCardsPrefix+req.ID] = recordJSON(t, []string{"card1"})
	store[kvOpenRequestIndex] = recordJSON(t, []string{kvBugReportRequestPrefix + req.ID})

	require.True(t, p.redactBugReportAuditCards())

	api.AssertNotCalled(t, "DeletePost", mock.Anything)
	var kept bugReportRequest
	require.NoError(t, json.Unmarshal(store[kvBugReportRequestPrefix+req.ID], &kept))
	require.Equal(t, "bugch", kept.ApprovalChannelID)
	require.Equal(t, "card1", kept.ApprovalPostID)
}

// Without Mattermost: Bug Reports, redact fails closed so Team Admin seeding
// into audit does not expose legacy bug cards.
func TestRedactBugReportAuditCards_FailsClosedWhenBugChannelMissing(t *testing.T) {
	p, api, store := bugReportPlugin(t)
	cfg := *p.getConfiguration()
	cfg.ApprovalTeam = "appteam"
	p.setConfiguration(&cfg)
	api.On("GetTeamByName", "appteam").Return(&model.Team{Id: "appteam-id", Name: "appteam"}, nil).Maybe()
	api.On("GetChannelByName", "appteam-id", "mattermost-bug-reports", true).
		Return(nil, &model.AppError{StatusCode: http.StatusNotFound}).Maybe()
	api.On("CreateChannel", mock.Anything).Return(nil, &model.AppError{Message: "no create"}).Maybe()

	req := storedBugReport(t, store)
	store[kvOpenRequestIndex] = recordJSON(t, []string{kvBugReportRequestPrefix + req.ID})

	require.False(t, p.redactBugReportAuditCards())
	var kept bugReportRequest
	require.NoError(t, json.Unmarshal(store[kvBugReportRequestPrefix+req.ID], &kept))
	require.Equal(t, "auditch", kept.ApprovalChannelID)
	require.Equal(t, "card1", kept.ApprovalPostID)
}

// A fresh migrating claim blocks a second sweeper from posting another card.
func TestMigrateBugReportCard_SkipsInFlightMigratingClaim(t *testing.T) {
	p, api, store := bugReportPlugin(t)
	cfg := *p.getConfiguration()
	cfg.ApprovalTeam = "appteam"
	p.setConfiguration(&cfg)
	stubBugReportChannel(api)

	req := storedBugReport(t, store)
	req.ApprovalPostID = newBugReportMigrateClaim(model.GetMillis())
	req.ApprovalChannelID = ""
	store[kvBugReportRequestPrefix+req.ID] = recordJSON(t, req)
	store[kvOpenRequestIndex] = recordJSON(t, []string{kvBugReportRequestPrefix + req.ID})

	api.On("CreatePost", mock.Anything).Return(&model.Post{Id: "should-not-post"}, nil).Maybe()
	api.On("DeletePost", mock.Anything).Return(nil).Maybe()

	require.False(t, p.redactBugReportAuditCards(), "in-flight migrate still counts as outside the bug channel")
	api.AssertNotCalled(t, "CreatePost", mock.Anything)
}

// A migrating claim left by a crashed sweeper expires and is reclaimed so the
// record cannot stay parked outside Mattermost: Bug Reports forever.
func TestMigrateBugReportCard_ReclaimsStaleMigratingClaim(t *testing.T) {
	p, api, store := bugReportPlugin(t)
	cfg := *p.getConfiguration()
	cfg.ApprovalTeam = "appteam"
	p.setConfiguration(&cfg)
	stubBugReportChannel(api)

	req := storedBugReport(t, store)
	staleAt := model.GetMillis() - bugReportMigratingTTL.Milliseconds() - 1
	req.ApprovalPostID = newBugReportMigrateClaim(staleAt)
	req.ApprovalChannelID = ""
	store[kvBugReportRequestPrefix+req.ID] = recordJSON(t, req)
	store[kvApprovalCardsPrefix+req.ID] = recordJSON(t, []string{"card1"})
	store[kvOpenRequestIndex] = recordJSON(t, []string{kvBugReportRequestPrefix + req.ID})

	var postedChannels []string
	api.On("DeletePost", mock.Anything).Return(nil).Maybe()
	api.On("CreatePost", mock.Anything).Return(func(post *model.Post) (*model.Post, *model.AppError) {
		postedChannels = append(postedChannels, post.ChannelId)
		return &model.Post{Id: "bug-card", ChannelId: post.ChannelId}, nil
	}).Maybe()

	require.True(t, p.redactBugReportAuditCards(), "a stale claim is reclaimed and the card migrates")
	require.Contains(t, postedChannels, "bugch")

	var moved bugReportRequest
	require.NoError(t, json.Unmarshal(store[kvBugReportRequestPrefix+req.ID], &moved))
	require.Equal(t, "bugch", moved.ApprovalChannelID)
	require.Equal(t, "bug-card", moved.ApprovalPostID)
}

// A stale migrating claim parses as stale; a fresh one does not.
func TestBugReportMigrateClaimStale(t *testing.T) {
	now := model.GetMillis()
	require.False(t, bugReportMigrateClaimStale(newBugReportMigrateClaim(now), now))
	require.True(t, bugReportMigrateClaimStale(newBugReportMigrateClaim(now-bugReportMigratingTTL.Milliseconds()-1), now))
	// Legacy claim written before the timestamp existed is always stale.
	require.True(t, bugReportMigrateClaimStale(bugReportMigratingPrefix+"legacy-nonce", now))
	// A non-claim string is never a stale claim.
	require.False(t, bugReportMigrateClaimStale("card1", now))
}

// Only a bug card actually posted in the audit channel holds the audit channel
// back; a DM'd report or one mid-migration does not.
func TestAuditChannelHasOpenBugCards(t *testing.T) {
	p, _, store := bugReportPlugin(t)
	req := storedBugReport(t, store) // default: ApprovalChannelID "auditch", ApprovalPostID "card1"
	store[kvOpenRequestIndex] = recordJSON(t, []string{kvBugReportRequestPrefix + req.ID})

	require.True(t, p.auditChannelHasOpenBugCards("auditch"))
	require.False(t, p.auditChannelHasOpenBugCards("some-other-channel"))
	require.False(t, p.auditChannelHasOpenBugCards(""))

	// DM'd to System Admins: not in the audit channel, so no hold.
	req.ApprovalChannelID = "dm-channel"
	store[kvBugReportRequestPrefix+req.ID] = recordJSON(t, req)
	require.False(t, p.auditChannelHasOpenBugCards("auditch"))

	// Mid-migration (claim set, channel cleared): not in the audit channel.
	req.ApprovalChannelID = ""
	req.ApprovalPostID = newBugReportMigrateClaim(model.GetMillis())
	store[kvBugReportRequestPrefix+req.ID] = recordJSON(t, req)
	require.False(t, p.auditChannelHasOpenBugCards("auditch"))
}

// When the final CAS loses (ack deleted the record), the replacement card is removed.
func TestMigrateBugReportCard_DeletesOrphanWhenFinalCASLoses(t *testing.T) {
	p, api, store := bugReportPlugin(t)
	cfg := *p.getConfiguration()
	cfg.ApprovalTeam = "appteam"
	p.setConfiguration(&cfg)
	stubBugReportChannel(api)

	req := storedBugReport(t, store)
	key := kvBugReportRequestPrefix + req.ID
	store[kvApprovalCardsPrefix+req.ID] = recordJSON(t, []string{"card1"})
	store[kvOpenRequestIndex] = recordJSON(t, []string{key})

	var deleted []string
	api.On("DeletePost", mock.Anything).Return(func(id string) *model.AppError {
		deleted = append(deleted, id)
		return nil
	}).Maybe()
	api.On("CreatePost", mock.Anything).Return(func(post *model.Post) (*model.Post, *model.AppError) {
		// Ack wins: record gone before the migrating claim is committed.
		delete(store, key)
		return &model.Post{Id: "orphan-card", ChannelId: post.ChannelId}, nil
	}).Maybe()

	p.migrateBugReportCard(key, pluginChannel("bugch", "mattermost-bug-reports"))

	require.Contains(t, deleted, "orphan-card")
	_, stillOpen := store[key]
	require.False(t, stillOpen)
}

func TestSubmitBugReportRequest_PostsToBugReportsChannel(t *testing.T) {
	p, api, store := bugReportPlugin(t)
	cfg := *p.getConfiguration()
	cfg.ApprovalTeam = "appteam"
	p.setConfiguration(&cfg)
	stubBugReportChannel(api)
	api.On("CreatePost", mock.AnythingOfType("*model.Post")).Return(&model.Post{Id: "card1", ChannelId: "bugch"}, nil)
	api.On("GetDirectChannel", "u_req", "bot-user-id").Return(&model.Channel{Id: "dm1"}, nil)
	api.On("GetConfig").Return(&model.Config{}).Maybe()

	msg, err := p.submitBugReportRequest("u_req", "bug", "channel", "prefix ops-", "", "Buttons do nothing on mobile")
	require.NoError(t, err)
	require.Contains(t, msg, "Bug Reports")

	var id string
	for key := range store {
		if rest, ok := strings.CutPrefix(key, kvBugReportRequestPrefix); ok {
			id = rest
			break
		}
	}
	require.NotEmpty(t, id)
	req, _, err := p.loadBugReportRequest(id)
	require.NoError(t, err)
	require.Equal(t, bugReportCategoryBug, req.Category)
	require.Equal(t, pendingKindChannel, req.AboutKind)
	require.Equal(t, "prefix ops-", req.AboutOptions)
	require.Equal(t, "bugch", req.ApprovalChannelID)

	h := storedHistory(t, store, id)
	require.Equal(t, historyPending, h.Status)
}

// Team Admin toggles must not push reports into audit or SA DMs — Bug Reports
// is System Admin-only and keeps a single channel thread for relay.
func TestSubmitBugReportRequest_StaysInBugReportsWhenTeamAdminsCanSeeAudit(t *testing.T) {
	for name, apply := range map[string]func(*configuration){
		"team admin approvers":     func(c *configuration) { c.AllowTeamAdminApprovers = true },
		"team admins on team reqs": func(c *configuration) { c.AllowApprovalTeamAdminsForTeamRequests = true },
	} {
		t.Run(name, func(t *testing.T) {
			p, api, _ := bugReportPlugin(t)
			cfg := *p.getConfiguration()
			cfg.ApprovalTeam = "appteam"
			apply(&cfg)
			p.setConfiguration(&cfg)
			stubBugReportChannel(api)
			api.On("GetChannelByName", "appteam-id", "mattermost-audit-requests", true).
				Return(pluginChannel("auditch", "mattermost-audit-requests"), nil).Maybe()
			api.On("GetDirectChannel", mock.Anything, mock.Anything).Return(&model.Channel{Id: "dm1"}, nil).Maybe()
			api.On("GetConfig").Return(&model.Config{}).Maybe()

			var channels []string
			api.On("CreatePost", mock.AnythingOfType("*model.Post")).Return(func(post *model.Post) (*model.Post, *model.AppError) {
				channels = append(channels, post.ChannelId)
				return &model.Post{Id: model.NewId(), ChannelId: post.ChannelId}, nil
			})

			msg, err := p.submitBugReportRequest("u_req", "bug", "channel", "prefix ops-", "", "Buttons do nothing on mobile")
			require.NoError(t, err)
			require.Contains(t, msg, "Bug Reports")
			require.NotContains(t, channels, "auditch")
			require.Contains(t, channels, "bugch")
		})
	}
}

func TestSubmitBugReportRequest_Refusals(t *testing.T) {
	p, _, _ := bugReportPlugin(t)
	_, err := p.submitBugReportRequest("u_req", "nope", "general", "", "", "x")
	require.ErrorContains(t, err, "Bug or Feedback")
	_, err = p.submitBugReportRequest("u_req", "bug", "nope", "", "", "x")
	require.ErrorContains(t, err, "Request Hub area")
	_, err = p.submitBugReportRequest("u_req", "bug", "general", "", "", "  ")
	require.ErrorContains(t, err, "describe")

	p.setConfiguration(&configuration{AllowBugReportRequests: false})
	_, err = p.submitBugReportRequest("u_req", "bug", "general", "", "", "x")
	require.EqualError(t, err, bugReportRequestsDisabledMsg)
}

func TestSubmitBugReport_RelatedOwnOnly(t *testing.T) {
	p, _, store := bugReportPlugin(t)
	otherID := model.NewId()
	store[kvHistoryPrefix+otherID] = recordJSON(t, requestHistory{
		RequestID: otherID, Kind: pendingKindChannel, RequesterID: "u_other", Status: historyApproved,
	})

	_, err := p.submitBugReportRequest("u_req", "bug", "general", "", otherID, "linked someone else")
	require.EqualError(t, err, "you can only link one of your own requests")

	require.NoError(t, p.relatedRequestVisible("admin1", otherID, true))
}

func TestDecideAcknowledgeBugReport(t *testing.T) {
	p, api, store := bugReportPlugin(t)
	req := storedBugReport(t, store)
	store[kvApprovalCardsPrefix+req.ID] = recordJSON(t, []string{"card1"})
	api.On("GetPost", "card1").Return(approvalCard("card1"), nil).Maybe()
	api.On("GetPost", "dmroot").Return(ticketRoot(), nil).Maybe()
	api.On("CreatePost", mock.AnythingOfType("*model.Post")).Return(&model.Post{Id: "reply"}, nil).Maybe()
	updatedPosts(api)

	res := p.decideAcknowledgeBugReport("admin1", req.ID, "")

	require.Contains(t, res.Outcome, "Acknowledged by @admin")
	require.NotContains(t, store, kvBugReportRequestPrefix+req.ID)
	h := storedHistory(t, store, req.ID)
	require.Equal(t, historyAcknowledged, h.Status)
	last := h.Events[len(h.Events)-1]
	require.Equal(t, eventAcknowledged, last.Event)
	require.Equal(t, "admin1", last.ActorID)
}

func TestDecideBugReport_DenyRefused(t *testing.T) {
	p, _, store := bugReportPlugin(t)
	req := storedBugReport(t, store)

	resp := runCommandAs(p, "admin1", "/mattermost-request-hub deny "+req.ID)

	require.Contains(t, resp.Text, "can't be denied")
	require.Contains(t, store, kvBugReportRequestPrefix+req.ID)
}

func TestDecideAcknowledgeBugReport_OnlySystemAdmin(t *testing.T) {
	p, _, store := bugReportPlugin(t)
	req := storedBugReport(t, store)

	resp := runCommandAs(p, "u_plain", "/mattermost-request-hub approve "+req.ID)

	require.Contains(t, resp.Text, "Only System Admins")
	require.Contains(t, store, kvBugReportRequestPrefix+req.ID)
}

func TestHandleSubmitBugReportWebapp_Disabled(t *testing.T) {
	api := &plugintest.API{}
	stubLogLines(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBugReportRequests: false})

	body := `{"category":"bug","about_kind":"general","description":"x"}`
	r := httptest.NewRequest(http.MethodPost, routeSubmitBugReportWebapp, strings.NewReader(body))
	r.Header.Set("Mattermost-User-Id", "u1")
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), bugReportRequestsDisabledMsg)
}

func TestBugReportAttachment_AcknowledgeOnly(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	req := &bugReportRequest{ID: "rid", Category: bugReportCategoryFeedback, AboutKind: bugReportAboutGeneral, Description: "nice"}
	att := p.bugReportAttachment(req, &model.User{Username: "req"})
	require.Len(t, att.Actions, 1)
	require.Equal(t, "acknowledge", att.Actions[0].Id)
	require.Equal(t, "/plugins/"+manifest.Id+routeAcknowledgeBugReport, att.Actions[0].Integration.URL)
}
