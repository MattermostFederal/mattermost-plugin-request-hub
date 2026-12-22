package main

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestCompileSuffixRule_FailsClosed(t *testing.T) {
	noopLog := func(string, ...any) {}

	// A regex that doesn't compile rejects every suffix instead of lifting
	// the rule.
	prefixes := parsePrefixList("proj-|Projects|[0-9", noopLog)
	_, err := resolvePrefixedName(prefixes, requestInput{Prefix: "proj-", Name: "anything-goes"})
	require.Error(t, err)

	// An unbalanced pattern is rejected too.
	prefixes = parsePrefixList("proj-|Projects|[0-9]{4})|(.*", noopLog)
	_, err = resolvePrefixedName(prefixes, requestInput{Prefix: "proj-", Name: "anything-goes"})
	require.Error(t, err)
}

func TestSetConfiguration_SamePointerPanics(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	cfg := &configuration{ApprovalTeam: "ops"}
	p.setConfiguration(cfg)

	require.Panics(t, func() { p.setConfiguration(cfg) })
}

func TestOnConfigurationChange_LoadFailure(t *testing.T) {
	api := &plugintest.API{}
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	before := p.getConfiguration()
	api.On("GetPluginConfig").Return(map[string]any{}).Maybe()
	api.On("LoadPluginConfiguration", mock.Anything).Return(testAppErr("bad config"))

	require.ErrorContains(t, p.OnConfigurationChange(), "failed to load plugin configuration")
	// The previous configuration stays in place.
	require.Same(t, before, p.getConfiguration())
}

func TestParsePrefixList_SkipsEmptyPrefix(t *testing.T) {
	var logged []string
	got := parsePrefixList("|No prefix\nteam-|Teams", func(msg string, _ ...any) { logged = append(logged, msg) })

	require.Len(t, got, 1)
	require.Equal(t, "team-", got[0].Prefix)
	require.Equal(t, []string{"channel-requests: skipping prefix entry with empty prefix"}, logged)
}

func TestCompileSuffixRule_ClampsNumericLength(t *testing.T) {
	noopLog := func(string, ...any) {}
	cases := []struct{ in, want string }{
		{"1", "^(?:[a-z0-9-]{2,2})$"},
		{"16", "^(?:[a-z0-9-]{2,16})$"},
		{"99", "^(?:[a-z0-9-]{2,48})$"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			re, raw := compileSuffixRule(tc.in, "team-", noopLog)
			require.Equal(t, tc.want, re.String())
			require.Equal(t, tc.in, raw)
		})
	}
	require.False(t, isPositiveInt(""))
}

func TestParseNonNegativeInt(t *testing.T) {
	cases := []struct {
		raw    string
		want   int
		warned bool
	}{
		{raw: "", want: 7},
		{raw: "  ", want: 7},
		{raw: "12", want: 12},
		{raw: " 3 ", want: 3},
		{raw: "0", want: 0},
		{raw: "-1", want: 7, warned: true},
		{raw: "five", want: 7, warned: true},
		{raw: "2.5", want: 7, warned: true},
		{raw: "+5", want: 7, warned: true},
		{raw: "100", want: 100},
		{raw: "101", want: 100, warned: true},
		{raw: "99999999999999", want: 100, warned: true},
		{raw: "999999999999999999999", want: 7, warned: true},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			warned := false
			got := parseNonNegativeInt(tc.raw, 7, 100, "Setting", func(string, ...any) { warned = true })
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.warned, warned)
		})
	}
}

func TestConfigurationAllowsChannelName(t *testing.T) {
	noop := func(string, ...any) {}
	opsRule, opsRaw := compileSuffixRule("[a-z]+", "team-ops-", noop)
	config := &configuration{prefixes: []channelPrefix{
		{Prefix: "team-"},
		{Prefix: "team-ops-", SuffixPattern: opsRule, SuffixPatternRaw: opsRaw},
		{Prefix: "proj-", SuffixPattern: matchNothing},
	}}

	require.True(t, config.allowsChannelName("team-marketing"))
	require.True(t, config.allowsChannelName("team-ops-oncall"))
	// The longest matching prefix decides which rule applies.
	require.False(t, config.allowsChannelName("team-ops-42"))
	require.False(t, config.allowsChannelName("team-"))
	require.False(t, config.allowsChannelName("proj-alpha"))
	require.False(t, config.allowsChannelName("eng-alpha"))
	require.False(t, (&configuration{}).allowsChannelName("team-marketing"))
}

