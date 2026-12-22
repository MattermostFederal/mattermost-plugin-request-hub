package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
	"github.com/pkg/errors"
)

// Questionnaire renewal. While the bot questionnaire is required, every
// live bot Request Hub created must have answered the active template:
// the exact version, by its SHA-256, so any change to the template (an
// upload, a reset, or a plugin upgrade that ships a new built-in PDF)
// makes every bot due. So is a bot with no questionnaire on file, which
// was approved before the questionnaire existed.
//
// The state lives on the bot's index row (questionnaireRenewal), written
// only through mutateBotIndex, so the deadline is stored once and survives
// restarts, later template changes and concurrent sweeps. A daily cluster
// job (and an immediate sweep when the template or the setting changes)
// flags due bots, DMs the owner and backup owner daily, and deactivates a
// bot left unrenewed past BotQuestionnaireRenewalDays. A renewal is a bot
// request with RenewBotUserID set: the same form upload, approval cards and
// two-step approval as a new bot. Approving it stores the new answers on
// the bot, clears the state and reactivates the bot if Request Hub
// deactivated it.

const (
	// renewalPendingKeyPrefix keys a renewal in the requester's pending
	// list by the bot it renews.
	renewalPendingKeyPrefix = "renew/"

	questionnaireRenewalJobKey    = "bot_questionnaire_renewals"
	questionnaireRenewalJobPeriod = 24 * time.Hour
	questionnaireRenewalMutexKey  = "bot_questionnaire_renewal_sweep"
	// renewalReminderGap is the least time between two reminders about
	// one bot: a day, less an hour, so a job that drifts still reminds
	// once a day.
	renewalReminderGap = 23 * time.Hour
	// renewalClaimLease is how long a renewal claim whose request isn't
	// stored yet still counts as a submit under way.
	renewalClaimLease = 5 * time.Minute

	renewalNotRequiredMsg = "Bot questionnaire renewals are only taken while the bot questionnaire is required."
	renewalUpToDateMsg    = "@%s already answers the current bot questionnaire, so it doesn't need a renewal."
	renewalNotAllowedMsg  = "Only the owner or backup owner of @%s, or a System Admin, can renew its questionnaire."
	renewalNotManagedMsg  = "That bot isn't managed by Request Hub, so its questionnaire can't be renewed here."
	renewalRetiredMsg     = "That bot has been retired."
	renewalGoneMsg        = "That bot no longer exists."
	renewalPendingMsg     = "@%s already has a questionnaire renewal waiting for review."
	renewalSupersededMsg  = "The bot questionnaire changed after this renewal was submitted, so its answers are to questions no longer asked. Deny this request instead; the owners of @%s can renew it against the current questionnaire."
	renewalHowTo          = "Open **Request Hub** and choose **Renew Bot Questionnaire**: download the current questionnaire, prefilled for the bot, fill it in and attach it. The renewal is approved like a new bot request."
)

// questionnaireRenewal is a bot's renewal state. Times are Unix millis.
type questionnaireRenewal struct {
	// TemplateSHA256 is the template version the bot must answer.
	TemplateSHA256 string `json:"template_sha256"`
	// DueSince is when the bot was first found out of date.
	DueSince int64 `json:"due_since"`
	// Deadline is when the bot is deactivated if not renewed; 0 never.
	// It is set once: later template changes neither move it nor reset it.
	Deadline int64 `json:"deadline,omitempty"`
	// LastNotifiedAt is when the owners were last sent a message. It is
	// written before the message is sent, so two servers never both send.
	LastNotifiedAt int64 `json:"last_notified_at,omitempty"`
	// DeactivatedAt is set only once Request Hub has deactivated the bot
	// for missing the deadline, so only those bots are reactivated.
	DeactivatedAt int64 `json:"deactivated_at,omitempty"`
	// DeactivatingAt is a deactivation claimed but not yet confirmed: set
	// before the bot is turned off, and moved to DeactivatedAt once it is.
	// A sweep that finds it set finishes the work, or retries it.
	DeactivatingAt int64 `json:"deactivating_at,omitempty"`
	// AdminReactivated marks a bot found active again after Request Hub
	// deactivated it: someone reactivated it on purpose, so it isn't
	// deactivated again until the renewal is resolved.
	AdminReactivated bool `json:"admin_reactivated,omitempty"`
	// PendingRequestID is the renewal waiting for review, if any.
	PendingRequestID string `json:"pending_request_id,omitempty"`
	// Renewed marks a renewal that was approved while Request Hub owed the
	// bot a reactivation it hasn't managed yet: the next sweep settles that
	// first, whatever template is active by then.
	Renewed bool `json:"renewed,omitempty"`
	// PendingSince is when PendingRequestID was claimed. Until the request
	// is stored, the claim stays live for renewalClaimLease.
	PendingSince int64 `json:"pending_since,omitempty"`
	// OwnerUserID is the bot's owner in Mattermost when last checked, who
	// renewal messages go to.
	OwnerUserID string `json:"owner_user_id,omitempty"`
}

// isRenewal reports whether r renews an existing bot's questionnaire
// rather than requesting a new bot.
func (r *botRequest) isRenewal() bool { return r.RenewBotUserID != "" }

// exemptFromPendingCap reports whether a pending entry is left out of the
// per-user limit: a renewal is, so a user at the limit can still save
// their bot from being deactivated.
func exemptFromPendingCap(kind string, e pendingEntry) bool {
	return kind == pendingKindBot && strings.HasPrefix(e.Key, renewalPendingKeyPrefix)
}

// questionnaireOutOfDate reports whether a live bot's questionnaire
// answers a template other than the active one, or there is none.
func questionnaireOutOfDate(e botIndexEntry, activeSHA string) bool {
	return e.RetiredAt == 0 && (e.Questionnaire == nil || e.Questionnaire.TemplateSHA256 != activeSHA)
}

// keptWhileOff reports whether e's renewal outlives turning the
// questionnaire requirement off: Request Hub deactivated the bot, so its
// owners must still be able to renew it to get it back.
func keptWhileOff(e botIndexEntry) bool {
	return owesReactivation(e.Renewal)
}

// owesReactivation reports whether Request Hub turned the bot off for its
// renewal, or may have (a deactivation claimed but not confirmed): once the
// questionnaire is renewed, Request Hub owes it a reactivation, and keeps
// this state until that is done.
func owesReactivation(r *questionnaireRenewal) bool {
	return r != nil && ((r.DeactivatedAt != 0 && !r.AdminReactivated) || r.DeactivatingAt != 0)
}

// remainingClaim is what is left of r when its deadline, reminders and
// deactivation are cleared: a renewal claim still live, which must outlive
// them (DueSince 0 marks the rest as unset), or nothing.
func (p *Plugin) remainingClaim(r *questionnaireRenewal, now int64) *questionnaireRenewal {
	if !p.renewalPendingLive(r, now) {
		return nil
	}
	return &questionnaireRenewal{PendingRequestID: r.PendingRequestID, PendingSince: r.PendingSince}
}

// sameRenewal reports whether a and b hold the same state.
func sameRenewal(a, b *questionnaireRenewal) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// renewalOpen reports whether e can be renewed now: while the
// questionnaire is required, any out-of-date bot; while it isn't, only one
// whose renewal was kept when it was turned off.
func renewalOpen(e botIndexEntry, activeSHA string, required bool) bool {
	return questionnaireOutOfDate(e, activeSHA) && (required || keptWhileOff(e))
}

