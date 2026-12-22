package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	rnBotID     = "renewbot000000000000000001"
	rnFreshBot  = "renewbot000000000000000002"
	rnRetired   = "renewbot000000000000000003"
	rnOtherUser = "u_other"
)

var rnT0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// renewalEnv is a plugin with an in-memory KV store, live bots, and the
// DMs and audit events it sent.
type renewalEnv struct {
	p          *Plugin
	api        *plugintest.API
	store      map[string][]byte
	bots       map[string]*model.Bot
	dms        []*model.Post
	events     *[]auditEntry
	failToggle bool
	toggles    []bool
	// onToggle runs inside UpdateBotActive, before the bot changes.
	onToggle func(active bool)
}

func newRenewalEnv(t *testing.T, required bool, graceDays int) *renewalEnv {
	t.Helper()
	env := &renewalEnv{api: &plugintest.API{}, bots: map[string]*model.Bot{}}
	api := env.api
	stubLogs(api)
	env.p = newTestPlugin(api)
	cfg := &configuration{
		BotQuestionnaireRequired: required, TwoStepApproverMode: twoStepModeSystemAdmin, ApprovalTeam: "appteam",
	}
	cfg.renewalDays = graceDays
	cfg.expiryDays = 30
	env.p.setConfiguration(cfg)
	env.events = captureAudit(env.p)

	api.On("GetUser", "u_req").Return(regularUser(), nil).Maybe()
	api.On("GetUser", testBackupOwnerID).Return(&model.User{Id: testBackupOwnerID, Username: "backup"}, nil).Maybe()
	api.On("GetUser", rnOtherUser).Return(&model.User{Id: rnOtherUser, Username: "other", Roles: "system_user"}, nil).Maybe()
	api.On("GetUser", "admin1").Return(sysadmin("admin1"), nil).Maybe()
	api.On("GetDirectChannel", mock.Anything, "bot-user-id").Return(func(userID, _ string) (*model.Channel, *model.AppError) {
		return &model.Channel{Id: "dm-" + userID}, nil
	}).Maybe()
	api.On("CreatePost", mock.MatchedBy(func(post *model.Post) bool { return strings.HasPrefix(post.ChannelId, "dm-") })).
		Run(func(args mock.Arguments) { env.dms = append(env.dms, args.Get(0).(*model.Post)) }).
		Return(&model.Post{Id: "dm-post"}, nil).Maybe()
	api.On("GetBot", mock.Anything, true).Return(func(id string, _ bool) (*model.Bot, *model.AppError) {
		b, ok := env.bots[id]
		if !ok {
			return nil, model.NewAppError("GetBot", "not_found", nil, "", http.StatusNotFound)
		}
		copied := *b
		return &copied, nil
	}).Maybe()
	api.On("UpdateBotActive", mock.Anything, mock.Anything).Return(func(id string, active bool) (*model.Bot, *model.AppError) {
		env.toggles = append(env.toggles, active)
		if env.onToggle != nil {
			env.onToggle(active)
		}
		if env.failToggle {
			return nil, testAppErr("nope")
		}
		b := env.bots[id]
		b.DeleteAt = 0
		if !active {
			b.DeleteAt = 1
		}
		return b, nil
	}).Maybe()
	env.store = fakeKV(api)
	return env
}

// addBot indexes a live bot owned by u_req with backup owner, answering
// the questionnaire q (nil for none).
func (env *renewalEnv) addBot(t *testing.T, id string, q *questionnaireAnswers) {
	t.Helper()
	env.bots[id] = &model.Bot{UserId: id, Username: "svcbot", OwnerId: "u_req"}
	require.NoError(t, env.p.saveBotIndexEntry(botIndexEntry{
		BotUserID: id, RequestID: "req-" + id, Username: "svcbot", DisplayName: "Service Bot", RequesterID: "u_req",
		OwnerUserID: "u_req", BackupOwnerUserID: testBackupOwnerID, Purpose: "Posts CI results",
		HomeTeamID: "team1", Questionnaire: q,
	}))
}

func (env *renewalEnv) index(t *testing.T, id string) *botIndexEntry {
	t.Helper()
	e, err := env.p.loadBotIndex(id)
	require.NoError(t, err)
	require.NotNil(t, e)
	return e
}

func (env *renewalEnv) sweep(at time.Time) {
	env.p.sweepQuestionnaireRenewalsLocked(at)
}

func (env *renewalEnv) dmsTo(userID string) []string {
	var out []string
	for _, post := range env.dms {
		if post.ChannelId == "dm-"+userID {
			out = append(out, post.Message)
		}
	}
	return out
}

func currentAnswers(t *testing.T) *questionnaireAnswers {
	t.Helper()
	tmpl := builtinTemplate(t)
	return &questionnaireAnswers{Template: tmpl.Name, TemplateSHA256: tmpl.SHA256, Fingerprint: tmpl.Fingerprint}
}

func olderAnswers() *questionnaireAnswers {
	return &questionnaireAnswers{Template: "Old Intake", TemplateSHA256: strings.Repeat("a", 64)}
}

func TestQuestionnaireOutOfDate(t *testing.T) {
	const sha = "current"
	require.True(t, questionnaireOutOfDate(botIndexEntry{}, sha), "no questionnaire on file")
	require.True(t, questionnaireOutOfDate(botIndexEntry{Questionnaire: &questionnaireAnswers{TemplateSHA256: "older"}}, sha))
	require.False(t, questionnaireOutOfDate(botIndexEntry{Questionnaire: &questionnaireAnswers{TemplateSHA256: sha}}, sha))
	require.False(t, questionnaireOutOfDate(botIndexEntry{RetiredAt: 1}, sha), "a retired bot never renews")

	require.Contains(t, renewalReason(botIndexEntry{}), "no bot questionnaire on file")
	require.Contains(t, renewalReason(botIndexEntry{Questionnaire: olderAnswers()}), "older version of Old Intake (sha256 aaaaaaaa)")

	r := newRenewal(sha, 1000, 2)
	require.Equal(t, 1000+2*24*time.Hour.Milliseconds(), r.Deadline)
	require.Zero(t, newRenewal(sha, 1000, 0).Deadline, "0 days: never deactivated")

	require.True(t, exemptFromPendingCap(pendingKindBot, pendingEntry{Key: renewalPendingKeyPrefix + rnBotID}))
	require.False(t, exemptFromPendingCap(pendingKindBot, pendingEntry{Key: "svcbot"}))
	require.False(t, exemptFromPendingCap(pendingKindChannel, pendingEntry{Key: renewalPendingKeyPrefix + "x"}))
	require.Equal(t, renewalPendingKeyPrefix+rnBotID, (&botRequest{Username: "svcbot", RenewBotUserID: rnBotID}).pendingKey())
	require.Equal(t, "svcbot", (&botRequest{Username: "svcbot"}).pendingKey())
}