func TestOnConfigurationChange_ParsesRequestLimits(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	// newTestPlugin leaves PerTeam off; pin it on so section defaults do not
	// false→true flip and start ensureAllTeamApprovalChannels in the background.
	prior := *p.getConfiguration()
	prior.PerTeamApprovalChannels = true
	p.setConfiguration(&prior)
	api.On("GetPluginConfig").Return(map[string]any{}).Maybe()
	api.On("KVGet", kvNewInstallDefaultsV1).Return([]byte(newInstallDefaultsDone), nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return([]byte("1"), nil).Maybe()
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return([]byte("1"), nil).Maybe()
	api.On("KVSetWithOptions", kvSectionDefaultsPersistLockV1, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVDelete", kvSectionDefaultsPersistLockV1).Return(nil).Maybe()

	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		dest := args.Get(0).(*configuration)
		dest.TwoStepApproverMode = twoStepModeSystemAdmin
		dest.PerTeamApprovalChannels = true
		dest.MaxPendingRequestsPerUser = "2"
		dest.RequestExpiryDays = "soon"
	}).Return(nil)

	require.NoError(t, p.OnConfigurationChange())
	require.Equal(t, 2, p.getConfiguration().MaxPending())
	require.Equal(t, defaultRequestExpiryDays, p.getConfiguration().ExpiryDays())
	// A blank token lifetime means the one-year default.
	require.Equal(t, defaultBotTokenLifetime, p.getConfiguration().TokenLifetimeMonths())
	api.AssertCalled(t, "LogWarn", "channel-requests: setting must be a whole number 0 or greater; using the default",
		"setting", "RequestExpiryDays", "value", "soon", "default", defaultRequestExpiryDays)
}

func TestOnConfigurationChange_CapsRequestLimits(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	defer api.AssertExpectations(t)
	p := newTestPlugin(api)
	prior := *p.getConfiguration()
	prior.PerTeamApprovalChannels = true
	p.setConfiguration(&prior)
	api.On("GetPluginConfig").Return(map[string]any{}).Maybe()
	api.On("KVGet", kvNewInstallDefaultsV1).Return([]byte(newInstallDefaultsDone), nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return([]byte("1"), nil).Maybe()
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return([]byte("1"), nil).Maybe()
	api.On("KVSetWithOptions", kvSectionDefaultsPersistLockV1, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVDelete", kvSectionDefaultsPersistLockV1).Return(nil).Maybe()
	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		dest := args.Get(0).(*configuration)
		dest.TwoStepApproverMode = twoStepModeSystemAdmin
		dest.PerTeamApprovalChannels = true
		dest.MaxPendingRequestsPerUser = "5000"
		dest.RequestExpiryDays = "99999999999999"
	}).Return(nil)

	require.NoError(t, p.OnConfigurationChange())
	require.Equal(t, maxPendingRequestsLimit, p.getConfiguration().MaxPending())
	require.Equal(t, maxRequestExpiryDays, p.getConfiguration().ExpiryDays())
	require.False(t, requestExpired(model.GetMillis()-day, p.getConfiguration().ExpiryDays(), model.GetMillis()))
}

func TestParseTokenLifetimeMonths(t *testing.T) {
	for raw, tc := range map[string]struct {
		want int
		warn bool
	}{
		"":     {want: defaultBotTokenLifetime},
		"1":    {want: 1},
		"6\n":  {want: 6},
		"12":   {want: 12},
		"0":    {want: defaultBotTokenLifetime, warn: true},
		"13":   {want: defaultBotTokenLifetime, warn: true},
		"-3":   {want: defaultBotTokenLifetime, warn: true},
		"year": {want: defaultBotTokenLifetime, warn: true},
	} {
		t.Run(raw, func(t *testing.T) {
			warned := false
			require.Equal(t, tc.want, parseTokenLifetimeMonths(raw, func(string, ...any) { warned = true }))
			require.Equal(t, tc.warn, warned)
		})
	}
}

