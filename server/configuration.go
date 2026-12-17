package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

// kvPrefixMaxLenV48 marks that ChannelNamePrefixes has been considered for
// the 24→48 default-suffix-max migration. Prevents SavePluginConfig from
// re-entering OnConfigurationChange in a loop.
const kvPrefixMaxLenV48 = "migration_prefix_maxlen_v48"

// kvBotComplianceStatementMigrated marks that a legacy BotComplianceStatement
// string was considered for one-shot conversion into BotComplianceSections.
const kvBotComplianceStatementMigrated = "migration_bot_compliance_statement_v1"

// kvBotComplianceEnabledPreserveV1 marks that upgrades which never persisted
// BotComplianceEnabled were considered for keeping the old default-on value.
const kvBotComplianceEnabledPreserveV1 = "migration_bot_compliance_enabled_preserve_v1"

// kvNewInstallDefaultsV1 is the HA claim for the v0.8 schema-default
// preservation one-shot. Value "1" means a node owns the preserve pass;
// value newInstallDefaultsComplete means preserve finished (or was a no-op)
// so peers may run full-map prefix/Terms migrations without overwriting pins.
const kvNewInstallDefaultsV1 = "migration_new_install_defaults_v1"

// newInstallDefaultsComplete is written to kvNewInstallDefaultsV1 only after
// legacy preservation has committed (or decided nothing to preserve).
const newInstallDefaultsComplete = "done"

// kvSectionDefaultsPersistLockV1 is a short-lived HA lock around the
// merge-only section-defaults SavePluginConfig so two nodes do not race
// last-writer-wins on that patch.
const kvSectionDefaultsPersistLockV1 = "migration_section_defaults_persist_lock_v1"

// sectionDefaultsPersistLockTTL is long enough for one SavePluginConfig and
// short enough that a crashed holder does not block peers for long.
const sectionDefaultsPersistLockTTL = 30

// Pre-0.8 schema defaults. v0.8 moved these toward the usergroup-first
// two-step story, but the server applies a changed schema default to any key
// an upgrade never persisted. preserveLegacySettingDefaults re-pins these on
// existing installs so the bundle swap does not silently change behavior;
// fresh installs keep the new defaults.
const (
	legacyTwoStepApproverMode       = twoStepModeAttribute
	legacyMaxPendingRequestsPerUser = "5"
	legacyAuditChannelDetail        = "lifecycle"
)

// Previous / current shipped defaults for the numeric third field in
// ChannelNamePrefixes. Uploading a new bundle does not rewrite persisted
// config, so entries still carrying the old default need a one-shot bump.
const (
	legacyDefaultSuffixMax  = 24
	currentDefaultSuffixMax = 48
)

// Request type identifiers. Each names a kind of request users can
// submit and maps to a per-type admin toggle via RequestEnabled.
const (
	requestTypeChannel      = "channel"
	requestTypeChannelAdmin = "channel_admin"
	requestTypeTeam         = "team"
	requestTypeTeamAdmin    = "team_admin"
	requestTypeTeamMember   = "team_member"
	requestTypeTeamGuest    = "team_guest"
	requestTypeWebhook      = "webhook"
	requestTypeBot          = "bot"
	// requestTypeBotManage is an owner update to an RH-indexed bot (token,
	// webhooks, membership, home, disable). Uses the same AllowBotTokenRequests toggle.
	requestTypeBotManage = "bot_manage"
	// requestTypeAuditExport is a security approver's request for a copy
	// of the audit history. It has no toggle: who may ask is set by the
	// security approver pool.
	requestTypeAuditExport = "audit_export"
	// requestTypeBugReport is a user report about Request Hub (bug or
	// feedback) posted to Mattermost: Bug Reports for System Admin acknowledge.
	requestTypeBugReport = "bug_report"
	// requestTypeBotTransfer transfers or retires an RH-managed bot. It
	// needs the same two-step (security + system) approval as a bot request.
	requestTypeBotTransfer = "bot_transfer"
	// requestTypeWebhookTransfer reassigns or retires a standalone webhook,
	// through the same two-step approval as a webhook request.
	requestTypeWebhookTransfer = "webhook_transfer"
	// requestTypeUserGroup creates a custom Mattermost user group. Approved by
	// System Admins (and approval-team Team Admins when AllowTeamAdminApprovers).
	requestTypeUserGroup = "user_group"
	// requestTypeUserGroupManage adds or removes members, or edits the display
	// name / description of a custom user group. Same toggle and approvers as create.
	requestTypeUserGroupManage = "user_group_manage"
)

// channelPrefix is one entry in the admin-configured list of allowed
// domain prefixes. The requester picks a prefix by ID from a dropdown;
// the server enforces that the final channel name starts with the
// prefix and (if a SuffixPattern is set) that the suffix matches it.
type channelPrefix struct {
	// Prefix is the literal string prepended to the suffix (e.g., "team-").
	Prefix string

	// Description is the human-readable label shown next to the prefix
	// in the dropdown ("Team collaboration channels"). Empty is fine.
	Description string

	// SuffixPattern is an optional regex applied to just the suffix
	// portion (not the full name). Nil when the admin didn't configure one.
	SuffixPattern *regexp.Regexp

	// SuffixPatternRaw is the un-compiled pattern string, retained for
	// UI display + error messages so users see the original regex text
	// rather than Go's re-serialized form.
	SuffixPatternRaw string
}