// renewalReason says why a bot must renew, for messages and cards.
func renewalReason(e botIndexEntry) string {
	if e.Questionnaire == nil {
		return "it has no bot questionnaire on file (it was approved before the questionnaire was required)"
	}
	name := e.Questionnaire.Template
	if name == "" {
		name = "the bot questionnaire"
	}
	return fmt.Sprintf("its questionnaire answers an older version of %s (sha256 %s), and the template has changed since", name, shortHash(e.Questionnaire.TemplateSHA256))
}

// newRenewal is the state of a bot found due at now: its deadline is
// graceDays away, or none when graceDays is 0.
func newRenewal(sha string, now int64, graceDays int) *questionnaireRenewal {
	r := &questionnaireRenewal{TemplateSHA256: sha, DueSince: now}
	if graceDays > 0 {
		r.Deadline = now + int64(graceDays)*24*time.Hour.Milliseconds()
	}
	return r
}

// errRenewalUnchanged ends a mutateBotIndex callback that has nothing to
// write.
var errRenewalUnchanged = errors.New("renewal unchanged")

// mutateRenewal is mutateBotIndex for renewal state: fn returning
// errRenewalUnchanged writes nothing and is not an error.
func (p *Plugin) mutateRenewal(botUserID string, fn func(*botIndexEntry) error) error {
	err := p.mutateBotIndex(botUserID, fn)
	if errors.Is(err, errRenewalUnchanged) {
		return nil
	}
	return err
}

// renewalPendingLive reports whether r's renewal request still waits for
// review: it is stored and not past the request expiry, or it was claimed
// less than renewalClaimLease ago and its submit is still storing it. A
// lookup failure counts as live, so a bot is never deactivated, nor a
// second renewal accepted, on a read that failed.
func (p *Plugin) renewalPendingLive(r *questionnaireRenewal, now int64) bool {
	if r == nil || r.PendingRequestID == "" {
		return false
	}
	req, _, err := p.loadBotRequest(r.PendingRequestID)
	if err != nil {
		p.API.LogWarn("failed to load a bot questionnaire renewal", "request_id", r.PendingRequestID, "error", err.Error())
		return true
	}
	if req == nil {
		return r.PendingSince != 0 && now-r.PendingSince < renewalClaimLease.Milliseconds()
	}
	return !requestExpired(req.CreatedAt, p.getConfiguration().ExpiryDays(), now)
}

// startQuestionnaireRenewalJob schedules the daily sweep. The cluster job
// runs it on one server at a time, and first right after activation, so a
// plugin upgrade that changes the built-in template is noticed at once.
func (p *Plugin) startQuestionnaireRenewalJob() {
	job, err := cluster.Schedule(p.API, questionnaireRenewalJobKey, cluster.MakeWaitForInterval(questionnaireRenewalJobPeriod), func() {
		defer p.logRecoveredPanic("bot questionnaire renewals")
		p.sweepQuestionnaireRenewals(time.Now())
	})
	if err != nil {
		p.API.LogError("failed to schedule bot questionnaire renewals", "error", err.Error())
		return
	}
	p.renewalJob = job
}

func (p *Plugin) stopQuestionnaireRenewalJob() {
	if p.renewalJob == nil {
		return
	}
	if err := p.renewalJob.Close(); err != nil {
		p.API.LogWarn("failed to stop bot questionnaire renewals", "error", err.Error())
	}
	p.renewalJob = nil
}

// kickQuestionnaireRenewals runs a sweep now, in the background: after
// the template changes, or the questionnaire becomes required or not.
func (p *Plugin) kickQuestionnaireRenewals() {
	go func() {
		defer p.logRecoveredPanic("bot questionnaire renewals")
		p.sweepQuestionnaireRenewals(time.Now())
	}()
}

// sweepQuestionnaireRenewals holds the cluster-wide sweep lock, so the
// daily job and a sweep kicked off by a template change never run at once.
// Every write is a compare-and-set besides, so the lock is not what keeps
// the state right.
func (p *Plugin) sweepQuestionnaireRenewals(now time.Time) {
	mu, err := cluster.NewMutex(p.API, questionnaireRenewalMutexKey)
	if err != nil {
		p.API.LogError("failed to create the bot questionnaire renewal lock", "error", err.Error())
		return
	}
	mu.Lock()
	defer mu.Unlock()
	p.sweepQuestionnaireRenewalsLocked(now)
}

func (p *Plugin) sweepQuestionnaireRenewalsLocked(now time.Time) {
	c := p.getConfiguration()
	entries, err := p.listBotIndex()
	if err != nil {
		p.API.LogError("failed to list bots for questionnaire renewals", "error", err.Error())
		return
	}
	if !c.QuestionnaireRequired() {
		var activeSHA string
		if tmpl, tmplErr := p.activeQuestionnaireTemplate(); tmplErr == nil {
			activeSHA = tmpl.SHA256
		}
		for _, e := range entries {
			switch {
			case e.Renewal == nil:
			case e.Renewal.Renewed:
				p.settleReactivation(e, true)
			case activeSHA != "" && !questionnaireOutOfDate(e, activeSHA):
				// Renewed: clear it, finishing a reactivation still owed.
				p.closeRenewal(e.BotUserID, activeSHA)
			case e.Renewal.DeactivatingAt != 0:
				p.resolveDeactivationWhileOff(e)
			case !keptWhileOff(e):
				p.clearRenewalWhileOff(e.BotUserID)
			}
		}
		return
	}
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		p.API.LogError("failed to load the bot questionnaire template for renewals", "error", err.Error())
		return
	}
	for _, e := range entries {
		p.sweepRenewal(e, tmpl, c.QuestionnaireRenewalDays(), now.UnixMilli())
	}
}

// clearRenewalWhileOff drops a bot's renewal state when the questionnaire
// is no longer required, so requiring it again starts a fresh grace period
// rather than a deadline that has long passed. A bot Request Hub already
// deactivated keeps its state: it stays off until a renewal is approved
// or an admin reactivates it, since reactivating it unasked would surprise
// whoever reviews bots.
func (p *Plugin) clearRenewalWhileOff(botUserID string) {
	if err := p.mutateRenewal(botUserID, func(cur *botIndexEntry) error {
		if cur == nil || cur.Renewal == nil || keptWhileOff(*cur) {
			return errRenewalUnchanged
		}
		left := p.remainingClaim(cur.Renewal, model.GetMillis())
		if sameRenewal(left, cur.Renewal) {
			return errRenewalUnchanged
		}
		cur.Renewal = left
		return nil
	}); err != nil {
		p.API.LogWarn("failed to clear a bot questionnaire renewal", "bot_user_id", botUserID, "error", err.Error())
	}
}