func TestTokenLifetimeMonths_UnparsedConfigUsesDefault(t *testing.T) {
	require.Equal(t, defaultBotTokenLifetime, (&configuration{}).TokenLifetimeMonths())
}

func TestOnConfigurationChange_PreservesLegacyDefaultsOnUpgrade(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	// Upgrade: the server applied the new v0.8 schema defaults because these
	// keys were never persisted.
	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.ApprovalTeam = "appteam"
		cfg.ChannelNamePrefixes = "ops-|Ops|32"
		cfg.TwoStepApproverMode = twoStepModeUserGroup
		cfg.AllowCustomApproverGroups = true
		cfg.MaxPendingRequestsPerUser = "10"
		cfg.AuditChannelDetail = "all"
	}).Return(nil)
	// Prior install: migration KV from an earlier activation (settings never saved).
	// kvNewInstallDefaultsV1 unset so migration KV still counts as prior.
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return([]byte("1"), nil)
	api.On("GetPluginConfig").Return(map[string]any{
		"approvalteam":                 "appteam",
		"channelnameprefixes":          "ops-|Ops|32",
		"perteamapprovalchannels":      true,
		"allowchannelrequests":         true,
		"allowchanneladminrequests":    true,
		"allowteamrequests":            true,
		"allowteamadminrequests":       true,
		"allowteammemberrequests":      true,
		"allowbottokenrequests":        true,
		"allowwebhookrequests":         true,
		"allowbugreportrequests":       true,
		"allowbottransferrequests":     true,
		"allowwebhooktransferrequests": true,
		"securityapprovergroup":        defaultSecurityApproverGroup,
		"securityapproverattribute":    defaultSecurityApproverAttribute,
		// the four re-pinned keys intentionally absent
	}).Maybe()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(true, nil).Once()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		mode, _ := m["twostepapprovermode"].(string)
		custom, _ := m["allowcustomapprovergroups"].(bool)
		maxPending, _ := m["maxpendingrequestsperuser"].(string)
		detail, _ := m["auditchanneldetail"].(string)
		return mode == twoStepModeAttribute && !custom && maxPending == legacyMaxPendingRequestsPerUser && detail == legacyAuditChannelDetail
	})).Return(nil).Once()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	cfg := p.getConfiguration()
	require.Equal(t, twoStepModeAttribute, cfg.TwoStepApproverMode)
	require.False(t, cfg.AllowCustomApproverGroups)
	require.Equal(t, legacyMaxPendingRequestsPerUser, cfg.MaxPendingRequestsPerUser)
	require.Equal(t, legacyAuditChannelDetail, cfg.AuditChannelDetail)
}

func TestOnConfigurationChange_FreshInstallKeepsNewDefaults(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.TwoStepApproverMode = twoStepModeUserGroup
		cfg.AllowCustomApproverGroups = false
		cfg.MaxPendingRequestsPerUser = "10"
		cfg.AuditChannelDetail = "all"
	}).Return(nil)
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return(nil, nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return(nil, nil)
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil)
	api.On("GetPluginConfig").Return(map[string]any{}).Maybe()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvSectionDefaultsPersistLockV1, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVDelete", kvSectionDefaultsPersistLockV1).Return(nil).Maybe()
	// Fresh installs on servers that skip section defaults also persist the
	// schema pins so later withPluginConfig snapshots see them.
	api.On("KVSet", kvPrefixMaxLenV48, []byte("1")).Return(nil).Maybe()
	api.On("KVSet", kvBotComplianceStatementMigrated, []byte("1")).Return(nil).Maybe()
	api.On("KVSet", kvBotComplianceEnabledPreserveV1, []byte("1")).Return(nil).Maybe()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		channel, _ := m["allowchannelrequests"].(bool)
		mode, _ := m["twostepapprovermode"].(string)
		custom, _ := m["allowcustomapprovergroups"].(bool)
		return channel && mode == twoStepModeUserGroup && !custom
	})).Return(nil).Once()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	cfg := p.getConfiguration()
	require.Equal(t, twoStepModeUserGroup, cfg.TwoStepApproverMode)
	require.False(t, cfg.AllowCustomApproverGroups)
	require.Equal(t, "10", cfg.MaxPendingRequestsPerUser)
	require.Equal(t, "all", cfg.AuditChannelDetail)
}