func TestSweepRenewals_FlagsRemindsAndKeepsTheDeadline(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)                  // approved before the questionnaire
	env.addBot(t, rnFreshBot, currentAnswers(t)) // up to date
	env.addBot(t, rnRetired, olderAnswers())     // retired below
	require.NoError(t, env.p.retireBotIndex(rnRetired))

	env.sweep(rnT0)

	r := env.index(t, rnBotID).Renewal
	require.NotNil(t, r)
	deadline := rnT0.Add(30 * 24 * time.Hour).UnixMilli()
	require.Equal(t, deadline, r.Deadline)
	require.Equal(t, rnT0.UnixMilli(), r.DueSince)
	require.Equal(t, sha256Hex(defaultQuestionnairePDF), r.TemplateSHA256)
	require.Nil(t, env.index(t, rnFreshBot).Renewal)
	require.Nil(t, env.index(t, rnRetired).Renewal)
	require.Len(t, env.dmsTo("u_req"), 1)
	require.Len(t, env.dmsTo(testBackupOwnerID), 1)
	msg := env.dmsTo("u_req")[0]
	require.Contains(t, msg, "Bot **@svcbot** needs its bot questionnaire renewed, because it has no bot questionnaire on file")
	require.Contains(t, msg, "Renew Bot Questionnaire")
	require.Contains(t, msg, "December 31, 2026")
	require.Equal(t, 1, countEvents(*env.events, eventQuestionnaireRenewalDue))

	// An hour later: nothing new, and the deadline stays.
	env.sweep(rnT0.Add(time.Hour))
	require.Len(t, env.dmsTo("u_req"), 1)
	require.Equal(t, deadline, env.index(t, rnBotID).Renewal.Deadline)

	// A day later: one reminder.
	env.sweep(rnT0.Add(24 * time.Hour))
	require.Len(t, env.dmsTo("u_req"), 2)
	require.Contains(t, env.dmsTo("u_req")[1], "Reminder:")
	require.Equal(t, deadline, env.index(t, rnBotID).Renewal.Deadline)

	// The template changes again: told at once, deadline unchanged.
	require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Renewal.TemplateSHA256 = "previous"
		return nil
	}))
	env.sweep(rnT0.Add(25 * time.Hour))
	require.Len(t, env.dmsTo("u_req"), 3)
	require.Contains(t, env.dmsTo("u_req")[2], "The bot questionnaire changed again")
	require.Equal(t, deadline, env.index(t, rnBotID).Renewal.Deadline)
	require.Equal(t, sha256Hex(defaultQuestionnairePDF), env.index(t, rnBotID).Renewal.TemplateSHA256)
	require.Empty(t, env.toggles, "nothing deactivated before the deadline")
}

// firstCAS makes the next compare-and-set on key run fn first and fail,
// as when another node wrote the row in between.
func firstCAS(env *renewalEnv, key string, fn func()) {
	call := env.api.On("KVCompareAndSet", key, mock.Anything, mock.Anything).Run(func(mock.Arguments) { fn() }).Return(false, nil).Once()
	// Ahead of fakeKV's catch-all, which would otherwise match first.
	calls := env.api.ExpectedCalls
	env.api.ExpectedCalls = append([]*mock.Call{call}, calls[:len(calls)-1]...)
}

func TestSweepRenewals_ANodeThatLosesTheReminderClaimSendsNothing(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	require.Len(t, env.dmsTo("u_req"), 1)

	// A day later another node claims the reminder between this node's
	// read and its write.
	later := rnT0.Add(24 * time.Hour)
	firstCAS(env, kvBotIndexPrefix+rnBotID, func() {
		e := env.index(t, rnBotID)
		e.Renewal.LastNotifiedAt = later.UnixMilli()
		env.store[kvBotIndexPrefix+rnBotID] = recordJSON(t, e)
	})
	env.sweep(later)

	require.Len(t, env.dmsTo("u_req"), 1, "the other node sent it")
	require.Equal(t, later.UnixMilli(), env.index(t, rnBotID).Renewal.LastNotifiedAt)
}

func TestSweepRenewals_DeactivatesPastTheDeadlineAndRespectsAnOverride(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, olderAnswers())
	env.sweep(rnT0)
	past := rnT0.Add(31 * 24 * time.Hour)

	env.sweep(past)
	require.Equal(t, []bool{false}, env.toggles)
	r := env.index(t, rnBotID).Renewal
	require.Equal(t, past.UnixMilli(), r.DeactivatedAt)
	require.Contains(t, env.dmsTo("u_req")[1], "has been deactivated")
	require.Equal(t, 1, countEvents(*env.events, eventQuestionnaireRenewalDeactivated))

	// Still off: nothing more.
	env.sweep(past.Add(24 * time.Hour))
	require.Equal(t, []bool{false}, env.toggles)
	require.Len(t, env.dmsTo("u_req"), 2)

	// A System Admin turns it back on: Request Hub doesn't fight that.
	env.bots[rnBotID].DeleteAt = 0
	env.sweep(past.Add(48 * time.Hour))
	require.Equal(t, []bool{false}, env.toggles)
	require.True(t, env.index(t, rnBotID).Renewal.AdminReactivated)
	require.Equal(t, 1, countEvents(*env.events, eventQuestionnaireRenewalOverridden))
	env.sweep(past.Add(72 * time.Hour))
	require.Equal(t, []bool{false}, env.toggles)
	require.Contains(t, env.dmsTo("u_req")[len(env.dmsTo("u_req"))-1], "Reminder:", "the owners are still reminded")
}

func TestSweepRenewals_ARenewalApprovedDuringDeactivationWins(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	// A renewal is approved, for real, after the sweep claimed the
	// deactivation but before the bot was turned off, so the approval
	// finds it still active.
	approved := false
	env.onToggle = func(active bool) {
		if active || approved {
			return
		}
		approved = true
		renewalAwaitingFinal(t, env)
		res := env.p.decideBotRequest("admin1", "r1", "", true)
		require.Contains(t, res.Outcome, "questionnaire renewed")
		require.NotNil(t, env.index(t, rnBotID).Renewal, "the approval leaves the claim for the sweep")
	}

	env.sweep(rnT0.Add(48 * time.Hour))

	require.True(t, approved)
	require.Equal(t, []bool{false, true}, env.toggles, "turned back on")
	require.Zero(t, env.bots[rnBotID].DeleteAt)
	require.Nil(t, env.index(t, rnBotID).Renewal)
	for _, msg := range env.dmsTo("u_req") {
		require.NotContains(t, msg, "has been deactivated")
	}
	require.Zero(t, countEvents(*env.events, eventQuestionnaireRenewalDeactivated))
}