// configuration captures the plugin's external configuration as exposed in the Mattermost server
// configuration, as well as values computed from the configuration. Any public fields will be
// deserialized from the Mattermost server configuration in OnConfigurationChange.
//
// Field grouping (matches the System Console layout):
//  1. Approval routing (team + channel slugs)
//  2. Naming enforcement (structured prefix list — required)
//  3. Approver policy (who can approve)
//  4. Requestable types (per-type toggles)
//  5. Multi-step approver pools (bot / webhook two-step)
//  6. Agents (MCP tools)
//  7. Request limits (pending requests per user, expiry)
//  8. Exercise mode
type configuration struct {
	// --- 1. Approval routing ---

	// ApprovalTeam is the team where all named approval channels are created
	// (bot, webhook, team, audit, and the root channel/admin channel requests).
	// The channel URL is always "mattermost-channel-requests" — no separate
	// setting is needed.
	ApprovalTeam string

	// PerTeamApprovalChannels enables automatic creation of a per-team
	// approval channel (named by PerTeamChannelName) in every team. When
	// true, channel and admin-promotion requests route to the requesting
	// team's dedicated channel instead of the global ApprovalTeam/Channel.
	PerTeamApprovalChannels bool

	// --- 2. Naming enforcement ---
	// ChannelNamePrefixes is the raw multi-line prefix list. Each line
	// is "prefix|description|max_length". The structured editor
	// component serializes to this format on save; parsed back into
	// prefixes below. Prefix list is REQUIRED — there is no legacy
	// fallback.
	ChannelNamePrefixes string

	// ChannelPrefixDefaults is a JSON object keyed by prefix holding the
	// channel defaults for that prefix (see prefixDefaults): visibility,
	// purpose, header and default members.
	ChannelPrefixDefaults string

	// --- 3. Approver policy ---
	AllowTeamAdminApprovers bool
	// AllowApprovalTeamAdminsForTeamRequests lets Team Admins of the approval
	// team approve team creation and Team Admin requests. Off by default.
	AllowApprovalTeamAdminsForTeamRequests bool

	// --- 4. Requestable types (per-type feature toggles) ---
	// Defaults (plugin.json): channel, channel-admin, team, team-admin,
	// team-member, bot, and webhook are on; guest stays off until opted in.
	AllowChannelRequests      bool
	AllowChannelAdminRequests bool
	AllowTeamRequests         bool
	AllowTeamAdminRequests    bool
	AllowTeamMemberRequests   bool
	AllowTeamGuestRequests    bool
	AllowBotTokenRequests     bool // covers full bot-account requests
	// BotComplianceEnabled opts in to requiring bot requesters accept Terms.
	// BotComplianceSections is JSON [{id,title,text,required},...]. When blank,
	// the built-in multi-section pack is used (see defaultBotComplianceSections).
	BotComplianceEnabled  bool
	BotComplianceSections string
	// BotQuestionnaireRequired makes bot requests carry a completed bot
	// questionnaire (see bot_questionnaire.go). BotQuestionnaireCardFields
	// names the answers shown on the approval card. The template itself is
	// kept in the KV store, not the config.
	BotQuestionnaireRequired   bool
	BotQuestionnaireCardFields string
	AllowWebhookRequests       bool
	// AllowBugReportRequests lets any user file a bug/feedback report about
	// Request Hub into the audit channel.
	AllowBugReportRequests bool
	// AllowBotTransferRequests lets an owner (or anyone eligible under the
	// transfer ACL) ask to transfer or retire an RH-managed bot.
	AllowBotTransferRequests bool
	// AllowWebhookTransferRequests lets the same reassign or retire a
	// standalone RH-managed webhook.
	AllowWebhookTransferRequests bool
	// AllowUserGroupRequests lets users request creation and management
	// (add/remove members, edit metadata) of custom Mattermost user groups.
	AllowUserGroupRequests bool

	// --- 5. Multi-step approver pools (bot / webhook two-step) ---
	// TwoStepApproverMode selects how the security reviewer is identified:
	//   "usergroup"    — Mattermost user groups by name (fresh-install default)
	//   "attribute"    — User Attributes / ABAC (CPA) (pre-0.8 default; upgrades keep it)
	//   "system_admin" — System Admins only (setup backup; one admin can do both steps)
	// The system step is always System Admins — there is no system pool setting.
	TwoStepApproverMode string

	// SecurityApproverAttribute: CPA field name when mode is "attribute".
	// Required in that mode; blank falls back to defaultSecurityApproverAttribute.
	SecurityApproverAttribute string

	// SecurityApproverGroup: Mattermost group name when mode is "usergroup".
	// Required in that mode; blank falls back to defaultSecurityApproverGroup.
	// LDAP and plugin-synced groups are accepted; a custom group only when
	// AllowCustomApproverGroups is on.
	SecurityApproverGroup string

	// AllowCustomApproverGroups lets a custom (not LDAP or plugin-synced)
	// group be the security approver group. Off by default: only LDAP and
	// plugin-synced groups count. Turn on to use a custom security-approvers
	// group without LDAP.
	AllowCustomApproverGroups bool

	// --- 6. Agents ---
	// EnableMCP offers the request tools to the Mattermost Agents plugin.
	// Off by default; syncMCPServer applies changes on save.
	EnableMCP bool

	// --- 7. Request limits ---
	// Both are text settings holding whole numbers; 0 turns the limit off.
	// Blank or invalid values fall back to the defaults below. They apply to
	// every request type, and each type is counted separately.
	MaxPendingRequestsPerUser string
	RequestExpiryDays         string

	// BotTokenLifetimeMonths is how long an access token issued with a bot
	// request lasts: a dropdown from 1 to 12 months.
	BotTokenLifetimeMonths string

	// --- 8. Audit ---
	// AuditChannelDetail picks which request events are posted to the
	// audit channel: "decisions", "lifecycle" (pre-0.8 / upgrade default) or
	// "all" (fresh-install default). The request history and the server audit
	// log always get every event.
	AuditChannelDetail string
	// AllowDirectAuditExport lets System Admins download the audit export
	// directly. Off by default: every export is then a request another
	// System Admin approves.
	AllowDirectAuditExport bool

	// --- 9. Exercise mode ---
	// EnableExercise lets System Admins run the exercise subcommand.
	// ExerciseScenarioJSON replaces the built-in fictional scenario when
	// set; see loadExerciseScenario.
	EnableExercise       bool
	ExerciseScenarioJSON string

	// --- Parsed / computed (unexported) ---
	prefixes            []channelPrefix
	prefixDefaults      map[string]prefixDefaults
	maxPending          int
	expiryDays          int
	tokenLifetimeMonths int
}

// The defaults match plugin.json fresh-install values. Upgrades that never
// persisted MaxPendingRequestsPerUser keep "5" via preserveLegacySettingDefaults.
// The maximums keep the settings in a sensible range.
const (
	defaultMaxPendingRequests        = 10
	defaultRequestExpiryDays         = 30
	defaultBotTokenLifetime          = 12
	defaultSecurityApproverGroup     = "security-approvers"
	defaultSecurityApproverAttribute = "security_approver"
	maxPendingRequestsLimit          = 1000
	maxRequestExpiryDays             = 3650
	maxBotTokenLifetime              = 12
)

// MaxPending returns how many requests of each kind one user may have
// pending. 0 means no limit.
func (c *configuration) MaxPending() int {
	return c.maxPending
}

// ExpiryDays returns how many days a request stays approvable. 0 means
// requests never expire.
func (c *configuration) ExpiryDays() int {
	return c.expiryDays
}

// TokenLifetimeMonths returns how many months a bot access token lasts,
// from 1 to 12. A configuration that was never parsed gets the default.
func (c *configuration) TokenLifetimeMonths() int {
	if c.tokenLifetimeMonths == 0 {
		return defaultBotTokenLifetime
	}
	return c.tokenLifetimeMonths
}

// Audit channel detail levels, from least to most. An event is posted to
// the audit channel when its level is at or below the configured one.
const (
	auditLevelDecisions = iota
	auditLevelLifecycle
	auditLevelAll
)

// AuditChannelLevel returns the configured audit channel detail level.
// Blank or unknown values fall back to lifecycle (upgrade-safe). Fresh
// installs persist "all" from the schema default.
func (c *configuration) AuditChannelLevel() int {
	switch strings.TrimSpace(c.AuditChannelDetail) {
	case "decisions":
		return auditLevelDecisions
	case "all":
		return auditLevelAll
	default:
		return auditLevelLifecycle
	}
}

// allowsChannelName reports whether name still fits the configured prefix
// list: it must start with a configured prefix, and the rest must satisfy
// that prefix's suffix rule. The longest matching prefix is used, as in
// resolvePrefixedName.
func (c *configuration) allowsChannelName(name string) bool {
	entry := c.matchPrefix(name)
	if entry == nil {
		return false
	}
	suffix := strings.TrimPrefix(name, entry.Prefix)
	if suffix == "" {
		return false
	}
	return entry.SuffixPattern == nil || entry.SuffixPattern.MatchString(suffix)
}

// TeamChannelName returns the fixed per-team approval channel URL name.
// Follows the mattermost-*-requests pattern used by all plugin-managed channels.
func (c *configuration) TeamChannelName() string {
	return "mattermost-channel-requests"
}

// UsesPrefixList reports whether the admin has configured at least one
// channel prefix. A prefix is REQUIRED to submit a request: when false,
// the slash command and modal show a "not configured" message and
// resolveChannelName returns an error.
func (c *configuration) UsesPrefixList() bool {
	return len(c.prefixes) > 0
}

// Prefixes returns the parsed prefix list (copy to avoid callers
// mutating shared state).
func (c *configuration) Prefixes() []channelPrefix {
	out := make([]channelPrefix, len(c.prefixes))
	copy(out, c.prefixes)
	return out
}

// RequestEnabled reports whether the given request type is currently
// enabled for users to submit. Unknown types return false.
func (c *configuration) RequestEnabled(requestType string) bool {
	switch requestType {
	case requestTypeChannel:
		return c.AllowChannelRequests
	case requestTypeChannelAdmin:
		return c.AllowChannelAdminRequests
	case requestTypeTeam:
		return c.AllowTeamRequests
	case requestTypeTeamAdmin:
		return c.AllowTeamAdminRequests
	case requestTypeTeamMember:
		return c.AllowTeamMemberRequests
	case requestTypeTeamGuest:
		return c.AllowTeamGuestRequests
	case requestTypeWebhook:
		return c.AllowWebhookRequests
	case requestTypeBot, requestTypeBotManage:
		return c.AllowBotTokenRequests
	case requestTypeBugReport:
		return c.AllowBugReportRequests
	case requestTypeBotTransfer:
		return c.AllowBotTransferRequests
	case requestTypeWebhookTransfer:
		return c.AllowWebhookTransferRequests
	case requestTypeUserGroup, requestTypeUserGroupManage:
		return c.AllowUserGroupRequests
	case requestTypeAuditExport:
		return true
	default:
		return false
	}
}

func (p *Plugin) getConfiguration() *configuration {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()

	if p.configuration == nil {
		return &configuration{}
	}

	return p.configuration
}