// resolveDeactivationWhileOff settles a deactivation that was claimed but
// not confirmed before the requirement was turned off: a bot that did get
// turned off stays off (and its owners are told), one that didn't is left
// alone and its renewal dropped, as for any bot while it isn't required.
func (p *Plugin) resolveDeactivationWhileOff(e botIndexEntry) {
	bot, appErr := p.API.GetBot(e.BotUserID, true)
	if appErr != nil {
		if !isNotFound(appErr) {
			p.API.LogWarn("failed to load a bot for questionnaire renewal", "bot_user_id", e.BotUserID, "error", appErr.Error())
			return
		}
		p.dropRenewal(e.BotUserID)
		return
	}
	stamp := e.Renewal.DeactivatingAt
	turnedOff := bot.DeleteAt != 0
	var settled botIndexEntry
	if err := p.mutateRenewal(e.BotUserID, func(cur *botIndexEntry) error {
		if cur == nil || cur.Renewal == nil || cur.Renewal.DeactivatingAt != stamp {
			return errRenewalUnchanged
		}
		copied := *cur.Renewal
		copied.DeactivatingAt = 0
		switch {
		case turnedOff:
			copied.DeactivatedAt = stamp
			cur.Renewal = &copied
		case copied.DeactivatedAt == 0:
			cur.Renewal = p.remainingClaim(&copied, model.GetMillis())
		default:
			cur.Renewal = &copied
		}
		settled = *cur
		return nil
	}); err != nil {
		p.API.LogWarn("failed to settle a bot questionnaire renewal deactivation", "bot_user_id", e.BotUserID, "error", err.Error())
		return
	}
	if turnedOff && settled.BotUserID != "" {
		p.announceDeactivation(settled, bot.Username)
	}
}

// renewalAction is what one sweep decided to do about one bot, once its
// state was written.
type renewalAction struct {
	newlyDue     bool
	changedAgain bool
	remind       bool
	deactivate   bool
	finalized    bool
	overridden   bool
	activeSHA    string
	entry        botIndexEntry
}

// sweepRenewal brings one bot's renewal state up to date at now (millis).
func (p *Plugin) sweepRenewal(e botIndexEntry, tmpl *questionnaireTemplate, graceDays int, now int64) {
	if e.Renewal != nil && e.Renewal.Renewed {
		// An approved renewal still owed a reactivation: settle that before
		// the active template, which may have changed since, is applied.
		if p.settleReactivation(e, true) != "" {
			return
		}
		fresh, err := p.loadBotIndex(e.BotUserID)
		if err != nil || fresh == nil {
			return
		}
		e = *fresh
	}
	if !questionnaireOutOfDate(e, tmpl.SHA256) {
		if e.Renewal != nil {
			p.closeRenewal(e.BotUserID, tmpl.SHA256)
		}
		return
	}
	bot, appErr := p.API.GetBot(e.BotUserID, true)
	if appErr != nil {
		if isNotFound(appErr) {
			if e.Renewal != nil {
				p.dropRenewal(e.BotUserID)
			}
			return
		}
		// Unknown state: do nothing, least of all deactivate.
		p.API.LogWarn("failed to load a bot for questionnaire renewal", "bot_user_id", e.BotUserID, "error", appErr.Error())
		return
	}
	active := bot.DeleteAt == 0
	ownerID := strings.TrimSpace(bot.OwnerId)
	if ownerID == "" {
		ownerID = botIndexOwner(e)
	}

	var act renewalAction
	err := p.mutateRenewal(e.BotUserID, func(cur *botIndexEntry) error {
		act = renewalAction{activeSHA: tmpl.SHA256}
		if cur == nil || !questionnaireOutOfDate(*cur, tmpl.SHA256) {
			return errRenewalUnchanged
		}
		var before questionnaireRenewal
		r := cur.Renewal
		if r == nil || r.DueSince == 0 {
			fresh := newRenewal(tmpl.SHA256, now, graceDays)
			if r != nil {
				fresh.PendingRequestID, fresh.PendingSince = r.PendingRequestID, r.PendingSince
			}
			r = fresh
			act.newlyDue = true
		} else {
			before = *r
			copied := *r
			r = &copied
			if r.TemplateSHA256 != tmpl.SHA256 {
				// The deadline stays: repeated uploads neither extend
				// nor shorten it.
				r.TemplateSHA256 = tmpl.SHA256
				act.changedAgain = true
			}
		}
		r.OwnerUserID = ownerID
		pending := p.renewalPendingLive(r, now)
		if !pending {
			r.PendingRequestID, r.PendingSince = "", 0
		}
		// Read now, not when the sweep started: turning the requirement
		// off, or the renewal period to 0, stops a sweep already under way
		// from deactivating bots.
		live := p.getConfiguration()
		required, enforced := live.QuestionnaireRequired(), live.QuestionnaireRenewalDays() > 0
		if r.Deadline == 0 && enforced && !act.newlyDue {
			// Found due while the period was 0: the deadline starts now.
			r.Deadline = now + int64(live.QuestionnaireRenewalDays())*24*time.Hour.Milliseconds()
		}
		switch {
		case r.DeactivatingAt != 0 && !active:
			// Turned off by a sweep that stopped before recording it.
			r.DeactivatedAt, r.DeactivatingAt = r.DeactivatingAt, 0
			act.finalized = true
		case r.DeactivatingAt != 0 && (pending || !required || !enforced):
			// Never turned off, and now it shouldn't be.
			r.DeactivatingAt = 0
		case r.DeactivatingAt != 0:
			// A deactivation that didn't finish: try it again.
			act.deactivate = true
		case !active && r.DeactivatedAt == 0:
			// Turned off by someone else: no reminders about a bot that
			// isn't running. The deadline still holds if it comes back.
		case !active:
			// Request Hub turned it off; the owners were told then.
		case r.DeactivatedAt != 0 && !r.AdminReactivated:
			r.AdminReactivated = true
			act.overridden = true
		case !required:
		case pending:
			// Under review: no reminders, and no deactivation.
		case enforced && r.Deadline != 0 && now >= r.Deadline && r.DeactivatedAt == 0:
			// Claimed here, confirmed once the bot is off.
			r.DeactivatingAt = now
			r.LastNotifiedAt = now
			act.deactivate = true
		case act.newlyDue || act.changedAgain || now-r.LastNotifiedAt >= renewalReminderGap.Milliseconds():
			r.LastNotifiedAt = now
			act.remind = true
		}
		if !act.newlyDue && !act.deactivate && *r == before {
			return errRenewalUnchanged
		}
		cur.Renewal = r
		act.entry = *cur
		return nil
	})
	if err != nil {
		p.API.LogWarn("failed to update a bot questionnaire renewal", "bot_user_id", e.BotUserID, "error", err.Error())
		return
	}
	p.carryOutRenewal(act, bot.Username)
}