func TestApplyMissingSectionSchemaDefaults(t *testing.T) {
	cfg := &configuration{}
	require.True(t, applyMissingSectionSchemaDefaults(cfg, map[string]any{}))
	require.True(t, cfg.PerTeamApprovalChannels)
	require.True(t, cfg.AllowChannelRequests)
	require.True(t, cfg.AllowChannelAdminRequests)
	require.True(t, cfg.AllowBotTokenRequests)
	require.True(t, cfg.AllowWebhookRequests)
	require.False(t, cfg.AllowCustomApproverGroups)
	require.False(t, cfg.AllowTeamGuestRequests)
	require.Equal(t, twoStepModeUserGroup, cfg.TwoStepApproverMode)
	require.Equal(t, defaultSecurityApproverGroup, cfg.SecurityApproverGroup)
	require.Equal(t, "data", cfg.BotQuestionnaireCardFields)
	require.Equal(t, "10", cfg.MaxPendingRequestsPerUser)
	require.Equal(t, "all", cfg.AuditChannelDetail)

	// Explicit false stays false when that key is persisted (other missing
	// keys may still change and request a write).
	pinned := &configuration{AllowChannelRequests: false}
	require.True(t, applyMissingSectionSchemaDefaults(pinned, map[string]any{"allowchannelrequests": false}))
	require.False(t, pinned.AllowChannelRequests)

	// Seeded ApprovalTeam (e2e / first console setup) is not a prior-install
	// marker by itself: fill Allow* and the new schema defaults.
	seeded := &configuration{}
	require.True(t, applyMissingSectionSchemaDefaults(seeded, map[string]any{
		"approvalteam":         "test",
		"channelnameprefixes":  "proj-|Projects|32",
		"botcomplianceenabled": false,
	}))
	require.True(t, seeded.PerTeamApprovalChannels)
	require.True(t, seeded.AllowChannelRequests)
	require.True(t, seeded.AllowTeamAdminRequests)
	require.True(t, seeded.AllowBotTokenRequests)
	require.Equal(t, defaultSecurityApproverGroup, seeded.SecurityApproverGroup)
	require.False(t, seeded.AllowCustomApproverGroups)
	require.Equal(t, twoStepModeUserGroup, seeded.TwoStepApproverMode)
	require.Equal(t, "10", seeded.MaxPendingRequestsPerUser)
	require.Equal(t, "all", seeded.AuditChannelDetail)

	// All schema keys already persisted: no change.
	allPersisted := map[string]any{
		"perteamapprovalchannels": true,
		"allowchannelrequests":    true, "allowchanneladminrequests": true,
		"allowteamrequests": true, "allowteamadminrequests": true,
		"allowteammemberrequests": true, "allowbottokenrequests": true,
		"allowwebhookrequests": true, "allowbugreportrequests": true,
		"allowbottransferrequests": true, "allowwebhooktransferrequests": true,
		"allowusergrouprequests":    true,
		"allowcustomapprovergroups": true, "twostepapprovermode": "usergroup",
		"securityapprovergroup": "security-approvers", "securityapproverattribute": "security_approver",
		"botquestionnairecardfields": "data",
		"maxpendingrequestsperuser":  "10", "auditchanneldetail": "all",
	}
	require.False(t, applyMissingSectionSchemaDefaults(&configuration{}, allPersisted))
}