func (p *Plugin) setConfiguration(configuration *configuration) {
	p.configurationLock.Lock()
	defer p.configurationLock.Unlock()

	if configuration != nil && p.configuration == configuration {
		if reflect.ValueOf(*configuration).NumField() == 0 {
			return
		}

		panic("setConfiguration called with the existing configuration")
	}

	p.configuration = configuration
}

func (p *Plugin) OnConfigurationChange() error {
	// System Console always reads/writes plugin setting keys in lowercase
	// (custom_plugin_settings lowercases schema keys). Plugin-side
	// SavePluginConfig historically wrote PascalCase from json.Marshal, so
	// both casings can coexist. Go's JSON unmarshal is case-insensitive, so
	// the pair makes RequestEnabled (hub tiles, docs, slash) flip on each
	// load; keeping only PascalCase also breaks the admin UI (it can't see
	// the value and falls back to schema defaults). Normalize to lowercase.
	p.normalizePluginSettingKeyCase()

	configuration := new(configuration)

	if err := p.API.LoadPluginConfiguration(configuration); err != nil {
		return errors.Wrap(err, "failed to load plugin configuration")
	}

	// Snapshot stored settings before any SavePluginConfig migration. Prefix
	// and other one-shots can rewrite the map and wipe legacy keys or write
	// schema defaults that later preserve checks would misread as intentional.
	storedPluginConfig := p.API.GetPluginConfig()
	priorInstall := p.looksLikePriorPluginInstall(storedPluginConfig)

	// Fill section-schema defaults in memory before any SavePluginConfig so
	// legacy/Terms/prefix saves never persist missing Allow* toggles as false
	// (MM-68276 gap). Persist later if still dirty after those one-shots.
	sectionDefaultsDirty := applyMissingSectionSchemaDefaultsWithPrior(configuration, storedPluginConfig, priorInstall)

	// Carry a stored legacy BotComplianceStatement through pre-conversion
	// saves: configurationToMap omits that key, and wiping it before the
	// Terms conversion commits would lose the only copy on a failed save.
	withLegacyStatement := func(cfgMap map[string]any) {
		if migrated, _ := p.API.KVGet(kvBotComplianceStatementMigrated); migrated != nil {
			return
		}
		if statement := legacyBotComplianceStatement(storedPluginConfig); statement != "" {
			cfgMap["botcompliancestatement"] = statement
		}
	}
	// Preserve saves must not stamp botcomplianceenabled=false when the
	// setting was never stored. That would make hasPersistedBotComplianceEnabled
	// true and let the Terms one-shot mark complete without enabling Terms.
	omitUnpersistedBotCompliance := func(cfgMap map[string]any) {
		if hasPersistedBotComplianceEnabled(storedPluginConfig) {
			return
		}
		delete(cfgMap, "BotComplianceEnabled")
		delete(cfgMap, "botcomplianceenabled")
	}

	// One-shot: v0.8 changed several schema defaults (two-step mode, custom
	// approver groups, pending limit, audit detail). The server applies a new
	// default to any key an upgrade never persisted, which would change a live
	// install. Re-pin BEFORE any other SavePluginConfig (including Bot Terms)
	// so a Terms-only save cannot persist the new schema defaults; if this
	// save fails, the re-pinned values stay on `configuration` and a later
	// Terms save still writes the legacy values.
	// Fresh installs keep the new defaults.
	//
	// Atomic claim so HA nodes do not all think they own the one-shot.
	// claimed=true → this node runs preserve, then marks complete, then
	// full-map migration saves.
	// Marker already "done" → preserve finished on a prior load; peers may
	// run prefix/Terms one-shots and publish pins.
	// Marker "1" (in progress) or lost first-time race → publish pins only;
	// do not SavePluginConfig a full map until preserve commits.
	// err!=nil → classification is unknown; skip migration writes entirely.
	priorDefaultsClaim, _ := p.API.KVGet(kvNewInstallDefaultsV1)
	claimed, claimErr := p.API.KVSetWithOptions(kvNewInstallDefaultsV1, []byte("1"), model.PluginKVSetOptions{
		Atomic:   true,
		OldValue: nil,
	})
	runFullMapMigrations := false
	markDefaultsComplete := func() {
		_ = p.API.KVSet(kvNewInstallDefaultsV1, []byte(newInstallDefaultsComplete))
	}
	switch {
	case claimErr != nil:
		p.API.LogWarn("channel-requests: failed to claim new-install defaults migration; skipping migration saves until the next load",
			"error", claimErr.Error())
	case claimed:
		preserveOK := true
		if preserveLegacySettingDefaults(configuration, storedPluginConfig, priorInstall) {
			if cfgMap, mapErr := configurationToMap(configuration); mapErr != nil {
				preserveOK = false
				_ = p.API.KVDelete(kvNewInstallDefaultsV1)
				p.API.LogWarn("channel-requests: failed to serialize config for default preservation",
					"error", mapErr.Error())
			} else {
				withLegacyStatement(cfgMap)
				omitUnpersistedBotCompliance(cfgMap)
				if appErr := p.API.SavePluginConfig(cfgMap); appErr != nil {
					preserveOK = false
					_ = p.API.KVDelete(kvNewInstallDefaultsV1)
					p.API.LogWarn("channel-requests: failed to persist default preservation",
						"error", appErr.Error())
				} else {
					sectionDefaultsDirty = false
					p.API.LogInfo("channel-requests: preserved pre-0.8 setting defaults for upgrade that never stored them")
				}
			}
		}
		if preserveOK {
			markDefaultsComplete()
			runFullMapMigrations = true
		}
	case string(priorDefaultsClaim) == newInstallDefaultsComplete:
		runFullMapMigrations = true
		storedPluginConfig = p.API.GetPluginConfig()
		applyCommittedSettingPins(configuration, storedPluginConfig)
	case priorDefaultsClaim != nil:
		// Marker "1": peer may still be mid-preserve, or a claimer crashed
		// before writing "done". Re-run preserve (idempotent once keys are
		// stored), re-read committed pins, mark complete, then allow
		// full-map migrations so a stale local snapshot cannot overwrite
		// pins that committed after the first GetPluginConfig.
		storedPluginConfig = p.API.GetPluginConfig()
		applyCommittedSettingPins(configuration, storedPluginConfig)
		preserveRetryOK := true
		if preserveLegacySettingDefaults(configuration, storedPluginConfig, priorInstall) {
			// Peer may have reached "done" and Terms while we held a stale
			// full map (BotComplianceEnabled=false). Never SavePluginConfig
			// over that — refresh pins and skip the write.
			curMarker, _ := p.API.KVGet(kvNewInstallDefaultsV1)
			termsDone, _ := p.API.KVGet(kvBotComplianceEnabledPreserveV1)
			if string(curMarker) == newInstallDefaultsComplete || termsDone != nil {
				storedPluginConfig = p.API.GetPluginConfig()
				applyCommittedSettingPins(configuration, storedPluginConfig)
			} else if cfgMap, mapErr := configurationToMap(configuration); mapErr != nil {
				preserveRetryOK = false
				p.API.LogWarn("channel-requests: failed to serialize config for default preservation retry",
					"error", mapErr.Error())
			} else {
				withLegacyStatement(cfgMap)
				omitUnpersistedBotCompliance(cfgMap)
				if appErr := p.API.SavePluginConfig(cfgMap); appErr != nil {
					preserveRetryOK = false
					p.API.LogWarn("channel-requests: failed to persist default preservation retry",
						"error", appErr.Error())
				} else {
					sectionDefaultsDirty = false
				}
			}
		}
		if preserveRetryOK {
			// Do not re-apply GetPluginConfig after a local preserve save:
			// the store can lag and wipe the in-memory pins (blank pending
			// → fresh default 10). Peer pins were applied before preserve.
			markDefaultsComplete()
			runFullMapMigrations = true
		}
	default:
		storedPluginConfig = p.API.GetPluginConfig()
		applyCommittedSettingPins(configuration, storedPluginConfig)
	}

	if runFullMapMigrations {
		// One-shot: older builds defaulted Require bot Terms to on. Schema default
		// is now off (opt-in). Runs after legacy-default re-pin so a Terms save
		// cannot race ahead and persist the new TwoStep / AllowCustom / pending /
		// audit defaults on an upgrade that must keep the pre-0.8 values.
		// Upgrades that never persisted the toggle keep Terms on; fresh installs stay off.
		if preserved, _ := p.API.KVGet(kvBotComplianceEnabledPreserveV1); preserved == nil {
			// priorInstall can be false on an upgrade peer that saw "done" via the
			// looksLikePrior recheck while the claimer still had not run Terms.
			// Also cover claimer crash after markDefaultsComplete. Do not mark the
			// Terms one-shot complete unless Terms is already persisted or this
			// claimer classified a fresh install.
			termsPrior := priorInstall ||
				looksLikePriorPluginInstallConfig(storedPluginConfig) ||
				p.upgradeTermsPreservePending(storedPluginConfig)
			if !hasPersistedBotComplianceEnabled(storedPluginConfig) && termsPrior {
				configuration.BotComplianceEnabled = true
				_ = p.API.KVSet(kvBotComplianceEnabledPreserveV1, []byte("1"))
				// Roll back both one-shots on failure. Leaving kvNewInstallDefaultsV1
				// set would make the next load treat this upgrade as fresh (migration
				// KV no longer counts), mark Terms preserve done, and never retry.
				rollbackBotCompliancePreserve := func() {
					_ = p.API.KVDelete(kvBotComplianceEnabledPreserveV1)
					_ = p.API.KVDelete(kvNewInstallDefaultsV1)
				}
				if cfgMap, mapErr := configurationToMap(configuration); mapErr != nil {
					rollbackBotCompliancePreserve()
					p.API.LogWarn("channel-requests: failed to serialize config for BotComplianceEnabled preserve",
						"error", mapErr.Error())
				} else {
					withLegacyStatement(cfgMap)
					if appErr := p.API.SavePluginConfig(cfgMap); appErr != nil {
						rollbackBotCompliancePreserve()
						p.API.LogWarn("channel-requests: failed to persist BotComplianceEnabled preserve",
							"error", appErr.Error())
					} else {
						sectionDefaultsDirty = false
						p.API.LogInfo("channel-requests: preserved Require bot Terms acceptance=true for upgrade that never stored the setting")
					}
				}
			} else if hasPersistedBotComplianceEnabled(storedPluginConfig) || (claimed && !priorInstall && !termsPrior) {
				_ = p.API.KVSet(kvBotComplianceEnabledPreserveV1, []byte("1"))
			}
		}

		// In-memory: convert a legacy BotComplianceStatement into sections even
		// when Terms persistence rolled back (BotComplianceEnabled may still be
		// true locally). Persistence of that conversion stays behind the Terms
		// marker so fresh HA peers cannot plant upgrade-looking KV flags.
		statementMigratedLocally := false
		if migrated, _ := p.API.KVGet(kvBotComplianceStatementMigrated); migrated == nil {
			statement := legacyBotComplianceStatement(storedPluginConfig)
			sectionsEmpty := strings.TrimSpace(configuration.BotComplianceSections) == ""
			if sectionsEmpty && statement != "" {
				migratedSections := []botComplianceSection{{
					ID:       "statement",
					Title:    "Terms and Conditions",
					Text:     statement,
					Required: true,
				}}
				if packed, err := json.Marshal(migratedSections); err != nil {
					p.API.LogWarn("channel-requests: failed to serialize BotComplianceStatement migration",
						"error", err.Error())
				} else {
					configuration.BotComplianceSections = string(packed)
					statementMigratedLocally = true
				}
			}
		}

		// Prefix/statement KV flags are upgrade evidence for Terms recovery. Do
		// not write them while Terms is still undecided — a fresh HA peer that
		// deferred the Terms marker must not plant flags the claimer would
		// treat as an older install (and wrongly enable Terms).
		termsDecided, _ := p.API.KVGet(kvBotComplianceEnabledPreserveV1)
		if termsDecided != nil {
			// One-shot: persisted ChannelNamePrefixes keep their old |24 default
			// across plugin uploads. Rewrite those to |48 and SavePluginConfig so
			// System Console + runtime enforcement both see the new default.
			// KV flag is set before SavePluginConfig to break the re-entry loop;
			// cleared again if persistence fails so the next config load retries.
			if migrated, _ := p.API.KVGet(kvPrefixMaxLenV48); migrated == nil {
				if bumped, changed := bumpLegacyDefaultSuffixMax(configuration.ChannelNamePrefixes); changed {
					configuration.ChannelNamePrefixes = bumped
					_ = p.API.KVSet(kvPrefixMaxLenV48, []byte("1"))
					if cfgMap, mapErr := configurationToMap(configuration); mapErr != nil {
						_ = p.API.KVDelete(kvPrefixMaxLenV48)
						p.API.LogWarn("channel-requests: failed to serialize config for prefix max-length migration",
							"error", mapErr.Error())
					} else {
						withLegacyStatement(cfgMap)
						if appErr := p.API.SavePluginConfig(cfgMap); appErr != nil {
							_ = p.API.KVDelete(kvPrefixMaxLenV48)
							p.API.LogWarn("channel-requests: failed to persist prefix max-length migration",
								"error", appErr.Error())
						} else {
							sectionDefaultsDirty = false
							p.API.LogInfo("channel-requests: migrated ChannelNamePrefixes suffix max from 24 to 48")
						}
					}
				} else {
					_ = p.API.KVSet(kvPrefixMaxLenV48, []byte("1"))
				}
			}

			// Persist the in-memory statement→sections conversion (or mark that
			// there was nothing to convert) once Terms is decided. If sections
			// already exist but the legacy key remains (partial earlier save),
			// clear the legacy key before completing the one-shot.
			if migrated, _ := p.API.KVGet(kvBotComplianceStatementMigrated); migrated == nil {
				legacyStatement := legacyBotComplianceStatement(storedPluginConfig)
				_, sectionsValid := parseBotComplianceSections(configuration.BotComplianceSections)
				// Only clear the recoverable legacy statement when sections are
				// usable (local conversion or already-valid pack). Malformed
				// sections leave migration pending so the legacy text remains.
				needLegacyClear := legacyStatement != "" && (statementMigratedLocally || sectionsValid)
				if needLegacyClear {
					_ = p.API.KVSet(kvBotComplianceStatementMigrated, []byte("1"))
					if cfgMap, mapErr := configurationToMap(configuration); mapErr != nil {
						_ = p.API.KVDelete(kvBotComplianceStatementMigrated)
						p.API.LogWarn("channel-requests: failed to serialize config for BotComplianceStatement migration",
							"error", mapErr.Error())
					} else {
						// Clear both casings: configurationToMap lowercases keys,
						// and older stores may still hold the PascalCase form.
						delete(cfgMap, "BotComplianceStatement")
						delete(cfgMap, "botcompliancestatement")
						cfgMap["botcompliancestatement"] = ""
						if appErr := p.API.SavePluginConfig(cfgMap); appErr != nil {
							_ = p.API.KVDelete(kvBotComplianceStatementMigrated)
							p.API.LogWarn("channel-requests: failed to persist BotComplianceStatement migration",
								"error", appErr.Error())
						} else {
							sectionDefaultsDirty = false
							if statementMigratedLocally {
								p.API.LogInfo("channel-requests: migrated BotComplianceStatement into BotComplianceSections")
							}
						}
					}
				} else if legacyStatement == "" {
					_ = p.API.KVSet(kvBotComplianceStatementMigrated, []byte("1"))
				}
			}
		}
	}

	// Persist section-schema defaults applied at the start of this load when
	// no earlier SavePluginConfig already wrote them. Mattermost servers that
	// predate MM-68276 only apply top-level settings_schema.settings defaults;
	// with the console redesign every setting lives under sections, so bools
	// that default true would otherwise load as false (notably 11.3).
	//
	// Merge only still-missing keys into a fresh GetPluginConfig snapshot so
	// an HA peer that already re-pinned legacy defaults is not overwritten by
	// this node's full local configurationToMap (usergroup/10/all). An atomic
	// short-lived lock keeps two nodes from racing last-writer-wins on that
	// same patch; the holder re-reads under the lock before saving.
	// Skip when the defaults claim failed: classification is unknown and a
	// merge-save could stick the wrong schema defaults.
	if sectionDefaultsDirty && claimErr == nil {
		p.persistMissingSectionDefaults(configuration, priorInstall)
	}

	// Peer pins were applied above for prior-claim / lost-race. Do not re-read
	// GetPluginConfig after this node's own migration bumps: the store can lag
	// SavePluginConfig, and a failed Save still keeps the in-memory value for
	// the rest of this load.

	if raw := strings.TrimSpace(configuration.BotComplianceSections); raw != "" {
		if _, ok := parseBotComplianceSections(raw); !ok {
			p.API.LogError("channel-requests: BotComplianceSections is invalid; bot submissions that require Terms are blocked until an admin fixes Custom Terms",
				"length", len(raw))
		}
	}

	// Parse the new prefix-list setting. Each non-blank line is a
	// pipe-delimited entry: "prefix|description|optional_regex". Bad
	// entries are logged and skipped rather than failing the whole
	// activation — a typo in one line should not wedge the plugin.
	configuration.prefixes = parsePrefixList(configuration.ChannelNamePrefixes, p.API.LogError)
	configuration.prefixDefaults = parsePrefixDefaults(configuration.ChannelPrefixDefaults, configuration.prefixes, p.API.LogError)
	configuration.maxPending = parseNonNegativeInt(configuration.MaxPendingRequestsPerUser, defaultMaxPendingRequests, maxPendingRequestsLimit, "MaxPendingRequestsPerUser", p.API.LogWarn)
	configuration.expiryDays = parseNonNegativeInt(configuration.RequestExpiryDays, defaultRequestExpiryDays, maxRequestExpiryDays, "RequestExpiryDays", p.API.LogWarn)
	configuration.tokenLifetimeMonths = parseTokenLifetimeMonths(configuration.BotTokenLifetimeMonths, p.API.LogWarn)
	applySecurityPoolDefaults(configuration)

	// Detect PerTeamApprovalChannels being enabled for the first time so we can
	// backfill channels for teams that existed before the setting was toggled on.
	// Only triggers on a real false→true change after a previous configuration
	// exists — OnConfigurationChange runs before OnActivate, and the first load
	// must not race botUserID or duplicate the OnActivate sweep.
	p.configurationLock.RLock()
	hadPrevConfig := p.configuration != nil
	prevPerTeamEnabled := false
	prevTwoStep := ""
	prevApprovalTeam := ""
	prevAllowTAApprovers := false
	prevAllowTATeamRequests := false
	if hadPrevConfig {
		prevPerTeamEnabled = p.configuration.PerTeamApprovalChannels
		prevTwoStep = twoStepPoolFingerprint(p.configuration)
		prevApprovalTeam = strings.TrimSpace(p.configuration.ApprovalTeam)
		prevAllowTAApprovers = p.configuration.AllowTeamAdminApprovers
		prevAllowTATeamRequests = p.configuration.AllowApprovalTeamAdminsForTeamRequests
	}
	p.configurationLock.RUnlock()

	p.setConfiguration(configuration)

	// A newly selected Approval team is recorded on its next use.
	approvalTeamChanged := hadPrevConfig && strings.TrimSpace(configuration.ApprovalTeam) != prevApprovalTeam
	if approvalTeamChanged {
		p.forgetApprovalTeam()
	}
	taVisibilityTogglesChanged := hadPrevConfig &&
		(configuration.AllowTeamAdminApprovers != prevAllowTAApprovers ||
			configuration.AllowApprovalTeamAdminsForTeamRequests != prevAllowTATeamRequests)

	if hadPrevConfig && configuration.PerTeamApprovalChannels && !prevPerTeamEnabled {
		go p.ensureAllTeamApprovalChannels()
	}
	// When Approval team changes, strip seeded TAs from the previous team's
	// primary channels first — syncPrimaryTeamAdminVisibility only touches
	// the new team. Toggle flips still reseed the current team only.
	if approvalTeamChanged {
		prevTeam := prevApprovalTeam
		newTeam := strings.TrimSpace(configuration.ApprovalTeam)
		go func() {
			defer p.logRecoveredPanic("primary ticket channel ensure")
			if prevTeam != "" {
				p.evictStalePrimaryVisibilityForNamedTeam(prevTeam)
			}
			if newTeam != "" && p.botUserID != "" {
				// Set the new Approval team up now rather than on the first
				// request or the next restart: all shared ticket channels,
				// System Admins in each, and the security pool in bot and
				// webhook channels, whatever the Team Admin toggles say.
				for _, ch := range p.primaryTicketChannels() {
					p.addSystemAdminsToChannel(ch.Id)
				}
				p.syncTwoStepApproverChannels()
			}
			if newTeam != "" {
				p.syncPrimaryTeamAdminVisibility()
			}
			// The old Approval team's root channel is now a per-team one, and
			// the new team's per-team channel is now the root one.
			if p.botUserID != "" {
				p.syncApprovalChannelDisplayNames()
			}
		}()
	} else if taVisibilityTogglesChanged && strings.TrimSpace(configuration.ApprovalTeam) != "" {
		go func() {
			defer p.logRecoveredPanic("primary ticket channel ensure")
			p.syncPrimaryTeamAdminVisibility()
		}()
	}
	// Reseed bot/webhook channels when two-step pool settings change (mode,
	// group names, or attribute names) so newly configured security approvers
	// are added without a plugin restart.
	if hadPrevConfig && twoStepPoolFingerprint(configuration) != prevTwoStep {
		go func() {
			defer p.logRecoveredPanic("two-step approver channel sync")
			p.ensureApproverSecurityGroup()
			p.syncTwoStepApproverChannels()
		}()
	}

	if err := p.syncMCPServer(); err != nil {
		p.API.LogError("channel-requests: failed to apply the MCP setting", "error", err.Error())
	}

	return nil
}