// carryOutRenewal does what sweepRenewal decided and recorded.
func (p *Plugin) carryOutRenewal(act renewalAction, botUsername string) {
	e := act.entry
	if e.BotUserID == "" {
		return
	}
	if botUsername == "" {
		botUsername = e.Username
	}
	r := e.Renewal
	switch {
	case act.deactivate:
		stamp := r.DeactivatingAt
		if !p.stillDeactivating(e.BotUserID, stamp) {
			p.abandonDeactivation(e.BotUserID, stamp)
			return
		}
		if _, appErr := p.API.UpdateBotActive(e.BotUserID, false); appErr != nil {
			p.API.LogError("failed to deactivate a bot whose questionnaire renewal is overdue", "bot_user_id", e.BotUserID, "error", appErr.Error())
			p.abandonDeactivation(e.BotUserID, stamp)
			return
		}
		p.finishDeactivation(e.BotUserID, stamp, act.activeSHA, botUsername)
	case act.finalized:
		p.announceDeactivation(e, botUsername)
	case act.overridden:
		p.auditRenewal(e, eventQuestionnaireRenewalOverridden, fmt.Sprintf("Bot @%s was reactivated outside Request Hub while its questionnaire renewal is overdue; it won't be deactivated again until the renewal is resolved", botUsername))
	case act.remind:
		lead := "Reminder: bot **@%s** needs its bot questionnaire renewed, because %s."
		event := eventQuestionnaireRenewalReminded
		switch {
		case act.newlyDue:
			lead = "Bot **@%s** needs its bot questionnaire renewed, because %s."
			event = eventQuestionnaireRenewalDue
		case act.changedAgain:
			lead = "The bot questionnaire changed again. Bot **@%s** needs its questionnaire renewed, because %s."
			event = eventQuestionnaireRenewalDue
		}
		msg := fmt.Sprintf(lead, botUsername, renewalReason(e)) + " " + renewalHowTo + renewalDeadlineSentence(r, botUsername)
		p.notifyRenewal(e, msg)
		p.auditRenewal(e, event, fmt.Sprintf("Asked the owners of bot @%s to renew its questionnaire%s", botUsername, renewalDeadlineNote(r)))
	case act.newlyDue:
		// Due, but not running: recorded without a message.
		p.auditRenewal(e, eventQuestionnaireRenewalDue, fmt.Sprintf("Bot @%s is due to renew its questionnaire%s", botUsername, renewalDeadlineNote(r)))
	}
}

func renewalDeadlineSentence(r *questionnaireRenewal, botUsername string) string {
	if r == nil || r.Deadline == 0 {
		return ""
	}
	return fmt.Sprintf(" If it isn't renewed by %s, @%s will be deactivated until a renewal is approved.", tokenExpiryDate(r.Deadline), botUsername)
}

func renewalDeadlineNote(r *questionnaireRenewal) string {
	if r == nil || r.Deadline == 0 {
		return ""
	}
	return " by " + formatDay(r.Deadline)
}

func (p *Plugin) auditRenewal(e botIndexEntry, event, note string) {
	detail := map[string]any{"bot_user_id": e.BotUserID}
	if r := e.Renewal; r != nil {
		detail["template_sha256"] = r.TemplateSHA256
		detail["due_since"] = r.DueSince
		detail["deadline"] = r.Deadline
	}
	p.recordEvent(auditEntry{
		Event: event, Kind: pendingKindBot, RequestID: e.RequestID, RequesterID: e.RequesterID,
		Note: note, Detail: detail,
	})
}

// closeRenewal clears the state of a bot whose questionnaire is up to
// date or that was retired, and reactivates it if Request Hub deactivated
// it (a renewal approved on a server whose reactivation failed, say).
func (p *Plugin) closeRenewal(botUserID, activeSHA string) {
	cur, err := p.loadBotIndex(botUserID)
	if err != nil || cur == nil || cur.Renewal == nil || questionnaireOutOfDate(*cur, activeSHA) {
		return
	}
	if owesReactivation(cur.Renewal) && cur.RetiredAt == 0 {
		// Sweeps don't overlap, so no deactivation is under way.
		p.settleReactivation(*cur, true)
		return
	}
	if err := p.mutateRenewal(botUserID, func(cur *botIndexEntry) error {
		if cur == nil || cur.Renewal == nil || (owesReactivation(cur.Renewal) && cur.RetiredAt == 0) || questionnaireOutOfDate(*cur, activeSHA) {
			return errRenewalUnchanged
		}
		left := p.remainingClaim(cur.Renewal, model.GetMillis())
		if sameRenewal(left, cur.Renewal) {
			return errRenewalUnchanged
		}
		cur.Renewal = left
		return nil
	}); err != nil {
		p.API.LogWarn("failed to clear a bot questionnaire renewal", "bot_user_id", botUserID, "error", err.Error())
	}
}

// settleReactivation turns back on a bot Request Hub deactivated, now that
// it needs no renewal, and only then clears its renewal state. Until it
// succeeds, that state (a reactivation owed on a renewed bot) is what tells
// the next sweep to try again. Outside a sweep, a deactivation claim still
// under way is left for the sweep that made it to settle, since the bot
// may be turned off after this turns it on. It reports a problem, or "".
func (p *Plugin) settleReactivation(e botIndexEntry, inSweep bool) string {
	deactivated, deactivating := e.Renewal.DeactivatedAt, e.Renewal.DeactivatingAt
	if e.RetiredAt == 0 && owesReactivation(e.Renewal) {
		if problem := p.reactivateRenewedBot(e); problem != "" {
			return problem
		}
	}
	if deactivating != 0 && !inSweep {
		return ""
	}
	if err := p.mutateRenewal(e.BotUserID, func(cur *botIndexEntry) error {
		if cur == nil || cur.Renewal == nil || cur.Renewal.DeactivatedAt != deactivated || cur.Renewal.DeactivatingAt != deactivating {
			return errRenewalUnchanged
		}
		// A template changed since starts a fresh grace period; a renewal
		// submitted meanwhile keeps its claim.
		cur.Renewal = p.remainingClaim(cur.Renewal, model.GetMillis())
		return nil
	}); err != nil {
		p.API.LogWarn("failed to clear a settled bot questionnaire renewal", "bot_user_id", e.BotUserID, "error", err.Error())
	}
	return ""
}

// dropRenewal clears the state of a bot that no longer exists.
func (p *Plugin) dropRenewal(botUserID string) {
	if err := p.mutateRenewal(botUserID, func(cur *botIndexEntry) error {
		if cur == nil || cur.Renewal == nil {
			return errRenewalUnchanged
		}
		cur.Renewal = nil
		return nil
	}); err != nil {
		p.API.LogWarn("failed to clear a bot questionnaire renewal", "bot_user_id", botUserID, "error", err.Error())
	}
}

// reactivateRenewedBot turns back on a bot Request Hub deactivated for an
// overdue renewal, once its questionnaire is up to date. It reports a
// problem to show, or "".
func (p *Plugin) reactivateRenewedBot(e botIndexEntry) string {
	bot, appErr := p.API.GetBot(e.BotUserID, true)
	if appErr != nil || bot == nil {
		if appErr != nil && !isNotFound(appErr) {
			p.API.LogError("failed to load a renewed bot", "bot_user_id", e.BotUserID, "error", appErr.Error())
			return "the bot could not be reactivated; a System Admin can reactivate it under Integrations > Bot Accounts"
		}
		return ""
	}
	if bot.DeleteAt == 0 {
		return ""
	}
	if _, appErr := p.API.UpdateBotActive(e.BotUserID, true); appErr != nil {
		p.API.LogError("failed to reactivate a renewed bot", "bot_user_id", e.BotUserID, "error", appErr.Error())
		return "the bot could not be reactivated; a System Admin can reactivate it under Integrations > Bot Accounts"
	}
	p.auditRenewal(e, eventQuestionnaireRenewalReactivated, fmt.Sprintf("Reactivated bot @%s: its questionnaire is up to date", bot.Username))
	return ""
}

// stillDeactivating re-checks, right before a bot is turned off, what may
// have changed since the sweep claimed its deactivation: the requirement
// and the renewal period are still on, and no renewal was submitted for
// it meanwhile.
func (p *Plugin) stillDeactivating(botUserID string, stamp int64) bool {
	c := p.getConfiguration()
	if !c.QuestionnaireRequired() || c.QuestionnaireRenewalDays() == 0 {
		return false
	}
	cur, err := p.loadBotIndex(botUserID)
	if err != nil || cur == nil || cur.Renewal == nil || cur.Renewal.DeactivatingAt != stamp {
		return false
	}
	return !p.renewalPendingLive(cur.Renewal, model.GetMillis())
}