func TestSweepRenewals_FinishesAnInterruptedDeactivation(t *testing.T) {
	// Claimed, but the sweep stopped before the bot was turned off: the
	// next one retries it rather than taking the bot for one an admin
	// turned back on.
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	claim := rnT0.Add(48 * time.Hour).UnixMilli()
	require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Renewal.DeactivatingAt = claim
		return nil
	}))
	env.sweep(rnT0.Add(49 * time.Hour))
	require.Equal(t, []bool{false}, env.toggles)
	r := env.index(t, rnBotID).Renewal
	require.Equal(t, claim, r.DeactivatedAt)
	require.Zero(t, r.DeactivatingAt)
	require.False(t, r.AdminReactivated)
	require.Equal(t, 1, countEvents(*env.events, eventQuestionnaireRenewalDeactivated))

	// Turned off, but the sweep stopped before recording it: the next one
	// records it and tells the owners.
	env2 := newRenewalEnv(t, true, 1)
	env2.addBot(t, rnBotID, nil)
	env2.sweep(rnT0)
	require.NoError(t, env2.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Renewal.DeactivatingAt = claim
		return nil
	}))
	env2.bots[rnBotID].DeleteAt = 1
	env2.sweep(rnT0.Add(49 * time.Hour))
	require.Empty(t, env2.toggles)
	require.Equal(t, claim, env2.index(t, rnBotID).Renewal.DeactivatedAt)
	require.Contains(t, env2.dmsTo("u_req")[len(env2.dmsTo("u_req"))-1], "has been deactivated")
}

func TestSweepRenewals_TurningTheRequirementOffMidSweepStopsDeactivation(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	tmpl := builtinTemplate(t)
	e := *env.index(t, rnBotID)

	// The sweep began while it was required; it's turned off before this bot.
	cfg := *env.p.getConfiguration()
	cfg.BotQuestionnaireRequired = false
	env.p.setConfiguration(&cfg)
	env.p.sweepRenewal(e, tmpl, 1, rnT0.Add(48*time.Hour).UnixMilli())

	require.Empty(t, env.toggles)
	r := env.index(t, rnBotID).Renewal
	require.Zero(t, r.DeactivatingAt)
	require.Zero(t, r.DeactivatedAt)
	require.Len(t, env.dmsTo("u_req"), 1, "no reminder either")
}

func TestSweepRenewals_ARenewalUnderReviewOutlivesTurningTheRequirementOff(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	stubRenewalQueue(env)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	_, err := env.p.submitBotRenewalRequest("u_req", rnBotID, stageRenewal(t, env, "u_req", sha256Hex(defaultQuestionnairePDF)))
	require.NoError(t, err)
	claim := env.index(t, rnBotID).Renewal.PendingRequestID

	setRequired := func(on bool) {
		cfg := *env.p.getConfiguration()
		cfg.BotQuestionnaireRequired = on
		env.p.setConfiguration(&cfg)
	}
	setRequired(false)
	env.sweep(rnT0.Add(time.Hour))
	r := env.index(t, rnBotID).Renewal
	require.NotNil(t, r, "the claim is kept")
	require.Equal(t, claim, r.PendingRequestID)
	require.Zero(t, r.DueSince, "the deadline is not")

	setRequired(true)
	env.sweep(rnT0.Add(2 * time.Hour))
	r = env.index(t, rnBotID).Renewal
	require.Equal(t, claim, r.PendingRequestID)
	require.NotZero(t, r.Deadline, "a fresh grace period")
	env.sweep(rnT0.Add(96 * time.Hour))
	require.Empty(t, env.toggles, "not deactivated while its renewal is under review")
}

func TestSweepRenewals_ARenewalPeriodOfZeroStopsDeactivation(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	deadline := env.index(t, rnBotID).Renewal.Deadline
	require.NotZero(t, deadline)

	cfg := *env.p.getConfiguration()
	cfg.renewalDays = 0
	env.p.setConfiguration(&cfg)
	env.sweep(rnT0.Add(48 * time.Hour))
	require.Empty(t, env.toggles, "0 means never deactivate, even past a deadline already set")
	require.Contains(t, env.dmsTo("u_req")[len(env.dmsTo("u_req"))-1], "Reminder:", "reminders go on")

	// A bot found due while it was 0 gets a deadline once it isn't.
	fresh := newRenewalEnv(t, true, 0)
	fresh.addBot(t, rnBotID, nil)
	fresh.sweep(rnT0)
	require.Zero(t, fresh.index(t, rnBotID).Renewal.Deadline)
	cfg = *fresh.p.getConfiguration()
	cfg.renewalDays = 2
	fresh.p.setConfiguration(&cfg)
	at := rnT0.Add(24 * time.Hour)
	fresh.sweep(at)
	require.Equal(t, at.Add(48*time.Hour).UnixMilli(), fresh.index(t, rnBotID).Renewal.Deadline)
}

func TestSweepRenewals_ARenewalSubmittedDuringDeactivationStopsIt(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	claim := rnT0.Add(48 * time.Hour).UnixMilli()
	require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Renewal.DeactivatingAt = claim
		return nil
	}))
	// The owner submits after the sweep claimed the deactivation, before
	// the bot is turned off.
	renewalAwaitingFinal(t, env)
	row := *env.index(t, rnBotID)

	env.p.carryOutRenewal(renewalAction{deactivate: true, entry: row, activeSHA: sha256Hex(defaultQuestionnairePDF)}, "svcbot")

	require.Empty(t, env.toggles)
	r := env.index(t, rnBotID).Renewal
	require.Zero(t, r.DeactivatingAt, "the claim is dropped")
	require.Equal(t, "r1", r.PendingRequestID)
}

func TestSweepRenewals_UndoesAFailedDeactivation(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	env.failToggle = true

	env.sweep(rnT0.Add(48 * time.Hour))
	require.Zero(t, env.index(t, rnBotID).Renewal.DeactivatedAt, "rolled back so the next sweep tries again")

	env.failToggle = false
	env.sweep(rnT0.Add(49 * time.Hour))
	require.Equal(t, []bool{false, false}, env.toggles)
	require.NotZero(t, env.index(t, rnBotID).Renewal.DeactivatedAt)
}