// applySecurityPoolDefaults fills blank security pool names for the active
// mode so attribute/usergroup always have a required pool handle.
func applySecurityPoolDefaults(c *configuration) {
	if c == nil {
		return
	}
	switch c.twoStepMode() {
	case twoStepModeUserGroup:
		if strings.TrimSpace(c.SecurityApproverGroup) == "" {
			c.SecurityApproverGroup = defaultSecurityApproverGroup
		}
	case twoStepModeAttribute:
		if strings.TrimSpace(c.SecurityApproverAttribute) == "" {
			c.SecurityApproverAttribute = defaultSecurityApproverAttribute
		}
	}
}

// twoStepPoolFingerprint captures the settings that control who must be in the
// bot/webhook approval channels.
func twoStepPoolFingerprint(c *configuration) string {
	if c == nil {
		return ""
	}
	return strings.Join([]string{
		c.twoStepMode(),
		strings.TrimSpace(c.SecurityApproverGroup),
		strings.TrimSpace(c.SecurityApproverAttribute),
		strconv.FormatBool(c.AllowCustomApproverGroups),
	}, "|")
}

// parseNonNegativeInt parses a whole-number setting. A blank value means the
// default; anything that isn't a whole number 0 or greater is logged and
// also falls back to the default. Values above max are logged and capped.
func parseNonNegativeInt(raw string, def, maxValue int, key string, logWarn func(msg string, keyValuePairs ...any)) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	// isPositiveInt only checks for digits, so it also rejects signs.
	n, err := strconv.Atoi(raw)
	if err != nil || !isPositiveInt(raw) {
		logWarn("channel-requests: setting must be a whole number 0 or greater; using the default", "setting", key, "value", raw, "default", def)
		return def
	}
	if n > maxValue {
		logWarn("channel-requests: setting is above its maximum; using the maximum", "setting", key, "value", raw, "maximum", maxValue)
		return maxValue
	}
	return n
}