// abandonDeactivation drops a deactivation claim that wasn't carried out,
// so the bot isn't taken for one an admin reactivated. If this write fails
// the next sweep finds the claim and retries, or drops it.
func (p *Plugin) abandonDeactivation(botUserID string, stamp int64) {
	if err := p.mutateRenewal(botUserID, func(cur *botIndexEntry) error {
		if cur == nil || cur.Renewal == nil || cur.Renewal.DeactivatingAt != stamp {
			return errRenewalUnchanged
		}
		copied := *cur.Renewal
		copied.DeactivatingAt = 0
		cur.Renewal = &copied
		return nil
	}); err != nil {
		p.API.LogWarn("failed to drop a bot questionnaire renewal deactivation claim", "bot_user_id", botUserID, "error", err.Error())
	}
}

// finishDeactivation records a bot turned off for its overdue renewal and
// tells its owners. A renewal approved while it was being turned off kept
// the claim (approval never clears a claim it didn't see through), so the
// bot is turned back on here; if that or the write fails, the claim is
// still there for the next sweep.
func (p *Plugin) finishDeactivation(botUserID string, stamp int64, activeSHA, botUsername string) {
	var done, renewed bool
	var cur botIndexEntry
	err := p.mutateRenewal(botUserID, func(c *botIndexEntry) error {
		done, renewed = false, false
		if c == nil || c.Renewal == nil || c.Renewal.DeactivatingAt != stamp {
			return errRenewalUnchanged
		}
		if c.RetiredAt == 0 && (c.Renewal.Renewed || !questionnaireOutOfDate(*c, activeSHA)) {
			renewed, cur = true, *c
			return errRenewalUnchanged
		}
		copied := *c.Renewal
		copied.DeactivatedAt, copied.DeactivatingAt = stamp, 0
		c.Renewal = &copied
		done, cur = c.RetiredAt == 0, *c
		return nil
	})
	switch {
	case err != nil:
		p.API.LogWarn("failed to record a bot questionnaire renewal deactivation; the next sweep finishes it", "bot_user_id", botUserID, "error", err.Error())
	case renewed:
		p.API.LogInfo("a bot questionnaire renewal was approved while the bot was being deactivated; reactivating it", "bot_user_id", botUserID)
		if problem := p.settleReactivation(cur, true); problem != "" {
			p.API.LogError("failed to reactivate a renewed bot; the next sweep tries again", "bot_user_id", botUserID)
		}
	case done:
		p.announceDeactivation(cur, botUsername)
	}
}

// announceDeactivation tells a bot's owners, and the audit trail, that
// Request Hub turned it off for its overdue renewal.
func (p *Plugin) announceDeactivation(e botIndexEntry, botUsername string) {
	if botUsername == "" {
		botUsername = e.Username
	}
	r := e.Renewal
	p.notifyRenewal(e, fmt.Sprintf("Bot **@%s** has been deactivated, because its bot questionnaire wasn't renewed by %s: %s. %s Approving the renewal reactivates the bot.",
		botUsername, tokenExpiryDate(r.Deadline), renewalReason(e), renewalHowTo))
	p.auditRenewal(e, eventQuestionnaireRenewalDeactivated, fmt.Sprintf("Deactivated bot @%s: its questionnaire renewal was due by %s", botUsername, formatDay(r.Deadline)))
}

