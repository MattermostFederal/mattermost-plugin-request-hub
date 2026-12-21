package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mattermost/mattermost-plugin-agents/v2/external/pluginmcp"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
	"github.com/pkg/errors"
)

// how often to pull security/system group members into bot/webhook channels.
// Custom user groups have no membership plugin hook; this closes the gap when
// someone is re-added while already logged in.
const twoStepChannelReconcileInterval = 2 * time.Minute

type Plugin struct {
	plugin.MattermostPlugin

	configurationLock sync.RWMutex
	configuration     *configuration

	// mcpSyncLock serializes starting and stopping the MCP server.
	// mcpServerLock guards mcpServer and mcpActive, which ServeHTTP reads.
	// mcpActive is true between OnActivate and OnDeactivate.
	mcpSyncLock   sync.Mutex
	mcpServerLock sync.RWMutex
	mcpServer     *pluginmcp.Server
	mcpActive     bool

	// adoptedApprovalChannels maps approval channel ID → the channel UpdateAt
	// (int64) at which this node last verified adoption / strip state, so each
	// is re-checked only after the channel changes (see adoptionVerified).
	adoptedApprovalChannels sync.Map

	// botUserID is the user ID of the bot account used to post approval requests and notify
	// requesters of the outcome.
	botUserID string

	// twoStepReconcileJob periodically syncs two-step pool membership and
	// evicts demoted plugin-seeded Team Admins. Cluster-scheduled so only one
	// node runs it.
	twoStepReconcileJob *cluster.Job

	// tokenReminderJob sends the bot token expiry reminders.
	tokenReminderJob *cluster.Job

	// renewalJob runs the daily bot questionnaire renewal sweep.
	renewalJob *cluster.Job

	// securityPoolCapWarned tracks pool labels we already warned about hitting
	// securityPoolMaxMembers (sync.Map: pool string → struct{}). Cleared when
	// a later listing for that pool is under the cap so a new overrun warns again.
	securityPoolCapWarned sync.Map

	// auditSink, when set, receives every audit event instead of the request
	// history, the server audit log and the audit channel. A test seam: nil
	// in production.
	auditSink func(auditEntry, auditEventSpec)

	// Test seams for webhook create/delete side effects (nil in production).
	createWebhookFn func(req *webhookRequest, adminUserID string) (dmMsg, hookID string, err error)
	deleteWebhookFn func(webhookType, hookID string) error

	// Test seams for bot ownership/state REST calls (nil in production).
	assignBotFn  func(botUserID, newOwnerID, adminUserID string) error
	disableBotFn func(botUserID, adminUserID string) error
	enableBotFn  func(botUserID, adminUserID string) error
	// updateWebhookOwnerFn reassigns a standalone webhook's creator/owner via
	// REST (nil in production).
	updateWebhookOwnerFn func(webhookType, hookID, newOwnerID, adminUserID string) error
	// liveWebhookOwnerFn reads a webhook's current Mattermost owner
	// (nil in production → live REST Get).
	liveWebhookOwnerFn func(webhookType, hookID, adminUserID string) (string, error)
	// incomingWebhookChannelFn reads where an incoming hook posts now, so
	// retire+recreate can refuse a hook that moved channel
	// (nil in production → live REST Get).
	incomingWebhookChannelFn func(hookID, adminUserID string) (string, error)
	// listIncomingWebhooksFn lists a team's live incoming hooks so the index
	// backfill can identify one from an approval that recorded no hook ID
	// (nil in production → REST GetIncomingWebhooksForTeam).
	listIncomingWebhooksFn func(teamID, adminUserID string) ([]*model.IncomingWebhook, error)
	// getOutgoingWebhookCallbackFn returns the first callback URL for an
	// outgoing hook on retire+recreate (nil in production → live REST Get).
	// Prefer getOutgoingWebhookForRecreateFn when tests need full fidelity.
	getOutgoingWebhookCallbackFn func(hookID, adminUserID string) (string, error)
	// getOutgoingWebhookForRecreateFn returns the live outgoing fields to copy
	// on retire+recreate (nil in production → live REST Get).
	getOutgoingWebhookForRecreateFn func(hookID, adminUserID string) (*outgoingWebhookRecreate, error)
	// createOutgoingWebhookFromRecreateFn creates an outgoing hook from a
	// recreate snapshot (nil in production → REST CreateOutgoingWebhook).
	createOutgoingWebhookFromRecreateFn func(req *webhookRequest, snap *outgoingWebhookRecreate, adminUserID string) (dmMsg, hookID, token string, err error)
	// outgoingWebhookTokenFn reads a recreated outgoing hook's token when a
	// cutover is resumed (nil in production → REST GetOutgoingWebhook).
	outgoingWebhookTokenFn func(hookID, adminUserID string) (string, error)
	// restoreOutgoingWebhookTriggersFn replaces the REST trigger restore
	// after an outgoing recreate (tests only).
	restoreOutgoingWebhookTriggersFn func(hookID, adminUserID string, snap *outgoingWebhookRecreate) error
	// listBotAccessTokensFn lists every access token on a bot for revoke-all
	// (nil in production → paged REST GetUserAccessTokensForUser).
	listBotAccessTokensFn func(botUserID, adminUserID string) ([]*model.UserAccessToken, error)
	// listBotAccessTokensPageFn fetches one page of a bot's access tokens,
	// so tests can reproduce the unordered paging the walk guards against
	// (nil in production → REST GetUserAccessTokensForUser).
	listBotAccessTokensPageFn func(botUserID, adminUserID string, page int) ([]*model.UserAccessToken, error)
}