// parseTokenLifetimeMonths parses the Bot token lifetime setting. The
// dropdown only offers 1 to 12, so anything else came from config.json and
// falls back to the default.
func parseTokenLifetimeMonths(raw string, logWarn func(msg string, keyValuePairs ...any)) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultBotTokenLifetime
	}
	n, err := strconv.Atoi(raw)
	if err != nil || !isPositiveInt(raw) || n < 1 || n > maxBotTokenLifetime {
		logWarn("channel-requests: bot token lifetime must be 1 to 12 months; using the default",
			"setting", "BotTokenLifetimeMonths", "value", raw, "default", defaultBotTokenLifetime)
		return defaultBotTokenLifetime
	}
	return n
}

// bumpLegacyDefaultSuffixMax rewrites numeric third fields equal to the
// previous shipped default (24) up to the current default (48). Custom
// lengths (16, 32, …) are left alone. Comment/blank lines are preserved.
func bumpLegacyDefaultSuffixMax(raw string) (string, bool) {
	if raw == "" {
		return raw, false
	}
	legacy := strconv.Itoa(legacyDefaultSuffixMax)
	current := strconv.Itoa(currentDefaultSuffixMax)
	lines := strings.Split(raw, "\n")
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		parts := strings.SplitN(trimmed, "|", 3)
		if len(parts) < 3 {
			continue
		}
		if strings.TrimSpace(parts[2]) != legacy {
			continue
		}
		lines[i] = strings.TrimSpace(parts[0]) + "|" + strings.TrimSpace(parts[1]) + "|" + current
		changed = true
	}
	if !changed {
		return raw, false
	}
	return strings.Join(lines, "\n"), true
}