func TestOnConfigurationChange_AppliesSectionDefaultsOnFreshInstall(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	// Simulate MM 11.3: section defaults never applied, so Allow* stay false.
	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.AllowChannelRequests = false
		cfg.AllowChannelAdminRequests = false
		cfg.AllowBotTokenRequests = false
		cfg.TwoStepApproverMode = ""
	}).Return(nil)
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return(nil, nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return(nil, nil)
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil)
	api.On("GetPluginConfig").Return(map[string]any{}).Maybe()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvSectionDefaultsPersistLockV1, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVDelete", kvSectionDefaultsPersistLockV1).Return(nil).Maybe()
	api.On("KVSet", kvPrefixMaxLenV48, []byte("1")).Return(nil).Maybe()
	api.On("KVSet", kvBotComplianceStatementMigrated, []byte("1")).Return(nil).Maybe()
	api.On("KVSet", kvBotComplianceEnabledPreserveV1, []byte("1")).Return(nil).Maybe()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		channel, _ := m["allowchannelrequests"].(bool)
		channelAdmin, _ := m["allowchanneladminrequests"].(bool)
		bot, _ := m["allowbottokenrequests"].(bool)
		perTeam, _ := m["perteamapprovalchannels"].(bool)
		mode, _ := m["twostepapprovermode"].(string)
		return channel && channelAdmin && bot && perTeam && mode == twoStepModeUserGroup
	})).Return(nil).Once()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	require.True(t, p.getConfiguration().AllowChannelRequests)
	require.True(t, p.getConfiguration().AllowChannelAdminRequests)
	require.True(t, p.getConfiguration().AllowBotTokenRequests)
	require.True(t, p.getConfiguration().PerTeamApprovalChannels)
	require.Equal(t, twoStepModeUserGroup, p.getConfiguration().TwoStepApproverMode)
}

func TestOnConfigurationChange_AppliesAllowDefaultsWhenApprovalTeamSeeded(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	// e2e seeds approvalteam + prefixes before enable. That is not a prior
	// install; Allow* keys are still missing on 11.3 and must get schema defaults.
	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.ApprovalTeam = "test"
		cfg.ChannelNamePrefixes = "proj-|Projects|32"
		cfg.AllowChannelRequests = false
		cfg.AllowTeamAdminRequests = false
		cfg.AllowBotTokenRequests = false
	}).Return(nil)
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return(nil, nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return(nil, nil)
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil)
	api.On("GetPluginConfig").Return(map[string]any{
		"approvalteam":        "test",
		"channelnameprefixes": "proj-|Projects|32",
	}).Maybe()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvSectionDefaultsPersistLockV1, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("KVDelete", kvSectionDefaultsPersistLockV1).Return(nil).Maybe()
	api.On("KVSet", kvPrefixMaxLenV48, []byte("1")).Return(nil).Maybe()
	api.On("KVSet", kvBotComplianceStatementMigrated, []byte("1")).Return(nil).Maybe()
	api.On("KVSet", kvBotComplianceEnabledPreserveV1, []byte("1")).Return(nil).Maybe()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		channel, _ := m["allowchannelrequests"].(bool)
		teamAdmin, _ := m["allowteamadminrequests"].(bool)
		bot, _ := m["allowbottokenrequests"].(bool)
		perTeam, _ := m["perteamapprovalchannels"].(bool)
		mode, _ := m["twostepapprovermode"].(string)
		return channel && teamAdmin && bot && perTeam && mode == twoStepModeUserGroup
	})).Return(nil).Once()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	require.True(t, p.getConfiguration().AllowChannelRequests)
	require.True(t, p.getConfiguration().AllowTeamAdminRequests)
	require.True(t, p.getConfiguration().AllowBotTokenRequests)
	require.True(t, p.getConfiguration().PerTeamApprovalChannels)
	require.Equal(t, twoStepModeUserGroup, p.getConfiguration().TwoStepApproverMode)
}