func (p *Plugin) OnActivate() error {
	botUserID, err := p.API.EnsureBotUser(&model.Bot{
		Username:    "mattermost-request-hub",
		DisplayName: "Mattermost Request Hub",
		Description: "Handles channel, team, membership, guest, bot, and webhook requests; relays messages between requesters and reviewers.",
	})
	if err != nil {
		return errors.Wrap(err, "failed to ensure bot user")
	}
	p.botUserID = botUserID

	// Set the Mattermost icon as the bot's profile picture. Non-fatal if the
	// asset isn't present — the bot still works with its default avatar.
	if iconData, readErr := p.readBundleAsset("mattermost-icon.png"); readErr == nil {
		if setErr := p.API.SetProfileImage(p.botUserID, iconData); setErr != nil {
			p.API.LogWarn("failed to set bot profile image", "error", setErr.Error())
		}
	} else {
		p.API.LogWarn("bot profile image asset not found; place a PNG at assets/mattermost-icon.png to activate it")
	}

	if err := p.migratePendingRequests(); err != nil {
		p.API.LogError("channel-requests: failed to update stored requests", "error", err.Error())
	}

	if err := p.API.RegisterCommand(getCommand()); err != nil {
		return errors.Wrap(err, "failed to register slash command")
	}

	// Start the MCP server before the background work below, so a failure
	// here stops activation without leaving goroutines running.
	p.mcpServerLock.Lock()
	p.mcpActive = true
	p.mcpServerLock.Unlock()
	if err := p.syncMCPServer(); err != nil {
		return errors.Wrap(err, "failed to initialize the MCP server")
	}

	// Ensure approval channels exist in the background so activation doesn't
	// block on channel-creation API calls. ensureRootApprovalChannel is a no-op
	// when ApprovalTeam/ApprovalChannel are blank (first-time unconfigured).
	go func() {
		// Re-sync System Admins into every approval channel on activation so
		// admins promoted after initial install are added without manual
		// intervention. addSystemAdminsToChannel is idempotent.
		for _, ch := range p.primaryTicketChannels() {
			p.addSystemAdminsToChannel(ch.Id)
		}
		// Create the custom security-approver group first (user-group mode with
		// custom groups allowed and a missing pool) so there is something to
		// seed into the bot/webhook channels below.
		p.ensureApproverSecurityGroup()
		// Security / system pool members (usergroup or ABAC) into bot + webhook
		// private channels so they can see and click Approve.
		p.syncTwoStepApproverChannels()
		// Primary-team Team Admins: watch-only membership on gated primary
		// channels (root / team-requests / audit per toggles). Bot/webhook stay
		// with two-step pool reconcile. Approve rights stay gated.
		p.syncPrimaryTeamAdminVisibility()
		if p.getConfiguration().PerTeamApprovalChannels {
			p.ensureAllTeamApprovalChannels()
		}
		// Per-team Channel Requests channels carry their team's name; this
		// renames channels created before that, and picks up team renames.
		p.syncApprovalChannelDisplayNames()
		// Rebuild the open-request index so list/approve paths avoid a full
		// plugin KV scan (histories, anchors, bot index, …).
		p.rebuildOpenRequestIndex()
		p.rebuildTokenExpiryIndex()
		p.rebuildBotIndexKeys()
		p.rebuildWebhookIndexKeys()
		p.backfillWebhookIndexFromHistory()
		// One-shot: force every ticket/approval channel (root, bot, webhook,
		// team-creation, audit, per-team) into the managed
		// "Mattermost: Request Hub" sidebar category for all current members
		// (also renames a short-lived "Mattermost Requests" category if present).
		p.migrateTicketChannelsToManagedCategory()
		// One-shot: bookmark the docs in request channels created before
		// channels were bookmarked on creation.
		p.bookmarkDocsInExistingChannels()
	}()

	p.startTwoStepChannelReconciler()
	p.startTokenReminderJob()
	p.startQuestionnaireRenewalJob()

	// Delete any token DM posts whose 72-hour window lapsed while the plugin
	// was not running, and re-arm in-process timers for the remainder.
	go p.cleanupExpiredTokenPosts()

	return nil
}

func (p *Plugin) OnDeactivate() error {
	p.stopTwoStepChannelReconciler()
	p.stopTokenReminderJob()
	p.stopQuestionnaireRenewalJob()
	p.stopMCPServer()
	return nil
}

// readBundleAsset reads a known file from the plugin's bundled assets directory.
// name must be a basename we ship (no path separators) — callers pass constants.
func (p *Plugin) readBundleAsset(name string) ([]byte, error) {
	if name == "" || name != filepath.Base(name) || strings.Contains(name, "..") {
		return nil, errors.New("invalid asset name")
	}
	bundlePath, appErr := p.API.GetBundlePath()
	if appErr != nil {
		return nil, appErr
	}
	// name is validated as a basename above; not attacker-controlled path input.
	return os.ReadFile(filepath.Join(bundlePath, "assets", name)) //nolint:gosec // G304: basename-only, fixed by caller
}

// logRecoveredPanic is deferred by background goroutines so a panic there
// is logged instead of taking down the plugin process. Logging can itself
// fail once the API is gone (a test's mock torn down mid-run), so that is
// recovered too.
func (p *Plugin) logRecoveredPanic(what string) {
	r := recover()
	if r == nil {
		return
	}
	defer func() { _ = recover() }()
	p.API.LogError("channel-requests: recovered from a panic in a background task", "task", what, "panic", fmt.Sprint(r))
}