// legacyBotComplianceStatement reads the pre-sections BotComplianceStatement
// key from the persisted plugin config map (removed from the settings schema).
func legacyBotComplianceStatement(cfg map[string]any) string {
	if cfg == nil {
		return ""
	}
	for _, key := range []string{"BotComplianceStatement", "botcompliancestatement"} {
		if v, ok := cfg[key].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// hasPersistedBotComplianceEnabled reports whether the admin (or a prior
// save) wrote BotComplianceEnabled explicitly. Mattermost map keys may be
// either schema casing.
func hasPersistedBotComplianceEnabled(cfg map[string]any) bool {
	if cfg == nil {
		return false
	}
	for _, key := range []string{"BotComplianceEnabled", "botcomplianceenabled"} {
		if _, ok := cfg[key]; ok {
			return true
		}
	}
	return false
}

// priorInstallMigrationKVKeys are one-shot flags older builds set on first
// activation. Their presence means the plugin already ran on this server, even
// when plugin settings were never saved (ApprovalTeam blank, etc.).
var priorInstallMigrationKVKeys = []string{
	kvPrefixMaxLenV48,
	kvBotComplianceStatementMigrated,
	kvBotComplianceEnabledPreserveV1,
}

// looksLikePriorPluginInstall is true when this server already ran an older
// Request Hub build, or still carries a legacy BotComplianceStatement /
// non-empty BotComplianceSections. ApprovalTeam or Allow* alone are not
// enough: e2e and first-console setup often seed those before enable on a
// fresh install, which must keep the new schema defaults.
//
// Migration one-shot KV flags (prefix/compliance) only count while
// kvNewInstallDefaultsV1 is unset — that is the upgrade window where an
// older build activated but settings were never saved. Fresh installs also
// write those same flags in the same OnConfigurationChange pass; once
// kvNewInstallDefaultsV1 is set they no longer distinguish upgrade from
// fresh, so a failed section-defaults persist can retry with the new
// schema defaults instead of sticking on legacy attribute mode.
// A failed BotComplianceEnabled preserve clears kvNewInstallDefaultsV1 so
// that upgrade window opens again for retry.
func (p *Plugin) looksLikePriorPluginInstall(cfg map[string]any) bool {
	if looksLikePriorPluginInstallConfig(cfg) {
		return true
	}
	// Only "done" closes the upgrade window. An in-progress claim ("1") must
	// still let migration KV count as prior so a peer can finish preserve.
	if migrated, _ := p.API.KVGet(kvNewInstallDefaultsV1); string(migrated) == newInstallDefaultsComplete {
		return false
	}
	for _, key := range priorInstallMigrationKVKeys {
		if v, _ := p.API.KVGet(key); v != nil {
			// A fresh-install peer can write these same flags and then "done"
			// between our first marker read and this flag read. Recheck so we
			// do not treat a completed fresh install as an upgrade (which
			// would skip schema defaults such as usergroup mode).
			if migrated, _ := p.API.KVGet(kvNewInstallDefaultsV1); string(migrated) == newInstallDefaultsComplete {
				return false
			}
			return true
		}
	}
	return false
}

// upgradeTermsPreservePending is true when defaults are already "done" but the
// Terms one-shot never ran, and older migration KV (prefix / statement) shows
// this was an upgrade — not a fresh install still between markDefaultsComplete
// and the Terms else-branch. Fresh installs write those flags only after Terms.
func (p *Plugin) upgradeTermsPreservePending(stored map[string]any) bool {
	if hasPersistedBotComplianceEnabled(stored) {
		return false
	}
	migrated, _ := p.API.KVGet(kvNewInstallDefaultsV1)
	if string(migrated) != newInstallDefaultsComplete {
		return false
	}
	if preserved, _ := p.API.KVGet(kvBotComplianceEnabledPreserveV1); preserved != nil {
		return false
	}
	if looksLikePriorPluginInstallConfig(stored) {
		return true
	}
	for _, key := range []string{kvPrefixMaxLenV48, kvBotComplianceStatementMigrated} {
		if v, _ := p.API.KVGet(key); v != nil {
			return true
		}
	}
	return false
}

// looksLikePriorPluginInstallConfig is the config-only half (no KV). Used by
// unit tests of content markers and by applyMissingSectionSchemaDefaults when
// the caller already resolved the KV signal.
func looksLikePriorPluginInstallConfig(cfg map[string]any) bool {
	if len(cfg) == 0 {
		return false
	}
	if legacyBotComplianceStatement(cfg) != "" {
		return true
	}
	for _, key := range []string{
		"BotComplianceSections", "botcompliancesections",
	} {
		if v, ok := cfg[key]; ok && !isEmptyPluginSetting(v) {
			return true
		}
	}
	return false
}

func isEmptyPluginSetting(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case bool:
		return false
	default:
		return false
	}
}

// applyMissingSectionSchemaDefaults fills schema defaults for settings that
// live under settings_schema.sections when the server never wrote them.
// Compensates for Mattermost versions that only default top-level
// settings_schema.settings (fixed in MM-68276). Mutates c; returns whether
// anything changed. Callers should persist when true so later loads and
// withPluginConfig snapshots see the values.
//
// Request-type Allow* toggles are always filled when missing — even on prior
// installs (e2e seeds ApprovalTeam before enable). Settings that overlap
// preserveLegacySettingDefaults only get the new schema defaults on blank
// first enables so upgrades keep pre-0.8 values.
func applyMissingSectionSchemaDefaults(c *configuration, stored map[string]any) bool {
	return applyMissingSectionSchemaDefaultsWithPrior(c, stored, looksLikePriorPluginInstallConfig(stored))
}

func applyMissingSectionSchemaDefaultsWithPrior(c *configuration, stored map[string]any, priorInstall bool) bool {
	changed := false
	setBool := func(key string, dest *bool, def bool) {
		if hasPersistedPluginSetting(stored, key) {
			return
		}
		// Only fill the schema default when Load left the zero value. An
		// in-memory true (server already applied defaults) still needs a
		// persist so withPluginConfig snapshots see the key.
		if !*dest && def {
			*dest = true
			changed = true
			return
		}
		if *dest == def {
			changed = true
		}
	}
	setString := func(key string, dest *string, def string) {
		if hasPersistedPluginSetting(stored, key) {
			return
		}
		// Never overwrite a non-empty loaded value (tests and servers that
		// already applied defaults). Only fill blanks left by the MM-68276 gap.
		if strings.TrimSpace(*dest) != "" {
			if *dest == def {
				changed = true
			}
			return
		}
		*dest = def
		changed = true
	}

	// PerTeamApprovalChannels matches the schema default (true). OnConfigurationChange
	// only starts ensureAllTeamApprovalChannels on a real false→true flip after a
	// prior config exists; fresh first loads and tests that persist the key via
	// stubLoadConfiguration do not race the sweep.
	setBool("PerTeamApprovalChannels", &c.PerTeamApprovalChannels, true)
	setBool("AllowChannelRequests", &c.AllowChannelRequests, true)
	setBool("AllowChannelAdminRequests", &c.AllowChannelAdminRequests, true)
	setBool("AllowTeamRequests", &c.AllowTeamRequests, true)
	setBool("AllowTeamAdminRequests", &c.AllowTeamAdminRequests, true)
	setBool("AllowTeamMemberRequests", &c.AllowTeamMemberRequests, true)
	setBool("AllowBotTokenRequests", &c.AllowBotTokenRequests, true)
	setBool("AllowWebhookRequests", &c.AllowWebhookRequests, true)
	setBool("AllowBugReportRequests", &c.AllowBugReportRequests, true)
	setBool("AllowBotTransferRequests", &c.AllowBotTransferRequests, true)
	setBool("AllowWebhookTransferRequests", &c.AllowWebhookTransferRequests, true)
	setBool("AllowUserGroupRequests", &c.AllowUserGroupRequests, true)

	setString("SecurityApproverGroup", &c.SecurityApproverGroup, defaultSecurityApproverGroup)
	setString("SecurityApproverAttribute", &c.SecurityApproverAttribute, defaultSecurityApproverAttribute)
	setString("BotQuestionnaireCardFields", &c.BotQuestionnaireCardFields, "data")

	// Fresh installs only: upgrades rely on preserveLegacySettingDefaults for
	// these four so a missing key keeps the pre-0.8 value instead of the new
	// schema default.
	if !priorInstall {
		setBool("AllowCustomApproverGroups", &c.AllowCustomApproverGroups, false)
		setString("TwoStepApproverMode", &c.TwoStepApproverMode, twoStepModeUserGroup)
		setString("MaxPendingRequestsPerUser", &c.MaxPendingRequestsPerUser, "10")
		setString("AuditChannelDetail", &c.AuditChannelDetail, "all")
	}

	return changed
}

// persistMissingSectionDefaults merges still-missing section schema defaults
// into a fresh GetPluginConfig snapshot under a short-lived atomic lock.
func (p *Plugin) persistMissingSectionDefaults(c *configuration, priorInstall bool) {
	freshStored := p.API.GetPluginConfig()
	patch, patchErr := missingSectionDefaultsPatch(c, freshStored, priorInstall)
	switch {
	case patchErr != nil:
		p.API.LogWarn("channel-requests: failed to build section schema defaults patch",
			"error", patchErr.Error())
		return
	case len(patch) == 0:
		return
	}

	claimed, claimErr := p.API.KVSetWithOptions(kvSectionDefaultsPersistLockV1, []byte("1"), model.PluginKVSetOptions{
		Atomic:          true,
		OldValue:        nil,
		ExpireInSeconds: sectionDefaultsPersistLockTTL,
	})
	if claimErr != nil {
		p.API.LogWarn("channel-requests: failed to claim section schema defaults persist lock",
			"error", claimErr.Error())
		return
	}
	if !claimed {
		// Another node is persisting (or just finished). Missing keys will
		// be filled on the next config load if that save fails.
		return
	}
	defer func() { _ = p.API.KVDelete(kvSectionDefaultsPersistLockV1) }()

	// Re-read under the lock so we merge against the latest peer write.
	freshStored = p.API.GetPluginConfig()
	patch, patchErr = missingSectionDefaultsPatch(c, freshStored, priorInstall)
	switch {
	case patchErr != nil:
		p.API.LogWarn("channel-requests: failed to rebuild section schema defaults patch under lock",
			"error", patchErr.Error())
		return
	case len(patch) == 0:
		return
	}

	merged := clonePluginConfigMap(freshStored)
	maps.Copy(merged, patch)
	if appErr := p.API.SavePluginConfig(merged); appErr != nil {
		p.API.LogWarn("channel-requests: failed to persist section schema defaults",
			"error", appErr.Error())
		return
	}
	p.API.LogInfo("channel-requests: applied settings_schema.sections defaults missing from server config")
}

// missingSectionDefaultsPatch returns only the schema-default keys that are
// still absent from stored, with values taken from c (already filled in
// memory). Used for the HA-safe final SavePluginConfig so peers that already
// wrote legacy pins are not overwritten by a full local snapshot.
func missingSectionDefaultsPatch(c *configuration, stored map[string]any, priorInstall bool) (map[string]any, error) {
	full, err := configurationToMap(c)
	if err != nil {
		return nil, err
	}
	keys := []string{
		"perteamapprovalchannels",
		"allowchannelrequests", "allowchanneladminrequests",
		"allowteamrequests", "allowteamadminrequests", "allowteammemberrequests",
		"allowbottokenrequests", "allowwebhookrequests", "allowbugreportrequests",
		"allowbottransferrequests", "allowwebhooktransferrequests",
		"allowusergrouprequests",
		"securityapprovergroup", "securityapproverattribute",
		"botquestionnairecardfields",
	}
	if !priorInstall {
		keys = append(keys,
			"allowcustomapprovergroups", "twostepapprovermode",
			"maxpendingrequestsperuser", "auditchanneldetail",
		)
	}
	patch := make(map[string]any)
	for _, key := range keys {
		if hasPersistedPluginSetting(stored, key) {
			continue
		}
		if v, ok := full[key]; ok {
			patch[key] = v
		}
	}
	return patch, nil
}

func clonePluginConfigMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	maps.Copy(out, in)
	return out
}