// renewalRecipients are who hears about a bot's renewal: its owner and
// backup owner with active accounts, else every active System Admin.
func (p *Plugin) renewalRecipients(e botIndexEntry) (ids []string, admins bool) {
	seen := map[string]bool{}
	owner := botIndexOwner(e)
	if e.Renewal != nil && e.Renewal.OwnerUserID != "" {
		owner = e.Renewal.OwnerUserID
	}
	for _, id := range []string{owner, e.BackupOwnerUserID} {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if u, appErr := p.API.GetUser(id); appErr == nil && u != nil && u.DeleteAt == 0 && !u.IsBot {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		return ids, false
	}
	users, appErr := p.API.GetUsers(&model.UserGetOptions{Role: model.SystemAdminRoleId, Active: true, Page: 0, PerPage: 100})
	if appErr != nil {
		p.API.LogWarn("failed to list System Admins for a bot questionnaire renewal", "error", appErr.Error())
		return nil, true
	}
	for _, u := range users {
		ids = append(ids, u.Id)
	}
	return ids, true
}

// notifyRenewal DMs a renewal message to the bot's owners.
func (p *Plugin) notifyRenewal(e botIndexEntry, message string) {
	ids, admins := p.renewalRecipients(e)
	if admins {
		message += fmt.Sprintf("\n\nYou're getting this because neither the owner nor the backup owner of @%s has an active account.", e.Username)
	}
	for _, id := range ids {
		channel, appErr := p.API.GetDirectChannel(id, p.botUserID)
		if appErr != nil {
			p.API.LogWarn("failed to open DM for a bot questionnaire renewal", "user_id", id, "error", appErr.Error())
			continue
		}
		if _, appErr := p.API.CreatePost(&model.Post{UserId: p.botUserID, ChannelId: channel.Id, Message: message}); appErr != nil {
			p.API.LogWarn("failed to send a bot questionnaire renewal message", "user_id", id, "error", appErr.Error())
		}
	}
}

// errRenewalLookup is a failed read while checking who may renew a bot.
var errRenewalLookup = errors.New("could not check that bot; try again")

// checkCanRenew reports whether user may renew e's questionnaire: its
// owner in Mattermost, its backup owner, or a System Admin. It returns the
// bot's owner. errBotGone or errRenewalLookup say the check couldn't be
// made.
func (p *Plugin) checkCanRenew(user *model.User, e botIndexEntry) (ownerID string, allowed bool, err error) {
	ownerID, err = p.liveBotOwnerID(e.BotUserID, botIndexOwner(e))
	if errors.Is(err, errBotGone) {
		return "", false, errBotGone
	}
	if err != nil {
		p.API.LogWarn("failed to load a bot for questionnaire renewal", "bot_user_id", e.BotUserID, "error", err.Error())
		return "", false, errRenewalLookup
	}
	allowed = user.IsSystemAdmin() || user.Id == ownerID || (e.BackupOwnerUserID != "" && user.Id == e.BackupOwnerUserID)
	return ownerID, allowed, nil
}

// loadRenewableBot loads the bot userID wants to renew, refusing what
// can't be renewed by them.
func (p *Plugin) loadRenewableBot(user *model.User, botUserID string) (*botIndexEntry, string, error) {
	botUserID = strings.TrimSpace(botUserID)
	if !model.IsValidId(botUserID) {
		return nil, "", errors.New("Pick a bot to renew.")
	}
	index, err := p.loadBotIndex(botUserID)
	if err != nil {
		p.API.LogWarn("failed to load bot index for questionnaire renewal", "bot_user_id", botUserID, "error", err.Error())
		return nil, "", errRenewalLookup
	}
	if index == nil {
		return nil, "", errors.New(renewalNotManagedMsg)
	}
	if index.RetiredAt != 0 {
		return nil, "", errors.New(renewalRetiredMsg)
	}
	ownerID, allowed, err := p.checkCanRenew(user, *index)
	if errors.Is(err, errBotGone) {
		return nil, "", errors.New(renewalGoneMsg)
	}
	if err != nil {
		return nil, "", err
	}
	if !allowed {
		return nil, "", errors.Errorf(renewalNotAllowedMsg, index.Username)
	}
	return index, ownerID, nil
}

// submitBotRenewalRequest sends a bot's renewed questionnaire for two-step
// approval. It doesn't need bot requests to be turned on: an owner must
// always be able to keep their bot from being deactivated.
func (p *Plugin) submitBotRenewalRequest(requesterID, botUserID, questionnaireID string) (submitted string, submitErr error) {
	sa := p.startSubmitAudit(pendingKindBot, requesterID)
	defer sa.done(&submitErr)

	required := p.getConfiguration().QuestionnaireRequired()
	requester, appErr := p.API.GetUser(requesterID)
	if appErr != nil || requester == nil {
		return "", errors.New("could not load your account; try again")
	}
	index, ownerID, err := p.loadRenewableBot(requester, botUserID)
	if err != nil {
		return "", err
	}
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		p.API.LogError("failed to load the bot questionnaire template", "user_id", requesterID, "error", err.Error())
		return "", errors.New("Could not check the attached questionnaire; try again.")
	}
	if !renewalOpen(*index, tmpl.SHA256, required) {
		if !required {
			return "", errors.New(renewalNotRequiredMsg)
		}
		return "", errors.Errorf(renewalUpToDateMsg, index.Username)
	}
	questionnaire, err := p.questionnaireForSubmit(requesterID, questionnaireID, index.Username)
	if err != nil {
		return "", err
	}
	if questionnaire == nil {
		return "", errors.New(botQuestionnaireRequiredMsg)
	}

	// Claim the bot for this renewal, so its owner and backup owner can't
	// both send one. A claim whose request is gone (denied, withdrawn,
	// expired) is taken over.
	now := model.GetMillis()
	req := &botRequest{
		ID:                model.NewId(),
		RequesterID:       requesterID,
		RenewBotUserID:    index.BotUserID,
		Username:          index.Username,
		DisplayName:       index.DisplayName,
		Description:       index.Purpose,
		OwnerUserID:       ownerID,
		BackupOwnerUserID: index.BackupOwnerUserID,
		Purpose:           index.Purpose,
		PrivilegeLevel:    index.PrivilegeLevel,
		MMPrivilege:       mmPrivilegeMemberUserOnly,
		DataIngestion:     index.DataIngestion,
		HomeTeamID:        index.HomeTeamID,
		HomeChannelID:     index.HomeChannelID,
		Questionnaire:     questionnaire.Answers,
		CreatedAt:         now,
	}
	req.fillFromQuestionnaire()
	graceDays := p.getConfiguration().QuestionnaireRenewalDays()
	if err := p.mutateBotIndex(index.BotUserID, func(cur *botIndexEntry) error {
		if cur == nil {
			return errors.New(renewalNotManagedMsg)
		}
		if cur.RetiredAt != 0 {
			return errors.New(renewalRetiredMsg)
		}
		if !renewalOpen(*cur, tmpl.SHA256, required) {
			return errors.New(renewalNotRequiredMsg)
		}
		r := cur.Renewal
		if r == nil || r.DueSince == 0 {
			// Not swept yet: due now, with the deadline it would get.
			fresh := newRenewal(tmpl.SHA256, now, graceDays)
			if r != nil {
				fresh.PendingRequestID, fresh.PendingSince = r.PendingRequestID, r.PendingSince
			}
			r = fresh
		} else {
			copied := *r
			r = &copied
		}
		if p.renewalPendingLive(r, now) {
			return errors.Errorf(renewalPendingMsg, cur.Username)
		}
		r.PendingRequestID, r.PendingSince = req.ID, now
		cur.Renewal = r
		return nil
	}); err != nil {
		return "", err
	}
	if err := p.queueBotRequest(sa, req, requester, nil, questionnaire, nil); err != nil {
		p.releaseRenewalClaim(index.BotUserID, req.ID)
		return "", err
	}
	msg := fmt.Sprintf("Your questionnaire renewal for bot @%s has been submitted for approval. It needs a security approval and a system approval. You'll be notified as each step completes.", index.Username)
	if index.Renewal != nil && index.Renewal.DeactivatedAt != 0 {
		msg += " The bot is reactivated once the renewal is approved."
	}
	return msg, nil
}

// releaseRenewalClaim drops requestID's claim on a bot after its renewal
// could not be sent.
func (p *Plugin) releaseRenewalClaim(botUserID, requestID string) {
	if err := p.mutateRenewal(botUserID, func(cur *botIndexEntry) error {
		if cur == nil || cur.Renewal == nil || cur.Renewal.PendingRequestID != requestID {
			return errRenewalUnchanged
		}
		copied := *cur.Renewal
		copied.PendingRequestID, copied.PendingSince = "", 0
		cur.Renewal = &copied
		return nil
	}); err != nil {
		p.API.LogWarn("failed to release a bot questionnaire renewal claim", "bot_user_id", botUserID, "error", err.Error())
	}
}

// botRenewalBlocker re-checks a renewal before either approval step: the
// requester can still renew the bot, and the bot is still there.
func (p *Plugin) botRenewalBlocker(req *botRequest, requester *model.User, requesterErr *model.AppError) string {
	if msg := p.requesterBlocker(req.RequesterID, requester, requesterErr); msg != "" {
		return msg
	}
	index, err := p.loadBotIndex(req.RenewBotUserID)
	if err != nil {
		return approvalCheckRetryText
	}
	if index == nil || index.RetiredAt != 0 {
		return fmt.Sprintf("Bot @%s has been retired or is no longer managed by Request Hub. Deny this request instead.", req.Username)
	}
	_, allowed, err := p.checkCanRenew(requester, *index)
	switch {
	case errors.Is(err, errBotGone):
		return fmt.Sprintf("Bot @%s no longer exists. Deny this request instead.", req.Username)
	case err != nil:
		return approvalCheckRetryText
	case !allowed:
		return fmt.Sprintf("@%s is no longer the owner or backup owner of bot @%s. Deny this request instead.", requester.Username, req.Username)
	}
	// The questions may have changed while it waited: answers to the old
	// ones would satisfy nothing. Denying it leaves the deadline as it was.
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		return approvalCheckRetryText
	}
	if req.Questionnaire == nil || req.Questionnaire.Fingerprint != tmpl.Fingerprint {
		return fmt.Sprintf(renewalSupersededMsg, req.Username)
	}
	return ""
}