func TestSweepRenewals_PendingRenewalHoldsOffDeactivation(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	reqID := model.NewId()
	env.store[kvBotRequestPrefix+reqID] = recordJSON(t, botRequest{ID: reqID, RenewBotUserID: rnBotID, CreatedAt: rnT0.UnixMilli()})
	require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Renewal.PendingRequestID = reqID
		return nil
	}))
	dms := len(env.dms)

	env.sweep(rnT0.Add(48 * time.Hour))
	require.Empty(t, env.toggles, "under review: not deactivated")
	require.Len(t, env.dms, dms, "under review: no reminders")
	require.Equal(t, reqID, env.index(t, rnBotID).Renewal.PendingRequestID)

	// Denied (the request is gone): the claim is dropped and the deadline
	// applies.
	delete(env.store, kvBotRequestPrefix+reqID)
	env.sweep(rnT0.Add(49 * time.Hour))
	require.Equal(t, []bool{false}, env.toggles)
	require.Empty(t, env.index(t, rnBotID).Renewal.PendingRequestID)
}

func TestSweepRenewals_ExpiredRenewalDoesNotHoldOff(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	reqID := model.NewId()
	env.store[kvBotRequestPrefix+reqID] = recordJSON(t, botRequest{ID: reqID, RenewBotUserID: rnBotID, CreatedAt: rnT0.Add(-40 * 24 * time.Hour).UnixMilli()})
	require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Renewal.PendingRequestID = reqID
		return nil
	}))

	env.sweep(rnT0.Add(48 * time.Hour))
	require.Equal(t, []bool{false}, env.toggles)
}

func TestSweepRenewals_BotTurnedOffBySomeoneElseIsNotReminded(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.bots[rnBotID].DeleteAt = 5

	env.sweep(rnT0)
	require.NotNil(t, env.index(t, rnBotID).Renewal, "still flagged")
	require.Empty(t, env.dms)
	require.Equal(t, 1, countEvents(*env.events, eventQuestionnaireRenewalDue))

	// Past the deadline it stays as it is: Request Hub didn't turn it off.
	env.sweep(rnT0.Add(40 * 24 * time.Hour))
	require.Empty(t, env.toggles)
	require.Zero(t, env.index(t, rnBotID).Renewal.DeactivatedAt)
}

func TestSweepRenewals_NoGracePeriodOnlyReminds(t *testing.T) {
	env := newRenewalEnv(t, true, 0)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	env.sweep(rnT0.Add(400 * 24 * time.Hour))
	require.Zero(t, env.index(t, rnBotID).Renewal.Deadline)
	require.Empty(t, env.toggles)
	require.NotContains(t, env.dmsTo("u_req")[0], "deactivated")
}

func TestSweepRenewals_SettingOffClearsAllButDeactivatedBots(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.addBot(t, rnFreshBot, olderAnswers())
	env.sweep(rnT0)
	require.NoError(t, env.p.mutateBotIndex(rnFreshBot, func(e *botIndexEntry) error {
		e.Renewal.DeactivatedAt = 7
		return nil
	}))
	cfg := *env.p.getConfiguration()
	cfg.BotQuestionnaireRequired = false
	env.p.setConfiguration(&cfg)

	env.sweep(rnT0.Add(48 * time.Hour))
	require.Nil(t, env.index(t, rnBotID).Renewal, "a fresh grace period if it's required again")
	require.NotNil(t, env.index(t, rnFreshBot).Renewal, "a deactivated bot stays flagged so it can be renewed")
	require.Empty(t, env.toggles, "nothing is turned on or off while it's not required")
}

func TestSweepRenewals_UpToDateBotIsClearedAndReactivated(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	env.sweep(rnT0.Add(48 * time.Hour))
	require.Equal(t, []bool{false}, env.toggles)

	// Renewed on another server whose reactivation failed.
	require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Questionnaire = currentAnswers(t)
		return nil
	}))
	env.sweep(rnT0.Add(49 * time.Hour))
	require.Nil(t, env.index(t, rnBotID).Renewal)
	require.Equal(t, []bool{false, true}, env.toggles)
	require.Equal(t, 1, countEvents(*env.events, eventQuestionnaireRenewalReactivated))
}

func TestSweepRenewals_DeletedBotIsDropped(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	delete(env.bots, rnBotID)
	env.sweep(rnT0.Add(48 * time.Hour))
	require.Nil(t, env.index(t, rnBotID).Renewal)
	require.Empty(t, env.toggles)
}

func TestSweepRenewals_NoActiveOwnerTellsSystemAdmins(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.bots[rnBotID] = &model.Bot{UserId: rnBotID, Username: "svcbot", OwnerId: "gone-owner"}
	require.NoError(t, env.p.saveBotIndexEntry(botIndexEntry{BotUserID: rnBotID, Username: "svcbot", OwnerUserID: "gone-owner"}))
	env.api.On("GetUser", "gone-owner").Return(&model.User{Id: "gone-owner", DeleteAt: 5}, nil)
	env.api.On("GetUsers", mock.Anything).Return([]*model.User{{Id: "admin1"}}, nil)

	env.sweep(rnT0)
	require.Len(t, env.dmsTo("admin1"), 1)
	require.Contains(t, env.dmsTo("admin1")[0], "neither the owner nor the backup owner")
}

// stageRenewal stores a completed built-in questionnaire as userID's
// staged upload, answering templateSHA, and returns its ID.
func stageRenewal(t *testing.T, env *renewalEnv, userID, templateSHA string) string {
	t.Helper()
	q, err := parseQuestionnaire(questionnaireFixture(t, "complete.pdf"), builtinTemplate(t))
	require.NoError(t, err)
	q.TemplateSHA256 = templateSHA
	id := model.NewId()
	env.store[kvQuestionnaireStagePrefix+userID] = recordJSON(t, questionnaireStage{ID: id, UserID: userID, Answers: q, PDF: questionnaireFixture(t, "complete.pdf")})
	return id
}

// stubRenewalQueue registers what sending a renewal's cards needs beyond
// the KV store.
func stubRenewalQueue(env *renewalEnv) {
	api := env.api
	api.On("GetTeamByName", "appteam").Return(&model.Team{Id: "appteam-id", DisplayName: "App Team"}, nil).Maybe()
	api.On("GetChannelByName", "appteam-id", "mattermost-bot-requests", true).
		Return(&model.Channel{Type: model.ChannelTypePrivate, CreatorId: "bot-user-id", Id: "bots-ch"}, nil).Maybe()
	api.On("CreatePost", mock.Anything).Return(&model.Post{Id: "post-1", ChannelId: "bots-ch"}, nil).Maybe()
	api.On("GetPost", mock.Anything).Return(&model.Post{Id: "post-1", ChannelId: "bots-ch"}, nil).Maybe()
	api.On("UploadFile", mock.Anything, "bots-ch", mock.Anything).Return(&model.FileInfo{Id: "file-1"}, nil).Maybe()
	api.On("GetTeam", "team1").Return(&model.Team{Id: "team1", DisplayName: "Ops"}, nil).Maybe()
	api.On("GetUsers", mock.Anything).Return([]*model.User{}, nil).Maybe()
	api.On("GetTeamMembers", mock.Anything, mock.Anything, mock.Anything).Return([]*model.TeamMember{}, nil).Maybe()
	api.On("GetChannelMembers", mock.Anything, mock.Anything, mock.Anything).Return(model.ChannelMembers{}, nil).Maybe()
	api.On("GetConfig").Return(&model.Config{}).Maybe()
}