// preserveLegacySettingDefaults re-pins the pre-0.8 defaults on an install
// that predates the schema-default change and never persisted these keys, so
// swapping in the new bundle does not silently alter behavior. It mutates c
// and reports whether anything changed. Fresh installs (no prior-install
// markers) keep the new defaults the server already applied from the schema.
func preserveLegacySettingDefaults(c *configuration, stored map[string]any, priorInstall bool) bool {
	if !priorInstall {
		return false
	}
	changed := false
	if !hasPersistedPluginSetting(stored, "TwoStepApproverMode") {
		c.TwoStepApproverMode = legacyTwoStepApproverMode
		changed = true
	}
	// Old default-off kept the security pool to LDAP/synced groups only.
	// Flipping to on would let anyone who can manage a custom group self-add
	// as a security approver, so re-pin off for upgrades.
	if !hasPersistedPluginSetting(stored, "AllowCustomApproverGroups") {
		c.AllowCustomApproverGroups = false
		changed = true
	}
	// Missing, blank, or invalid values previously fell back to 5. Re-pin the
	// string so parseNonNegativeInt keeps that upgrade behavior (fresh installs
	// never reach this path).
	if shouldPreserveLegacyMaxPending(stored) {
		c.MaxPendingRequestsPerUser = legacyMaxPendingRequestsPerUser
		changed = true
	}
	if !hasPersistedPluginSetting(stored, "AuditChannelDetail") {
		c.AuditChannelDetail = legacyAuditChannelDetail
		changed = true
	}
	return changed
}

// shouldPreserveLegacyMaxPending is true when an upgrade never stored a valid
// pending limit (missing, blank, or non-numeric / out of range).
func shouldPreserveLegacyMaxPending(stored map[string]any) bool {
	raw, ok := persistedSettingString(stored, "MaxPendingRequestsPerUser")
	if !ok {
		return true
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	// Match parseNonNegativeInt: signed / non-digit strings are invalid and
	// should keep the pre-0.8 default of 5, not fall through to the fresh
	// default of 10. Plain above-max digits stay for the runtime clamp.
	if !isPositiveInt(raw) {
		return true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return true
	}
	// Above-max numeric values stay for parseNonNegativeInt to clamp; do not
	// rewrite them to the pre-0.8 default of 5.
	return false
}

// applyCommittedSettingPins copies peer-committed settings from stored into c
// so an HA loser publishes the winner's pins instead of its earlier load.
func applyCommittedSettingPins(c *configuration, stored map[string]any) {
	if c == nil || len(stored) == 0 {
		return
	}
	if v, ok := persistedSettingString(stored, "TwoStepApproverMode"); ok && strings.TrimSpace(v) != "" {
		c.TwoStepApproverMode = v
	}
	if v, ok := persistedSettingBool(stored, "AllowCustomApproverGroups"); ok {
		c.AllowCustomApproverGroups = v
	}
	if v, ok := persistedSettingString(stored, "MaxPendingRequestsPerUser"); ok {
		c.MaxPendingRequestsPerUser = v
	}
	if v, ok := persistedSettingString(stored, "AuditChannelDetail"); ok && strings.TrimSpace(v) != "" {
		c.AuditChannelDetail = v
	}
	if v, ok := persistedSettingString(stored, "ChannelNamePrefixes"); ok && strings.TrimSpace(v) != "" {
		c.ChannelNamePrefixes = v
	}
	if v, ok := persistedSettingBool(stored, "BotComplianceEnabled"); ok {
		c.BotComplianceEnabled = v
	}
	if v, ok := persistedSettingString(stored, "BotComplianceSections"); ok {
		c.BotComplianceSections = v
	}
}

func persistedSettingString(cfg map[string]any, key string) (string, bool) {
	v, ok := persistedSettingValue(cfg, key)
	if !ok || v == nil {
		return "", ok
	}
	switch t := v.(type) {
	case string:
		return t, true
	default:
		return fmt.Sprint(t), true
	}
}

func persistedSettingBool(cfg map[string]any, key string) (bool, bool) {
	v, ok := persistedSettingValue(cfg, key)
	if !ok {
		return false, false
	}
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		return strings.EqualFold(strings.TrimSpace(t), "true"), true
	default:
		return false, true
	}
}