// fulfillBotRenewal finishes a fully approved renewal, already claimed:
// it stores the answers on the bot, clears its renewal state and
// reactivates the bot if Request Hub deactivated it. If the bot can't be
// updated, the request is put back to be approved again.
func (p *Plugin) fulfillBotRenewal(req *botRequest, actingUser, requester *model.User, cards decisionCards, rawReq []byte, key string) decisionResult {
	var renewed botIndexEntry
	var wasDeactivated bool
	answers, err := p.answersToActiveVersion(req.Questionnaire)
	if err != nil {
		return p.renewalStoreFailed(req, actingUser, requester, cards, rawReq, key, err)
	}
	err = p.mutateBotIndex(req.RenewBotUserID, func(cur *botIndexEntry) error {
		if cur == nil {
			return errors.New("the bot is no longer in the Request Hub bot index")
		}
		if cur.RetiredAt != 0 {
			return errors.New("the bot has been retired")
		}
		wasDeactivated = owesReactivation(cur.Renewal)
		cur.Questionnaire = answers
		cur.QuestionnaireFileID = req.QuestionnaireFileID
		cur.IntegrationURL, cur.ArchitectureURL = req.IntegrationURL, req.ArchitectureURL
		cur.HostingEnv, cur.HostingOtherDetail = req.HostingEnv, req.HostingOtherDetail
		if wasDeactivated {
			// Kept until the bot is back on, so a failed reactivation is
			// retried by the next sweep.
			kept := *cur.Renewal
			kept.PendingRequestID, kept.PendingSince = "", 0
			kept.Renewed = true
			cur.Renewal = &kept
		} else {
			cur.Renewal = nil
		}
		renewed = *cur
		return nil
	})
	if err != nil {
		return p.renewalStoreFailed(req, actingUser, requester, cards, rawReq, key, err)
	}
	p.releasePending(pendingKindBot, req.RequesterID, req.ID)

	var problems []string
	if wasDeactivated {
		if problem := p.settleReactivation(renewed, false); problem != "" {
			problems = append(problems, problem+" (Request Hub tries again daily)")
		}
	}
	return p.finishBotRenewal(req, actingUser, requester, cards, wasDeactivated, problems)
}

// renewalStoreFailed puts a fully approved renewal back to be approved
// again when its answers couldn't be stored.
func (p *Plugin) renewalStoreFailed(req *botRequest, actingUser, requester *model.User, cards decisionCards, rawReq []byte, key string, err error) decisionResult {
	p.API.LogError("failed to store a bot questionnaire renewal", "bot_user_id", req.RenewBotUserID, "request_id", req.ID, "error", err.Error())
	if restoreErr := p.putPendingRequestKV(key, rawReq); restoreErr != nil {
		p.API.LogError("failed to restore bot questionnaire renewal after a failed update", "error", restoreErr.Error())
		return p.lostRequest(cards, pendingKindBot, req.RequesterID, actingUser.Username,
			fmt.Sprintf("Could not store the renewed questionnaire (%s), and the pending request could not be saved. Ask the requester to resubmit.", err.Error()))
	}
	notice := func(clicked bool) string {
		return fmt.Sprintf("Couldn't store the renewed questionnaire: %s. The request is still pending: %s.", err.Error(), retryText(clicked))
	}
	p.approveFailed(cards, fmt.Sprintf("@%s gave final approval for the questionnaire renewal of bot @%s, but it could not be stored", actingUser.Username, req.Username), err)
	result := p.repaintCards(cards, key, notice(cards.clickedPostID != ""),
		p.botCardHeader(req, false, true),
		p.botApprovalAttachmentWithNotice(req, requester, notice(true)))
	result.audited = true
	return result
}

// finishBotRenewal closes a renewal whose answers are stored.
func (p *Plugin) finishBotRenewal(req *botRequest, actingUser, requester *model.User, cards decisionCards, wasDeactivated bool, problems []string) decisionResult {
	who := requesterUsername(requester, req.RequesterID)
	outcome := fmt.Sprintf("✅ Fully approved (security + system) for %s. Bot **@%s** questionnaire renewed.", who, req.Username)
	cardText := fmt.Sprintf("Fully approved (security + system). The questionnaire for bot **@%s** is renewed.", req.Username)
	if wasDeactivated && len(problems) == 0 {
		outcome = fmt.Sprintf("✅ Fully approved (security + system) for %s. Bot **@%s** questionnaire renewed and the bot reactivated.", who, req.Username)
		cardText += " The bot has been reactivated."
	}
	event, problemText := eventApproved, ""
	if len(problems) > 0 {
		event, problemText = eventApprovedPartial, "; "+escapeMarkdown(strings.Join(problems, "; "))
		outcome = fmt.Sprintf("⚠️ Fully approved with issues for %s. Bot **@%s** questionnaire renewed%s.", who, req.Username, problemText)
		cardText = fmt.Sprintf("Fully approved with issues. The questionnaire for bot **@%s** is renewed, but: %s", req.Username, escapeMarkdown(strings.Join(problems, "; ")))
	}
	detail := map[string]any{"bot_user_id": req.RenewBotUserID, "renewal": true, "reactivated": wasDeactivated && len(problems) == 0, "problems": problems}
	if req.Questionnaire != nil {
		detail["questionnaire_template_sha256"] = req.Questionnaire.TemplateSHA256
	}
	p.decisionEvent(cards, event, fmt.Sprintf("@%s gave final approval; the questionnaire for bot @%s is renewed for %s%s",
		actingUser.Username, req.Username, who, problemText), detail)
	return p.finish(cards, "", outcome, ticketClose{
		RequesterID: req.RequesterID, DMRootPostID: req.DMRootPostID, DMChannelID: req.DMChannelID,
		Approved: true, ApproverUsername: actingUser.Username,
		CardTitle:  "Bot Questionnaire Renewal Approved",
		CardText:   cardText,
		StatusLine: outcome,
	})
}

// answersToActiveVersion records q against the active template when the
// template was replaced by one with the same questions after q was
// submitted, so the renewed bot isn't due again at once. Otherwise q is
// returned as it is (the next sweep flags a bot whose questions changed).
func (p *Plugin) answersToActiveVersion(q *questionnaireAnswers) (*questionnaireAnswers, error) {
	if q == nil {
		return nil, nil
	}
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		return nil, errors.Wrap(err, "could not load the bot questionnaire template")
	}
	if q.Fingerprint != tmpl.Fingerprint || q.TemplateSHA256 == tmpl.SHA256 {
		return q, nil
	}
	if err := p.archiveTemplateVersion(tmpl); err != nil {
		return nil, errors.Wrap(err, "could not keep the bot questionnaire template")
	}
	copied := *q
	copied.Template, copied.TemplateSHA256 = tmpl.Name, tmpl.SHA256
	return &copied, nil
}

// renewalDeniedNote is what a denied or expired renewal's requester is
// told about the bot's deadline, which a denial doesn't move.
func (p *Plugin) renewalDeniedNote(req *botRequest) string {
	index, err := p.loadBotIndex(req.RenewBotUserID)
	if err != nil || index == nil || index.Renewal == nil {
		return ""
	}
	r := index.Renewal
	switch {
	case r.DeactivatedAt != 0:
		return fmt.Sprintf(" @%s stays deactivated until a renewal is approved.", req.Username)
	case r.Deadline != 0:
		return fmt.Sprintf(" The deadline is unchanged: if @%s isn't renewed by %s, it will be deactivated.", req.Username, tokenExpiryDate(r.Deadline))
	}
	return ""
}