func storedRenewalRequest(t *testing.T, env *renewalEnv, id string) *botRequest {
	t.Helper()
	req, _, err := env.p.loadBotRequest(id)
	require.NoError(t, err)
	require.NotNil(t, req)
	return req
}

func TestSubmitBotRenewal(t *testing.T) {
	t.Run("refusals", func(t *testing.T) {
		env := newRenewalEnv(t, true, 30)
		env.addBot(t, rnBotID, nil)
		env.addBot(t, rnFreshBot, currentAnswers(t))
		stageID := stageRenewal(t, env, "u_req", sha256Hex(defaultQuestionnairePDF))

		_, err := env.p.submitBotRenewalRequest(rnOtherUser, rnBotID, stageID)
		require.EqualError(t, err, "Only the owner or backup owner of @svcbot, or a System Admin, can renew its questionnaire.")
		_, err = env.p.submitBotRenewalRequest("u_req", rnFreshBot, stageID)
		require.EqualError(t, err, "@svcbot already answers the current bot questionnaire, so it doesn't need a renewal.")
		_, err = env.p.submitBotRenewalRequest("u_req", "notmanaged0000000000000000", stageID)
		require.EqualError(t, err, renewalNotManagedMsg)
		_, err = env.p.submitBotRenewalRequest("u_req", rnBotID, "")
		require.EqualError(t, err, botQuestionnaireRequiredMsg)
		require.NoError(t, env.p.retireBotIndex(rnBotID))
		_, err = env.p.submitBotRenewalRequest("u_req", rnBotID, stageID)
		require.EqualError(t, err, renewalRetiredMsg)

		off := newRenewalEnv(t, false, 30)
		off.addBot(t, rnBotID, nil)
		_, err = off.p.submitBotRenewalRequest("u_req", rnBotID, stageRenewal(t, off, "u_req", sha256Hex(defaultQuestionnairePDF)))
		require.EqualError(t, err, renewalNotRequiredMsg)
		bots, err := off.p.listRenewableBots(regularUser())
		require.NoError(t, err)
		require.Empty(t, bots)
	})

	t.Run("queued for two-step approval, even with bot requests off", func(t *testing.T) {
		env := newRenewalEnv(t, true, 30)
		stubRenewalQueue(env)
		env.addBot(t, rnBotID, nil)
		require.False(t, env.p.getConfiguration().RequestEnabled(requestTypeBot))
		// Answered against an earlier upload with the same questions.
		stageID := stageRenewal(t, env, testBackupOwnerID, "same-questions-earlier-upload")

		before := model.GetMillis()
		msg, err := env.p.submitBotRenewalRequest(testBackupOwnerID, rnBotID, stageID)
		after := model.GetMillis()
		require.NoError(t, err)
		require.Contains(t, msg, "questionnaire renewal for bot @svcbot has been submitted")

		r := env.index(t, rnBotID).Renewal
		require.NotNil(t, r, "submitting before the first sweep starts the renewal")
		require.GreaterOrEqual(t, r.DueSince, before)
		require.LessOrEqual(t, r.DueSince, after)
		require.Equal(t, r.DueSince+30*24*time.Hour.Milliseconds(), r.Deadline)
		req := storedRenewalRequest(t, env, r.PendingRequestID)
		require.True(t, req.isRenewal())
		require.Equal(t, rnBotID, req.RenewBotUserID)
		require.Equal(t, "svcbot", req.Username)
		require.Equal(t, "u_req", req.OwnerUserID)
		require.Equal(t, testBackupOwnerID, req.RequesterID)
		require.Equal(t, sha256Hex(defaultQuestionnairePDF), req.Questionnaire.TemplateSHA256, "stamped with the active version")
		require.False(t, req.RequestToken)
		require.Empty(t, req.IncomingWebhookChannelID)

		// The owner can't send a second one while it's under review.
		stageID = stageRenewal(t, env, "u_req", sha256Hex(defaultQuestionnairePDF))
		_, err = env.p.submitBotRenewalRequest("u_req", rnBotID, stageID)
		require.EqualError(t, err, "@svcbot already has a questionnaire renewal waiting for review.")

		// Gone (denied, withdrawn) but claimed moments ago: still a submit
		// under way, so not taken over.
		delete(env.store, kvBotRequestPrefix+r.PendingRequestID)
		_, err = env.p.submitBotRenewalRequest("u_req", rnBotID, stageID)
		require.EqualError(t, err, "@svcbot already has a questionnaire renewal waiting for review.")

		// Past the claim lease, a new one takes over.
		require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
			e.Renewal.PendingSince -= renewalClaimLease.Milliseconds()
			return nil
		}))
		stageID = stageRenewal(t, env, "u_req", sha256Hex(defaultQuestionnairePDF))
		_, err = env.p.submitBotRenewalRequest("u_req", rnBotID, stageID)
		require.NoError(t, err)
		require.NotEqual(t, r.PendingRequestID, env.index(t, rnBotID).Renewal.PendingRequestID)
		require.Equal(t, r.Deadline, env.index(t, rnBotID).Renewal.Deadline, "resubmitting doesn't move the deadline")
	})

	t.Run("a bot Request Hub deactivated can still be renewed after the requirement is turned off", func(t *testing.T) {
		env := newRenewalEnv(t, true, 1)
		stubRenewalQueue(env)
		env.addBot(t, rnBotID, nil)
		env.sweep(rnT0)
		env.sweep(rnT0.Add(48 * time.Hour))
		require.Equal(t, []bool{false}, env.toggles)
		cfg := *env.p.getConfiguration()
		cfg.BotQuestionnaireRequired = false
		env.p.setConfiguration(&cfg)
		env.sweep(rnT0.Add(72 * time.Hour))

		bots, err := env.p.listRenewableBots(regularUser())
		require.NoError(t, err)
		require.Len(t, bots, 1)
		require.True(t, bots[0].Deactivated)
		require.True(t, env.p.userHasRenewal("u_req"))
		_, err = env.p.renewalPrefill(regularUser(), rnBotID)
		require.NoError(t, err)

		msg, err := env.p.submitBotRenewalRequest("u_req", rnBotID, stageRenewal(t, env, "u_req", sha256Hex(defaultQuestionnairePDF)))
		require.NoError(t, err)
		require.Contains(t, msg, "The bot is reactivated once the renewal is approved.")
	})

	t.Run("not held back by the pending-request limit", func(t *testing.T) {
		env := newRenewalEnv(t, true, 30)
		stubRenewalQueue(env)
		cfg := *env.p.getConfiguration()
		cfg.maxPending = 1
		env.p.setConfiguration(&cfg)
		env.addBot(t, rnBotID, nil)
		other := pendingEntry{ID: model.NewId(), CreatedAt: model.GetMillis(), Key: "anotherbot"}
		require.NoError(t, env.p.reservePending(pendingKindBot, "u_req", other, &cfg))
		env.store[kvBotRequestPrefix+other.ID] = recordJSON(t, botRequest{ID: other.ID, RequesterID: "u_req", Username: "anotherbot", CreatedAt: other.CreatedAt})

		_, err := env.p.submitBotRenewalRequest("u_req", rnBotID, stageRenewal(t, env, "u_req", sha256Hex(defaultQuestionnairePDF)))
		require.NoError(t, err)
		// A new bot request still counts the renewal out.
		require.Error(t, env.p.reservePending(pendingKindBot, "u_req", pendingEntry{ID: model.NewId(), CreatedAt: model.GetMillis(), Key: "third"}, &cfg))
	})
}