func persistedSettingValue(cfg map[string]any, key string) (any, bool) {
	if cfg == nil {
		return nil, false
	}
	if v, ok := cfg[key]; ok {
		return v, true
	}
	want := strings.ToLower(key)
	if v, ok := cfg[want]; ok {
		return v, true
	}
	for k, v := range cfg {
		if strings.ToLower(k) == want {
			return v, true
		}
	}
	return nil, false
}

// hasPersistedPluginSetting reports whether the stored plugin config carries
// key under any casing. System Console lowercases schema keys; older saves
// used the PascalCase schema key; a failed key-case normalize can leave only
// the PascalCase spelling.
func hasPersistedPluginSetting(cfg map[string]any, key string) bool {
	_, ok := persistedSettingValue(cfg, key)
	return ok
}

// configurationToMap JSON-round-trips exported settings into the map shape
// SavePluginConfig expects. Keys are lowercased to match System Console
// (Mattermost lowercases plugin schema keys on read/write). Unexported
// computed fields are omitted.
func configurationToMap(c *configuration) (map[string]any, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[strings.ToLower(k)] = v
	}
	return out, nil
}

// normalizePluginSettingsMap rewrites setting keys to lowercase. When both
// "AllowX" and "allowx" exist, the lowercase value wins (System Console's
// last write). Non-setting keys are kept as-is.
func normalizePluginSettingsMap(raw, canonicalLower map[string]any) (cleaned map[string]any, changed bool) {
	if len(raw) == 0 || len(canonicalLower) == 0 {
		return raw, false
	}
	cleaned = make(map[string]any, len(raw))
	seenLower := make(map[string]struct{}, len(canonicalLower))

	// Prefer exact lowercase keys first so admin saves win over PascalCase.
	for k, v := range raw {
		lk := strings.ToLower(k)
		if _, isSetting := canonicalLower[lk]; !isSetting {
			continue
		}
		if k == lk {
			cleaned[lk] = v
			seenLower[lk] = struct{}{}
		}
	}
	for k, v := range raw {
		lk := strings.ToLower(k)
		if _, isSetting := canonicalLower[lk]; !isSetting {
			cleaned[k] = v
			continue
		}
		if _, have := seenLower[lk]; have {
			continue
		}
		cleaned[lk] = v
		seenLower[lk] = struct{}{}
	}
	if len(cleaned) != len(raw) {
		return cleaned, true
	}
	for k := range raw {
		if ck, ok := cleaned[k]; !ok || ck != raw[k] {
			return cleaned, true
		}
		lk := strings.ToLower(k)
		if _, isSetting := canonicalLower[lk]; isSetting && k != lk {
			return cleaned, true
		}
	}
	return cleaned, false
}

// misCasedPluginSettingKeys lists persisted keys that match a setting under
// case-insensitive compare but are not already lowercase.
func misCasedPluginSettingKeys(raw, canonicalLower map[string]any) []string {
	if len(raw) == 0 || len(canonicalLower) == 0 {
		return nil
	}
	var out []string
	for k := range raw {
		lk := strings.ToLower(k)
		if _, ok := canonicalLower[lk]; ok && k != lk {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// normalizePluginSettingKeyCase rewrites persisted plugin settings to
// lowercase keys. SavePluginConfig re-enters OnConfigurationChange; the
// second pass finds nothing to change and returns immediately.
func (p *Plugin) normalizePluginSettingKeyCase() {
	raw := p.API.GetPluginConfig()
	if len(raw) == 0 {
		return
	}
	canonical, err := configurationToMap(&configuration{})
	if err != nil {
		p.API.LogWarn("channel-requests: could not build canonical settings map", "error", err.Error())
		return
	}
	cleaned, changed := normalizePluginSettingsMap(raw, canonical)
	if !changed {
		return
	}
	moved := misCasedPluginSettingKeys(raw, canonical)
	if appErr := p.API.SavePluginConfig(cleaned); appErr != nil {
		p.API.LogWarn("channel-requests: failed to normalize plugin setting key case",
			"keys", strings.Join(moved, ","), "error", appErr.Error())
		return
	}
	p.API.LogInfo("channel-requests: normalized plugin setting keys to lowercase",
		"keys", strings.Join(moved, ","))
}

// parsePrefixList parses the admin's multi-line prefix-list setting.
// Line format: "prefix|description|third". The THIRD field accepts
// two shapes:
//
//	numeric ("16", "24")         -> treated as a max suffix length.
//	                                Internally compiled as
//	                                [a-z0-9-]{2,N}. This is the format
//	                                the new PrefixEditor UI emits.
//	regex string ("[a-z]+", ...) -> compiled as-is. Backward compat
//	                                with hand-edited configs from
//	                                the pre-editor days.
//
// Empty third field -> no constraint on the suffix (other than MM's
// channel identifier validity check).
//
// Empty lines and comments (# prefix) are skipped. A malformed regex is
// logged and the prefix stays listed but rejects every suffix (fail
// closed), so a typo can't silently lift the naming rule.
func parsePrefixList(raw string, logErr func(msg string, keyValuePairs ...any)) []channelPrefix {
	var out []channelPrefix
	for lineNo, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "|", 3)
		prefix := strings.TrimSpace(parts[0])
		if prefix == "" {
			logErr("channel-requests: skipping prefix entry with empty prefix",
				"line", lineNo+1, "text", line)
			continue
		}
		entry := channelPrefix{Prefix: prefix}
		if len(parts) >= 2 {
			entry.Description = strings.TrimSpace(parts[1])
		}
		if len(parts) >= 3 {
			third := strings.TrimSpace(parts[2])
			if third != "" {
				entry.SuffixPattern, entry.SuffixPatternRaw = compileSuffixRule(third, prefix, logErr)
			}
		}
		out = append(out, entry)
	}
	return out
}

// matchNothing is the suffix rule used when an admin's pattern can't be
// compiled: requests under that prefix are rejected until it's fixed.
var matchNothing = regexp.MustCompile(`[^\s\S]`)

// compileSuffixRule converts the third pipe-field into a compiled regex.
// Returns (matchNothing, third) when the field can't be compiled — the
// caller stores the raw text so error messages reference what the admin
// wrote.
func compileSuffixRule(third, prefix string, logErr func(msg string, keyValuePairs ...any)) (*regexp.Regexp, string) {
	// Numeric shape: treat as max length. Build [a-z0-9-]{2,N}. Cap at
	// 48 so long suffixes fit while leaving room for the prefix under
	// MM's 64-char channel name limit.
	if isPositiveInt(third) {
		n, _ := strconv.Atoi(third)
		if n < 2 {
			n = 2
		}
		if n > 48 {
			n = 48
		}
		// Anchor the pattern so it matches the whole suffix. This lets
		// callers use MatchString directly and avoids leftmost-first
		// surprises (e.g. an alternation like "dev|development" wrongly
		// matching only the "dev" prefix of "development").
		expr := fmt.Sprintf("^(?:[a-z0-9-]{2,%d})$", n)
		re, err := regexp.Compile(expr)
		if err != nil {
			// Shouldn't happen — regex is generated from a bounded int.
			logErr("channel-requests: failed to compile numeric suffix rule",
				"prefix", prefix, "n", third, "error", err.Error())
			return matchNothing, third
		}
		return re, third
	}

	// Legacy regex path. Anchor the admin-supplied pattern so it must
	// match the entire suffix — admins write patterns like [a-z0-9-]{2,16}
	// expecting "the suffix must be exactly this shape". Wrapping in a
	// non-capturing group keeps top-level alternations intact. The pattern
	// must also compile on its own so the wrapping group stays balanced.
	if _, err := regexp.Compile(third); err != nil {
		logErr("channel-requests: invalid suffix regex for prefix; rejecting all suffixes until it's fixed",
			"prefix", prefix, "pattern", third, "error", err.Error())
		return matchNothing, third
	}
	re, err := regexp.Compile("^(?:" + third + ")$")
	if err != nil {
		logErr("channel-requests: invalid suffix regex for prefix; rejecting all suffixes until it's fixed",
			"prefix", prefix, "pattern", third, "error", err.Error())
		return matchNothing, third
	}
	return re, third
}

func isPositiveInt(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