func TestShouldPreserveLegacyMaxPending(t *testing.T) {
	require.True(t, shouldPreserveLegacyMaxPending(nil))
	require.True(t, shouldPreserveLegacyMaxPending(map[string]any{}))
	require.True(t, shouldPreserveLegacyMaxPending(map[string]any{"maxpendingrequestsperuser": ""}))
	require.True(t, shouldPreserveLegacyMaxPending(map[string]any{"maxpendingrequestsperuser": "+7"}))
	require.True(t, shouldPreserveLegacyMaxPending(map[string]any{"maxpendingrequestsperuser": "abc"}))
	require.False(t, shouldPreserveLegacyMaxPending(map[string]any{"maxpendingrequestsperuser": "0"}))
	require.False(t, shouldPreserveLegacyMaxPending(map[string]any{"maxpendingrequestsperuser": "10"}))
	// Above max: leave stored so runtime clamps (do not re-pin legacy 5).
	require.False(t, shouldPreserveLegacyMaxPending(map[string]any{"maxpendingrequestsperuser": "1001"}))
}

func TestPreserveLegacySettingDefaults(t *testing.T) {
	newDefaults := func() *configuration {
		return &configuration{
			TwoStepApproverMode:       twoStepModeUserGroup,
			AllowCustomApproverGroups: true,
			MaxPendingRequestsPerUser: "10",
			AuditChannelDetail:        "all",
		}
	}

	// Fresh install: no prior-install markers → no change.
	fresh := newDefaults()
	require.False(t, preserveLegacySettingDefaults(fresh, map[string]any{}, false))
	require.Equal(t, twoStepModeUserGroup, fresh.TwoStepApproverMode)

	// ApprovalTeam alone is not prior; caller must pass priorInstall from KV.
	seededOnly := newDefaults()
	require.False(t, preserveLegacySettingDefaults(seededOnly, map[string]any{"approvalteam": "t"}, false))

	// Prior install, all four keys absent → all re-pinned to pre-0.8 values.
	prior := newDefaults()
	require.True(t, preserveLegacySettingDefaults(prior, map[string]any{"approvalteam": "t"}, true))
	require.Equal(t, twoStepModeAttribute, prior.TwoStepApproverMode)
	require.False(t, prior.AllowCustomApproverGroups)
	require.Equal(t, "5", prior.MaxPendingRequestsPerUser)
	require.Equal(t, "lifecycle", prior.AuditChannelDetail)

	// Prior install, some keys persisted → only the absent ones change.
	partial := newDefaults()
	require.True(t, preserveLegacySettingDefaults(partial, map[string]any{
		"approvalteam":              "t",
		"twostepapprovermode":       "usergroup",
		"maxpendingrequestsperuser": "10",
	}, true))
	require.Equal(t, twoStepModeUserGroup, partial.TwoStepApproverMode)
	require.Equal(t, "10", partial.MaxPendingRequestsPerUser)
	require.False(t, partial.AllowCustomApproverGroups)
	require.Equal(t, "lifecycle", partial.AuditChannelDetail)
}