// botRenewalAttachment is a renewal's approval card: the bot, why it must
// renew, its deadline and state, and the answers.
func (p *Plugin) botRenewalAttachment(req *botRequest, requester *model.User) *model.MessageAttachment {
	fields := []*model.MessageAttachmentField{
		{Title: "Requested by", Value: "@" + requester.Username, Short: true},
		{Title: "Bot", Value: fmt.Sprintf("@%s (%s)", req.Username, escapeMarkdown(req.DisplayName)), Short: true},
	}
	if req.OwnerUserID != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Owner", Value: p.mentionList([]string{req.OwnerUserID}), Short: true})
	}
	if req.BackupOwnerUserID != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Backup owner", Value: p.mentionList([]string{req.BackupOwnerUserID}), Short: true})
	}
	if req.Purpose != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Purpose", Value: escapeMarkdown(req.Purpose)})
	}
	if index, err := p.loadBotIndex(req.RenewBotUserID); err == nil && index != nil {
		fields = append(fields, &model.MessageAttachmentField{Title: "Why", Value: escapeMarkdown(capitalize(renewalReason(*index)) + ".")})
		status := "Active"
		if r := index.Renewal; r != nil {
			switch {
			case r.DeactivatedAt != 0 && !r.AdminReactivated:
				status = fmt.Sprintf("Deactivated on %s for missing the renewal deadline. Approving reactivates it.", formatDay(r.DeactivatedAt))
			case r.AdminReactivated:
				status = "Active (reactivated by an admin after missing the renewal deadline)"
			case r.Deadline != 0:
				status = fmt.Sprintf("Active; deactivated on %s unless renewed", formatDay(r.Deadline))
			}
		}
		fields = append(fields, &model.MessageAttachmentField{Title: "Bot status", Value: status})
	}
	if req.IntegrationURL != "" {
		fields = append(fields, &model.MessageAttachmentField{Title: "Integration endpoint", Value: markdownHTTPSLink(req.IntegrationURL)})
	}
	if req.HostingEnv != "" {
		hostLabel := hostingEnvLabel(req.HostingEnv)
		if req.HostingEnv == hostingOther && req.HostingOtherDetail != "" {
			hostLabel = fmt.Sprintf("%s (%s)", hostLabel, escapeMarkdown(req.HostingOtherDetail))
		}
		fields = append(fields, &model.MessageAttachmentField{Title: "Runs from", Value: hostLabel, Short: true})
	}
	fields = append(fields, questionnaireAttachmentFields(req.Questionnaire, p.getConfiguration().QuestionnaireCardFields())...)
	fields = append(fields, &model.MessageAttachmentField{Title: "Approvals", Value: p.twoStepStatusValue(req.twoStepState)})
	return &model.MessageAttachment{
		Title:   "Bot questionnaire renewal",
		Color:   "#8B008B",
		Fields:  fields,
		Footer:  requestIDFooter(req.ID),
		Actions: p.botApprovalActions(req.ID, "/plugins/"+manifest.Id),
	}
}

// botRenewalDTO is one bot the caller can renew, for the renewal form.
type botRenewalDTO struct {
	BotUserID   string `json:"bot_user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Reason      string `json:"reason"`
	Deadline    int64  `json:"deadline,omitempty"`
	Deactivated bool   `json:"deactivated,omitempty"`
	Pending     bool   `json:"pending,omitempty"`
}

// listRenewableBots is every out-of-date bot user can renew. System Admins
// see them all; anyone else, the bots they own or back up.
func (p *Plugin) listRenewableBots(user *model.User) ([]botRenewalDTO, error) {
	out := []botRenewalDTO{}
	required := p.getConfiguration().QuestionnaireRequired()
	entries, err := p.listBotIndex()
	if err != nil {
		return nil, err
	}
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		return nil, err
	}
	now := model.GetMillis()
	for _, e := range entries {
		if !renewalOpen(e, tmpl.SHA256, required) {
			continue
		}
		// checkCanRenew asks Mattermost who owns the bot now: an owner set
		// outside Request Hub isn't on the index row, so the row can't be
		// used to leave bots out first. Only out-of-date bots get this far.
		if _, allowed, checkErr := p.checkCanRenew(user, e); checkErr != nil || !allowed {
			continue
		}
		dto := botRenewalDTO{BotUserID: e.BotUserID, Username: e.Username, DisplayName: e.DisplayName, Reason: capitalize(renewalReason(e)) + "."}
		if r := e.Renewal; r != nil {
			dto.Deadline = r.Deadline
			dto.Deactivated = r.DeactivatedAt != 0 && !r.AdminReactivated
			dto.Pending = p.renewalPendingLive(r, now)
		}
		out = append(out, dto)
	}
	return out, nil
}

// userHasRenewal reports whether userID can renew some out-of-date bot,
// which lets them upload a questionnaire while new bot requests are off.
func (p *Plugin) userHasRenewal(userID string) bool {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil || user == nil {
		return false
	}
	bots, err := p.listRenewableBots(user)
	return err == nil && len(bots) > 0
}

// renewalPrefill is what a renewal's questionnaire is prefilled with: what
// Request Hub knows about the bot.
func (p *Plugin) renewalPrefill(user *model.User, botUserID string) (map[string]string, error) {
	index, ownerID, err := p.loadRenewableBot(user, botUserID)
	if err != nil {
		return nil, err
	}
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		return nil, err
	}
	if !renewalOpen(*index, tmpl.SHA256, p.getConfiguration().QuestionnaireRequired()) {
		if !p.getConfiguration().QuestionnaireRequired() {
			return nil, errors.New(renewalNotRequiredMsg)
		}
		return nil, errors.Errorf(renewalUpToDateMsg, index.Username)
	}
	values := map[string]string{
		qfBotUsername:     index.Username,
		qfBotDisplayName:  index.DisplayName,
		qfPurpose:         index.Purpose,
		qfMattermostRole:  mmPrivilegeLabel(mmPrivilegeMemberUserOnly),
		qfDateSubmitted:   time.Now().UTC().Format("2006-01-02"),
		qfIntegrationType: questionnaireIntegrationType(index.HasToken, index.HasIncomingWebhook, index.HasOutgoingWebhook),
		qfRequester:       questionnaireUserLabel(user),
	}
	for field, id := range map[string]string{qfOwner: ownerID, qfBackupOwner: index.BackupOwnerUserID} {
		if id == "" {
			continue
		}
		if u, appErr := p.API.GetUser(id); appErr == nil && u != nil {
			values[field] = questionnaireUserLabel(u)
		}
	}
	if index.HomeTeamID != "" {
		values[qfHomeTeam] = p.teamDisplayName(index.HomeTeamID)
	}
	if index.HomeChannelID != "" {
		if ch, appErr := p.API.GetChannel(index.HomeChannelID); appErr == nil && ch != nil {
			values[qfHomeChannel] = fmt.Sprintf("%s (~%s)", ch.DisplayName, ch.Name)
		}
	}
	return values, nil
}

// handleBotRenewals lists the bots the caller can renew, for the renewal
// form and the Request Hub tile.
func (p *Plugin) handleBotRenewals(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, appErr := p.API.GetUser(userID)
	if appErr != nil || user == nil {
		http.Error(w, "could not load your account", http.StatusInternalServerError)
		return
	}
	bots, err := p.listRenewableBots(user)
	if err != nil {
		p.API.LogError("failed to list bots to renew", "user_id", userID, "error", err.Error())
		http.Error(w, "could not list your bots", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"bots": bots})
}

// handleSubmitBotRenewal takes the renewal form.
func (p *Plugin) handleSubmitBotRenewal(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		BotUserID       string `json:"bot_user_id"`
		QuestionnaireID string `json:"questionnaire_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	msg, err := p.submitBotRenewalRequest(userID, payload.BotUserID, payload.QuestionnaireID)
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, map[string]string{"message": msg})
}