// renewalAwaitingFinal stores renewal r1 for bot rnBotID, already approved
// by security, with its card post1.
func renewalAwaitingFinal(t *testing.T, env *renewalEnv) *botRequest {
	t.Helper()
	q, err := parseQuestionnaire(questionnaireFixture(t, "complete.pdf"), builtinTemplate(t))
	require.NoError(t, err)
	req := &botRequest{
		ID: "r1", RequesterID: "u_req", RenewBotUserID: rnBotID, Username: "svcbot", DisplayName: "Service Bot",
		OwnerUserID: "u_req", ApprovalPostID: "post1", CreatedAt: model.GetMillis(),
		Questionnaire: q, QuestionnaireFileID: "file-1",
	}
	req.SecurityApproverID, req.SecurityApprovedAt = "sec1", 1
	req.fillFromQuestionnaire()
	env.store[kvBotRequestPrefix+"r1"] = recordJSON(t, req)
	require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Renewal.PendingRequestID = "r1"
		return nil
	}))
	stubTicketClose(env.api)
	env.api.On("GetPost", "dm-root").Return(nil, testAppErr("no root")).Maybe()
	env.api.On("UpdatePost", mock.Anything).Return(&model.Post{}, nil).Maybe()
	return req
}

func TestDecideBotRenewal_ApproveStoresTheAnswersAndReactivates(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	env.sweep(rnT0.Add(48 * time.Hour))
	require.Equal(t, []bool{false}, env.toggles)
	req := renewalAwaitingFinal(t, env)

	res := env.p.decideBotRequest("admin1", "r1", "", true)

	require.Contains(t, res.Outcome, "questionnaire renewed and the bot reactivated")
	e := env.index(t, rnBotID)
	require.Nil(t, e.Renewal)
	require.Equal(t, req.Questionnaire.TemplateSHA256, e.Questionnaire.TemplateSHA256)
	require.Equal(t, "file-1", e.QuestionnaireFileID)
	require.Equal(t, []bool{false, true}, env.toggles)
	require.Nil(t, env.store[kvBotRequestPrefix+"r1"], "the request is closed")
	require.Equal(t, 1, countEvents(*env.events, eventApproved))
	require.Equal(t, 1, countEvents(*env.events, eventQuestionnaireRenewalReactivated))

	// The next sweep finds it up to date.
	env.sweep(rnT0.Add(72 * time.Hour))
	require.Nil(t, env.index(t, rnBotID).Renewal)
	require.Equal(t, []bool{false, true}, env.toggles)
}

func TestDecideBotRenewal_FailedStoreLeavesItPending(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	env.sweep(rnT0.Add(48 * time.Hour))
	renewalAwaitingFinal(t, env)
	env.api.On("GetUser", "sec1").Return(&model.User{Id: "sec1", Username: "sec"}, nil).Maybe()
	key := kvBotIndexPrefix + rnBotID
	call := env.api.On("KVCompareAndSet", key, mock.Anything, mock.Anything).Return(false, testAppErr("kv down"))
	calls := env.api.ExpectedCalls
	env.api.ExpectedCalls = append([]*mock.Call{call}, calls[:len(calls)-1]...)

	res := env.p.decideBotRequest("admin1", "r1", "", true)

	require.Contains(t, res.Reply+res.Outcome, "Couldn't store the renewed questionnaire")
	require.NotNil(t, env.store[kvBotRequestPrefix+"r1"], "the request is back, to approve again")
	e := env.index(t, rnBotID)
	require.Nil(t, e.Questionnaire)
	require.NotNil(t, e.Renewal)
	require.Equal(t, []bool{false}, env.toggles, "the bot stays deactivated")
}

func TestDecideBotRenewal_ApproveRefusedWhenTheQuestionsChanged(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	req := renewalAwaitingFinal(t, env)
	req.Questionnaire.Fingerprint = "questions-asked-before"
	env.store[kvBotRequestPrefix+"r1"] = recordJSON(t, req)

	res := env.p.decideBotRequest("admin1", "r1", "", true)

	require.Contains(t, res.Reply, "The bot questionnaire changed after this renewal was submitted")
	require.Contains(t, res.Reply, "Deny this request instead")
	require.NotNil(t, env.store[kvBotRequestPrefix+"r1"], "left to be denied")
	require.Nil(t, env.index(t, rnBotID).Questionnaire)
}

func TestDecideBotRenewal_ApproveRecordsANewerUploadWithTheSameQuestions(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	req := renewalAwaitingFinal(t, env)
	req.Questionnaire.TemplateSHA256 = "the-upload-it-answered"
	env.store[kvBotRequestPrefix+"r1"] = recordJSON(t, req)

	res := env.p.decideBotRequest("admin1", "r1", "", true)

	require.Contains(t, res.Outcome, "questionnaire renewed")
	require.Equal(t, sha256Hex(defaultQuestionnairePDF), env.index(t, rnBotID).Questionnaire.TemplateSHA256)
	env.sweep(rnT0.Add(time.Hour))
	require.Nil(t, env.index(t, rnBotID).Renewal, "not due again at once")
}