// Prefix SavePluginConfig used to run before preserveLegacy. On re-entry the
// new schema defaults would look persisted and skip re-pinning. Preserve must
// run first so a successful |24→|48 save carries the legacy values.
func TestOnConfigurationChange_PreserveLegacyWinsBeforePrefixMigration(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.ApprovalTeam = "appteam"
		cfg.ChannelNamePrefixes = "ops-|Ops|24"
		cfg.TwoStepApproverMode = twoStepModeUserGroup
		cfg.AllowCustomApproverGroups = true
		cfg.MaxPendingRequestsPerUser = "10"
		cfg.AuditChannelDetail = "all"
		// Seed Allow* so applyMissingSectionSchemaDefaults does not also save.
		cfg.AllowChannelRequests = true
		cfg.AllowChannelAdminRequests = true
		cfg.AllowTeamRequests = true
		cfg.AllowTeamAdminRequests = true
		cfg.AllowTeamMemberRequests = true
		cfg.AllowBotTokenRequests = true
		cfg.AllowWebhookRequests = true
		cfg.AllowBugReportRequests = true
		cfg.AllowBotTransferRequests = true
		cfg.AllowWebhookTransferRequests = true
		cfg.PerTeamApprovalChannels = true
		cfg.SecurityApproverGroup = defaultSecurityApproverGroup
		cfg.SecurityApproverAttribute = defaultSecurityApproverAttribute
	}).Return(nil)
	// Prior via BotComplianceStatementMigrated (prefix migration still pending).
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return([]byte("1"), nil)
	api.On("KVGet", kvPrefixMaxLenV48).Return(nil, nil)
	api.On("GetPluginConfig").Return(map[string]any{
		"approvalteam":                 "appteam",
		"channelnameprefixes":          "ops-|Ops|24",
		"allowchannelrequests":         true,
		"allowchanneladminrequests":    true,
		"allowteamrequests":            true,
		"allowteamadminrequests":       true,
		"allowteammemberrequests":      true,
		"allowbottokenrequests":        true,
		"allowwebhookrequests":         true,
		"allowbugreportrequests":       true,
		"allowbottransferrequests":     true,
		"allowwebhooktransferrequests": true,
		"perteamapprovalchannels":      true,
		"securityapprovergroup":        defaultSecurityApproverGroup,
		"securityapproverattribute":    defaultSecurityApproverAttribute,
		// the four re-pinned keys intentionally absent
	}).Maybe()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(true, nil).Once()
	api.On("KVSet", kvPrefixMaxLenV48, []byte("1")).Return(nil).Once()
	// Preserve may save |24 first; the prefix migration must still save |48
	// with the legacy pins (not only bump in memory).
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		mode, _ := m["twostepapprovermode"].(string)
		custom, _ := m["allowcustomapprovergroups"].(bool)
		maxPending, _ := m["maxpendingrequestsperuser"].(string)
		detail, _ := m["auditchanneldetail"].(string)
		prefixes, _ := m["channelnameprefixes"].(string)
		return mode == twoStepModeAttribute && !custom &&
			maxPending == legacyMaxPendingRequestsPerUser &&
			detail == legacyAuditChannelDetail &&
			prefixes == "ops-|Ops|24"
	})).Return(nil).Maybe()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		mode, _ := m["twostepapprovermode"].(string)
		custom, _ := m["allowcustomapprovergroups"].(bool)
		maxPending, _ := m["maxpendingrequestsperuser"].(string)
		detail, _ := m["auditchanneldetail"].(string)
		prefixes, _ := m["channelnameprefixes"].(string)
		return mode == twoStepModeAttribute && !custom &&
			maxPending == legacyMaxPendingRequestsPerUser &&
			detail == legacyAuditChannelDetail &&
			prefixes == "ops-|Ops|48"
	})).Return(nil).Once()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	cfg := p.getConfiguration()
	require.Equal(t, "ops-|Ops|48", cfg.ChannelNamePrefixes)
	require.Equal(t, twoStepModeAttribute, cfg.TwoStepApproverMode)
	require.False(t, cfg.AllowCustomApproverGroups)
	require.Equal(t, legacyMaxPendingRequestsPerUser, cfg.MaxPendingRequestsPerUser)
	require.Equal(t, legacyAuditChannelDetail, cfg.AuditChannelDetail)
}

func TestHasPersistedPluginSetting(t *testing.T) {
	require.False(t, hasPersistedPluginSetting(nil, "TwoStepApproverMode"))
	require.False(t, hasPersistedPluginSetting(map[string]any{}, "TwoStepApproverMode"))
	require.False(t, hasPersistedPluginSetting(map[string]any{"other": 1}, "TwoStepApproverMode"))
	require.True(t, hasPersistedPluginSetting(map[string]any{"TwoStepApproverMode": "x"}, "TwoStepApproverMode"))
	require.True(t, hasPersistedPluginSetting(map[string]any{"twostepapprovermode": "x"}, "TwoStepApproverMode"))
	// Lowercase lookup must still see a PascalCase-only store (failed normalize).
	require.True(t, hasPersistedPluginSetting(map[string]any{"AllowChannelRequests": true}, "allowchannelrequests"))
}

func TestMissingSectionDefaultsPatch_SkipsAlreadyPersistedLegacyPins(t *testing.T) {
	// HA: peer already re-pinned attribute/5/lifecycle. Local cfg still holds
	// the new schema defaults and sectionDefaultsDirty is true — the patch
	// must not include the preserve keys (or any already-present Allow*).
	c := &configuration{
		AllowChannelRequests:       true,
		PerTeamApprovalChannels:    true,
		TwoStepApproverMode:        twoStepModeUserGroup,
		MaxPendingRequestsPerUser:  "10",
		AuditChannelDetail:         "all",
		SecurityApproverGroup:      defaultSecurityApproverGroup,
		SecurityApproverAttribute:  defaultSecurityApproverAttribute,
		BotQuestionnaireCardFields: "data",
	}
	stored := map[string]any{
		"allowchannelrequests":       true,
		"perteamapprovalchannels":    true,
		"twostepapprovermode":        twoStepModeAttribute,
		"maxpendingrequestsperuser":  legacyMaxPendingRequestsPerUser,
		"auditchanneldetail":         legacyAuditChannelDetail,
		"securityapprovergroup":      defaultSecurityApproverGroup,
		"securityapproverattribute":  defaultSecurityApproverAttribute,
		"botquestionnairecardfields": "data",
	}
	patch, err := missingSectionDefaultsPatch(c, stored, true)
	require.NoError(t, err)
	require.NotContains(t, patch, "twostepapprovermode")
	require.NotContains(t, patch, "maxpendingrequestsperuser")
	require.NotContains(t, patch, "auditchanneldetail")
	require.NotContains(t, patch, "allowchannelrequests")
}

func TestOnConfigurationChange_SectionDefaultsMergeDoesNotOverwriteLegacyPins(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	// Node B: kvNewInstallDefaults already claimed by A (atomic set fails),
	// local load still has new schema defaults + missing Allow*, but A's
	// SavePluginConfig already wrote legacy pins into the live config.
	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.TwoStepApproverMode = twoStepModeUserGroup
		cfg.MaxPendingRequestsPerUser = "10"
		cfg.AuditChannelDetail = "all"
		cfg.AllowChannelRequests = false
	}).Return(nil)
	// Node A already claimed kvNewInstallDefaultsV1; migration KV alone must
	// not reclassify this as prior (would skip filling missing Allow*).
	api.On("KVGet", kvNewInstallDefaultsV1).Return([]byte(newInstallDefaultsDone), nil)
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil).Maybe()
	api.On("KVGet", kvBotComplianceStatementMigrated).Return([]byte("1"), nil).Maybe()
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return([]byte("1"), nil).Maybe()
	live := map[string]any{
		"twostepapprovermode":       twoStepModeAttribute,
		"maxpendingrequestsperuser": legacyMaxPendingRequestsPerUser,
		"auditchanneldetail":        legacyAuditChannelDetail,
		"allowcustomapprovergroups": false,
	}
	api.On("GetPluginConfig").Return(live).Maybe()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(false, nil).Maybe()
	api.On("KVSetWithOptions", kvSectionDefaultsPersistLockV1, mock.Anything, mock.Anything).Return(true, nil).Once()
	api.On("KVDelete", kvSectionDefaultsPersistLockV1).Return(nil).Once()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		mode, _ := m["twostepapprovermode"].(string)
		maxPending, _ := m["maxpendingrequestsperuser"].(string)
		detail, _ := m["auditchanneldetail"].(string)
		channel, _ := m["allowchannelrequests"].(bool)
		// Must keep A's legacy pins and only fill still-missing Allow*.
		return mode == twoStepModeAttribute &&
			maxPending == legacyMaxPendingRequestsPerUser &&
			detail == legacyAuditChannelDetail &&
			channel
	})).Return(nil).Once()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	cfg := p.getConfiguration()
	require.Equal(t, twoStepModeAttribute, cfg.TwoStepApproverMode)
	require.Equal(t, legacyMaxPendingRequestsPerUser, cfg.MaxPendingRequestsPerUser)
	require.Equal(t, legacyAuditChannelDetail, cfg.AuditChannelDetail)
	require.False(t, cfg.AllowCustomApproverGroups)
	require.True(t, cfg.AllowChannelRequests)
}