func TestDecideBotRenewal_AFailedReactivationIsRetried(t *testing.T) {
	for _, requiredAfter := range []bool{true, false} {
		t.Run(map[bool]string{true: "required", false: "requirement turned off"}[requiredAfter], func(t *testing.T) {
			env := newRenewalEnv(t, true, 1)
			env.addBot(t, rnBotID, nil)
			env.sweep(rnT0)
			env.sweep(rnT0.Add(48 * time.Hour))
			require.Equal(t, []bool{false}, env.toggles)
			renewalAwaitingFinal(t, env)
			env.failToggle = true

			res := env.p.decideBotRequest("admin1", "r1", "", true)

			require.Contains(t, res.Outcome, "Fully approved with issues")
			require.Contains(t, res.Outcome, "tries again daily")
			e := env.index(t, rnBotID)
			require.Equal(t, sha256Hex(defaultQuestionnairePDF), e.Questionnaire.TemplateSHA256, "the answers are stored")
			require.NotNil(t, e.Renewal, "kept until the bot is back on")
			require.NotZero(t, e.Renewal.DeactivatedAt)
			require.Empty(t, e.Renewal.PendingRequestID)

			if !requiredAfter {
				cfg := *env.p.getConfiguration()
				cfg.BotQuestionnaireRequired = false
				env.p.setConfiguration(&cfg)
			}
			env.failToggle = false
			env.sweep(rnT0.Add(72 * time.Hour))
			require.Equal(t, []bool{false, true, true}, env.toggles)
			require.Zero(t, env.bots[rnBotID].DeleteAt)
			require.Nil(t, env.index(t, rnBotID).Renewal)
			require.Equal(t, 1, countEvents(*env.events, eventQuestionnaireRenewalReactivated))
		})
	}
}

func TestDecideBotRenewal_ANewerUploadThatCantBeKeptLeavesItPending(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	req := renewalAwaitingFinal(t, env)
	req.Questionnaire.TemplateSHA256 = "the-upload-it-answered"
	env.store[kvBotRequestPrefix+"r1"] = recordJSON(t, req)
	env.api.On("GetUser", "sec1").Return(&model.User{Id: "sec1", Username: "sec"}, nil).Maybe()
	versionKey := kvQuestionnaireTemplateVersionPrefix + sha256Hex(defaultQuestionnairePDF)
	delete(env.store, versionKey)
	call := env.api.On("KVSet", versionKey, mock.Anything).Return(testAppErr("kv down"))
	calls := env.api.ExpectedCalls
	env.api.ExpectedCalls = append([]*mock.Call{call}, calls[:len(calls)-1]...)

	res := env.p.decideBotRequest("admin1", "r1", "", true)

	require.Contains(t, res.Reply+res.Outcome, "Couldn't store the renewed questionnaire")
	require.NotNil(t, env.store[kvBotRequestPrefix+"r1"], "the request is back, to approve again")
	e := env.index(t, rnBotID)
	require.Nil(t, e.Questionnaire, "the older version's answers aren't stored")
	require.NotNil(t, e.Renewal)
}

func TestSweepRenewals_AnInterruptedDeactivationAfterTheRequirementIsTurnedOff(t *testing.T) {
	for _, turnedOff := range []bool{true, false} {
		t.Run(map[bool]string{true: "the bot did get turned off", false: "it didn't"}[turnedOff], func(t *testing.T) {
			env := newRenewalEnv(t, true, 1)
			env.addBot(t, rnBotID, nil)
			env.sweep(rnT0)
			require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
				e.Renewal.DeactivatingAt = 7
				return nil
			}))
			if turnedOff {
				env.bots[rnBotID].DeleteAt = 1
			}
			cfg := *env.p.getConfiguration()
			cfg.BotQuestionnaireRequired = false
			env.p.setConfiguration(&cfg)

			env.sweep(rnT0.Add(48 * time.Hour))

			require.Empty(t, env.toggles)
			r := env.index(t, rnBotID).Renewal
			if turnedOff {
				require.Equal(t, int64(7), r.DeactivatedAt, "kept, so it can be renewed")
				require.Contains(t, env.dmsTo("u_req")[len(env.dmsTo("u_req"))-1], "has been deactivated")
				return
			}
			require.Nil(t, r, "dropped, as for any bot while it isn't required")
		})
	}
}

func TestDecideBotRenewal_AnOwedReactivationOutlivesATemplateChange(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	env.sweep(rnT0.Add(48 * time.Hour))
	renewalAwaitingFinal(t, env)
	env.failToggle = true
	env.p.decideBotRequest("admin1", "r1", "", true)
	require.True(t, env.index(t, rnBotID).Renewal.Renewed)

	// Before the retry, the template changes again (the stored answers no
	// longer match the active one).
	require.NoError(t, env.p.mutateBotIndex(rnBotID, func(e *botIndexEntry) error {
		e.Questionnaire = olderAnswers()
		return nil
	}))
	env.failToggle = false
	later := rnT0.Add(72 * time.Hour)
	env.sweep(later)

	require.Equal(t, []bool{false, true, true}, env.toggles, "the approved renewal's reactivation still happens")
	require.Zero(t, env.bots[rnBotID].DeleteAt)
	r := env.index(t, rnBotID).Renewal
	require.NotNil(t, r, "then the new template applies, with a fresh grace period")
	require.False(t, r.Renewed)
	require.Equal(t, later.UnixMilli(), r.DueSince)
	require.Greater(t, r.Deadline, later.UnixMilli())
}

func TestDecideBotRenewal_DoesNotUndoAManualDeactivationAfterAnOverride(t *testing.T) {
	env := newRenewalEnv(t, true, 1)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	env.sweep(rnT0.Add(48 * time.Hour))
	env.bots[rnBotID].DeleteAt = 0 // an admin turns it back on
	env.sweep(rnT0.Add(72 * time.Hour))
	require.True(t, env.index(t, rnBotID).Renewal.AdminReactivated)
	env.bots[rnBotID].DeleteAt = 1 // and later off again, by hand
	renewalAwaitingFinal(t, env)

	res := env.p.decideBotRequest("admin1", "r1", "", true)

	require.Contains(t, res.Outcome, "questionnaire renewed")
	require.NotContains(t, res.Outcome, "reactivated")
	require.Equal(t, []bool{false}, env.toggles, "left off")
	require.Nil(t, env.index(t, rnBotID).Renewal)
}

func TestDecideBotRenewal_ApproveRefusedForARetiredBot(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	renewalAwaitingFinal(t, env)
	require.NoError(t, env.p.retireBotIndex(rnBotID))

	res := env.p.decideBotRequest("admin1", "r1", "", true)
	require.Contains(t, res.Reply, "has been retired or is no longer managed by Request Hub. Deny this request instead.")
	require.NotNil(t, env.store[kvBotRequestPrefix+"r1"], "left to be denied")
}

func TestDecideBotRenewal_DenyKeepsTheDeadline(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	deadline := env.index(t, rnBotID).Renewal.Deadline
	renewalAwaitingFinal(t, env)
	res := env.p.decideBotRequest("admin1", "r1", "", false)

	require.Contains(t, res.Outcome, "Denied")
	require.Nil(t, env.store[kvBotRequestPrefix+"r1"])
	require.Equal(t, deadline, env.index(t, rnBotID).Renewal.Deadline)
	// The requester is told the denial didn't move the deadline.
	told := false
	for _, call := range env.api.Calls {
		if call.Method != "CreatePost" {
			continue
		}
		data, err := json.Marshal(call.Arguments.Get(0))
		require.NoError(t, err)
		if strings.Contains(string(data), "The deadline is unchanged") && strings.Contains(string(data), "questionnaire renewal for bot") {
			told = true
		}
	}
	require.True(t, told)
	env.sweep(rnT0.Add(25 * time.Hour))
	require.Empty(t, env.index(t, rnBotID).Renewal.PendingRequestID)
}

func TestBotRenewalAttachment(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.sweep(rnT0)
	req := &botRequest{ID: "r1", RequesterID: "u_req", RenewBotUserID: rnBotID, Username: "svcbot", DisplayName: "Service Bot", OwnerUserID: "u_req"}
	env.api.On("GetUser", mock.Anything).Return(&model.User{Username: "someone"}, nil).Maybe()

	att := env.p.botApprovalAttachment(req, regularUser())
	require.Equal(t, "Bot questionnaire renewal", att.Title)
	require.Contains(t, cardField(att, "Why"), "no bot questionnaire on file")
	require.Contains(t, cardField(att, "Bot status"), "deactivated on")
	require.Equal(t, "not attached", cardField(att, "Questionnaire"))
	require.Contains(t, env.p.botCardHeader(req, false, false), "a bot questionnaire renewal needs review")
}

func TestListRenewableBots(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.addBot(t, rnFreshBot, currentAnswers(t))

	mine, err := env.p.listRenewableBots(regularUser())
	require.NoError(t, err)
	require.Len(t, mine, 1)
	require.Equal(t, rnBotID, mine[0].BotUserID)
	require.True(t, env.p.userHasRenewal("u_req"))

	others, err := env.p.listRenewableBots(&model.User{Id: rnOtherUser, Roles: "system_user"})
	require.NoError(t, err)
	require.Empty(t, others)

	admins, err := env.p.listRenewableBots(sysadmin("admin1"))
	require.NoError(t, err)
	require.Len(t, admins, 1)

	// Ownership moved in Mattermost, outside Request Hub: the new owner
	// sees it, even though the index row still names the old one.
	env.bots[rnBotID].OwnerId = rnOtherUser
	others, err = env.p.listRenewableBots(&model.User{Id: rnOtherUser, Roles: "system_user"})
	require.NoError(t, err)
	require.Len(t, others, 1)
	require.Equal(t, rnBotID, others[0].BotUserID)
}

func TestInventoryQuestionnaireStatus(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	const sha = "active"
	day := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC).UnixMilli()
	for _, tc := range []struct {
		name string
		e    botIndexEntry
		want string
	}{
		{"current", botIndexEntry{Questionnaire: &questionnaireAnswers{TemplateSHA256: sha}}, inventoryQuestionnaireCurrent},
		{"retired", botIndexEntry{RetiredAt: 1}, inventoryQuestionnaireRetired},
		{"not swept yet", botIndexEntry{}, inventoryRenewalDue},
		{"due", botIndexEntry{Renewal: &questionnaireRenewal{Deadline: day}}, "renewal due by 2027-01-02"},
		{"deactivated", botIndexEntry{Renewal: &questionnaireRenewal{DeactivatedAt: 1}}, inventoryRenewalDeactivated},
		{"overridden", botIndexEntry{Renewal: &questionnaireRenewal{DeactivatedAt: 1, AdminReactivated: true}}, inventoryRenewalAdminOverrode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, env.p.inventoryQuestionnaireStatus(tc.e, sha, 0))
		})
	}
	require.Equal(t, inventoryQuestionnaireUnknown, env.p.inventoryQuestionnaireStatus(botIndexEntry{}, "", 0))

	off := newRenewalEnv(t, false, 30)
	require.Equal(t, inventoryQuestionnaireNone, off.p.inventoryQuestionnaireStatus(botIndexEntry{}, sha, 0))
	require.Equal(t, inventoryQuestionnaireOlder, off.p.inventoryQuestionnaireStatus(botIndexEntry{Questionnaire: olderAnswers()}, sha, 0))
	require.Equal(t, inventoryRenewalDeactivated, off.p.inventoryQuestionnaireStatus(botIndexEntry{Renewal: &questionnaireRenewal{DeactivatedAt: 1}}, sha, 0),
		"a bot deactivated for its renewal stays shown as such")
}

func TestBuildBotInventory_DeletedBotIsNotDue(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.addBot(t, rnFreshBot, nil)
	delete(env.bots, rnFreshBot)
	env.api.On("GetTeam", mock.Anything).Return(nil, testAppErr("skip")).Maybe()
	env.api.On("GetChannel", mock.Anything).Return(nil, testAppErr("skip")).Maybe()

	rows, err := env.p.buildBotInventory(auditExportFilter{}, 1)
	require.NoError(t, err)
	status := map[string]string{}
	for _, r := range rows {
		status[r.BotID] = r.QuestionnaireStatus
	}
	require.Equal(t, inventoryRenewalDue, status[rnBotID])
	require.Equal(t, inventoryQuestionnaireDeleted, status[rnFreshBot])
}

func TestRenewalAuditEvents_NeverStartAHistory(t *testing.T) {
	events := []string{
		eventQuestionnaireRenewalDue, eventQuestionnaireRenewalReminded, eventQuestionnaireRenewalDeactivated,
		eventQuestionnaireRenewalOverridden, eventQuestionnaireRenewalReactivated,
	}
	for _, ev := range events {
		require.True(t, auditEventSpecs[ev].existingOnly, ev)
	}
}

func TestHandleBotQuestionnairePDF_Renewal(t *testing.T) {
	env := newRenewalEnv(t, true, 30)
	env.addBot(t, rnBotID, nil)
	env.api.On("GetTeam", "team1").Return(&model.Team{Id: "team1", DisplayName: "Ops"}, nil).Maybe()

	w := serveRaw(env.p, http.MethodGet, routeBotQuestionnairePDF+"?renew_bot_id="+rnBotID, "u_req", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "application/pdf", w.Header().Get("Content-Type"))
	f, err := readPDFForm(w.Body.Bytes())
	require.NoError(t, err)
	require.Equal(t, "svcbot", f.Values[qfBotUsername])
	require.Equal(t, "Posts CI results", f.Values[qfPurpose])
	require.Equal(t, "Ops", f.Values[qfHomeTeam])

	w = serveRaw(env.p, http.MethodGet, routeBotQuestionnairePDF+"?renew_bot_id="+rnBotID, rnOtherUser, nil)
	require.Equal(t, http.StatusBadRequest, w.Code)
}
