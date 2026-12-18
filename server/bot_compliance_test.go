package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func testBotComplianceSectionsJSON(title, text string) string {
	raw, err := json.Marshal([]botComplianceSection{{
		ID: "statement", Title: title, Text: text, Required: true,
	}})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func TestBotComplianceText_BlankUsesTheDefaultPack(t *testing.T) {
	got := (&configuration{}).BotComplianceText()
	require.Equal(t, joinBotComplianceSections(defaultBotComplianceSections()), got)
	custom := &configuration{BotComplianceSections: testBotComplianceSectionsJSON("Terms and Conditions", "Be good.")}
	require.Equal(t, "Terms and Conditions\n\nBe good.", custom.BotComplianceText())
}

func TestCheckBotCompliance(t *testing.T) {
	on := &configuration{BotComplianceEnabled: true, BotComplianceSections: testBotComplianceSectionsJSON("Terms and Conditions", "Be good.")}
	hash := complianceHash(on.BotComplianceText())
	sectionHashes := botComplianceSectionHashMap(on.effectiveBotComplianceSections())

	t.Run("not required", func(t *testing.T) {
		bc, err := checkBotCompliance(&configuration{}, false, "", nil)
		require.NoError(t, err)
		require.Nil(t, bc)
	})
	t.Run("not accepted", func(t *testing.T) {
		_, err := checkBotCompliance(on, false, hash, sectionHashes)
		require.EqualError(t, err, botComplianceRequiredMsg)
	})
	t.Run("statement changed since it was shown", func(t *testing.T) {
		_, err := checkBotCompliance(on, true, complianceHash("Be nice."), sectionHashes)
		require.EqualError(t, err, botComplianceChangedMsg)
	})
	for name, shown := range map[string]string{"no hash": "", "blank hash": "  "} {
		t.Run(name, func(t *testing.T) {
			_, err := checkBotCompliance(on, true, shown, sectionHashes)
			require.EqualError(t, err, botComplianceUnseenMsg)
		})
	}
	t.Run("shown hash matches", func(t *testing.T) {
		bc, err := checkBotCompliance(on, true, hash, sectionHashes)
		require.NoError(t, err)
		require.Equal(t, "Terms and Conditions\n\nBe good.", bc.Text)
		require.Equal(t, hash, bc.TextSHA256)
		require.Len(t, bc.Sections, 1)
		require.NotZero(t, bc.AcceptedAt)
	})
	t.Run("missing section hash", func(t *testing.T) {
		_, err := checkBotCompliance(on, true, hash, map[string]string{})
		require.ErrorContains(t, err, "Accept every Terms section")
	})
}

// stubBotSubmit lets u_req submit a bot request into the bot approval
// channel, and returns the stored request as it was last saved.
func stubBotSubmit(t *testing.T, api *plugintest.API) *botRequest {
	t.Helper()
	stubNamesFree(api)
	stubPendingLists(api)
	stubLogs(api)
	stored := &botRequest{}
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "reqer", Roles: "system_user"}, nil)
	api.On("KVSet", mock.MatchedBy(func(k string) bool {
		return len(k) > len(kvBotRequestPrefix) && k[:len(kvBotRequestPrefix)] == kvBotRequestPrefix
	}), mock.Anything).
		Run(func(args mock.Arguments) { require.NoError(t, json.Unmarshal(args.Get(1).([]byte), stored)) }).Return(nil)
	api.On("KVSet", mock.Anything, mock.Anything).Return(nil)
	api.On("KVCompareAndSet", mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	api.On("GetTeamByName", "appteam").Return(&model.Team{Id: "appteam-id", DisplayName: "App Team"}, nil)
	stubApprovalTeamRecord(api)
	api.On("GetChannelByName", "appteam-id", "mattermost-bot-requests", true).
		Return(&model.Channel{Type: model.ChannelTypePrivate, CreatorId: "bot-user-id", Id: "bots-ch"}, nil)
	api.On("GetDirectChannel", "u_req", "bot-user-id").Return(&model.Channel{Id: "dm-ch"}, nil)
	api.On("CreatePost", mock.Anything).Return(&model.Post{Id: "post-1"}, nil)
	stubBotHome(api)
	return stored
}

func TestSubmitBotRequest_StoresAndAuditsTheAcceptance(t *testing.T) {
	api := &plugintest.API{}
	stored := stubBotSubmit(t, api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{TwoStepApproverMode: twoStepModeSystemAdmin, ApprovalTeam: "appteam", AllowBotTokenRequests: true, BotComplianceEnabled: true})
	events := captureAudit(p)

	packText := joinBotComplianceSections(defaultBotComplianceSections())
	packHash := complianceHash(packText)
	_, err := p.submitBotRequest("u_req", declared(botRequestInput{
		Username: "svcbot", DisplayName: "Service Bot",
		ComplianceAccepted:      true,
		ComplianceTextHash:      packHash,
		ComplianceSectionHashes: botComplianceSectionHashMap(defaultBotComplianceSections()),
	}))
	require.NoError(t, err)

	require.NotNil(t, stored.Compliance)
	require.Equal(t, packText, stored.Compliance.Text)
	require.Equal(t, packHash, stored.Compliance.TextSHA256)
	require.Len(t, stored.Compliance.Sections, len(defaultBotComplianceSections()))

	require.Equal(t, 1, countEvents(*events, eventSubmitted))
	for _, e := range *events {
		if e.Event != eventSubmitted {
			continue
		}
		require.Equal(t, true, e.Detail["compliance_accepted"])
		require.Equal(t, packHash, e.Detail["compliance_text_sha256"])
		require.Equal(t, stored.Compliance.AcceptedAt, e.Detail["compliance_accepted_at"])
		require.Contains(t, e.Note, "accepted the bot compliance statement (sha256 "+packHash[:8]+")")
	}
}

func TestSubmitBotRequest_RefusesWithoutAcceptance(t *testing.T) {
	api := &plugintest.API{}
	stubNamesFree(api)
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{TwoStepApproverMode: twoStepModeSystemAdmin, ApprovalTeam: "appteam", AllowBotTokenRequests: true, BotComplianceEnabled: true})
	events := captureAudit(p)

	_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot"}))

	require.EqualError(t, err, botComplianceRequiredMsg)
	require.Equal(t, 1, countEvents(*events, eventSubmitRefused))
	api.AssertNotCalled(t, "KVSet", mock.Anything, mock.Anything)
}

func TestBotApprovalAttachment_ShowsTheAcceptance(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})
	req := &botRequest{ID: "r1", Username: "svcbot", DisplayName: "Service Bot", Compliance: &botCompliance{TextSHA256: "abcdef0123456789"}}

	att := p.botApprovalAttachment(req, &model.User{Username: "reqer"})

	fieldByTitle := map[string]string{}
	for _, f := range att.Fields {
		v, _ := f.Value.(string)
		fieldByTitle[f.Title] = v
	}
	require.Equal(t, "accepted (sha256 abcdef01)", fieldByTitle["Compliance"])
}

func TestBotRequestDialog_AddsTheStatementWhenRequired(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})

	p.setConfiguration(&configuration{})
	off := p.botRequestDialog("~town-square")
	require.Empty(t, off.State)
	for _, el := range off.Elements {
		require.NotEqual(t, fieldBotCompliance, el.Name)
	}

	p.setConfiguration(&configuration{BotComplianceEnabled: true, BotComplianceSections: testBotComplianceSectionsJSON("Terms and Conditions", "Line one.\nLine two.")})
	on := p.botRequestDialog("~town-square")
	pack := "Terms and Conditions\n\nLine one.\nLine two."
	require.Equal(t, complianceHash(pack), on.State)
	require.Contains(t, on.IntroductionText, "> Terms and Conditions\n> \n> Line one.\n> Line two.")
	last := on.Elements[len(on.Elements)-1]
	require.Equal(t, fieldBotCompliance, last.Name)
	require.Equal(t, "bool", last.Type)
	require.False(t, last.Optional)
}

func TestSubmissionBool(t *testing.T) {
	sub := map[string]any{"a": true, "b": "true", "c": false, "d": "yes"}
	require.True(t, submissionBool(sub, "a"))
	require.True(t, submissionBool(sub, "b"))
	require.False(t, submissionBool(sub, "c"))
	require.False(t, submissionBool(sub, "d"))
	require.False(t, submissionBool(sub, "missing"))
}

func TestBotSlashCommand_ShowsTheStatementWithoutTheFlag(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{TwoStepApproverMode: twoStepModeSystemAdmin, AllowBotTokenRequests: true, BotComplianceEnabled: true, BotComplianceSections: testBotComplianceSectionsJSON("Terms and Conditions", "Be good.")})

	resp, appErr := p.ExecuteCommand(nil, commandArgs("bot svcbot Service Bot"))

	require.Nil(t, appErr)
	require.Equal(t, "Bot requests need you to accept this statement:\n\n> Terms and Conditions\n> \n> Be good.\n\nTo accept it, run the command again with `--accept-compliance`.", resp.Text)
	api.AssertNotCalled(t, "KVSet", mock.Anything, mock.Anything)

	resp, appErr = p.ExecuteCommand(nil, commandArgs("bot svcbot Service Bot --accept-compliance yes"))
	require.Nil(t, appErr)
	require.Contains(t, resp.Text, "`--accept-compliance` takes no value")
}

func TestHandleBotForm(t *testing.T) {
	p := newTestPlugin(&plugintest.API{})

	p.setConfiguration(&configuration{})
	w := serve(p, http.MethodGet, routeBotForm, "u1", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"compliance":{"enabled":false},"hosting_envs":[`+
		`{"value":"ci_cd","label":"CI/CD pipeline"},{"value":"on_prem_server","label":"On-prem server / VM"},`+
		`{"value":"cloud_or_k8s","label":"Cloud VM / Kubernetes"},{"value":"workstation","label":"Developer workstation"},`+
		`{"value":"external_saas","label":"External SaaS / vendor"},{"value":"other","label":"Other"}],`+
		`"questionnaire":{"enabled":true,"required":false}}`, w.Body.String())

	p.setConfiguration(&configuration{BotComplianceEnabled: true, BotComplianceSections: testBotComplianceSectionsJSON("Terms and Conditions", "Be good."), BotQuestionnaireRequired: true})
	w = serve(p, http.MethodGet, routeBotForm, "u1", "")
	var form botFormDTO
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &form))
	pack := "Terms and Conditions\n\nBe good."
	require.True(t, form.Compliance.Enabled)
	require.Equal(t, pack, form.Compliance.Text)
	require.Equal(t, complianceHash(pack), form.Compliance.SHA256)
	require.Len(t, form.Compliance.Sections, 1)
	require.Equal(t, botQuestionnaireDTO{Enabled: true, Required: true}, form.Questionnaire)

	p.setConfiguration(&configuration{BotComplianceEnabled: true})
	w = serve(p, http.MethodGet, routeBotForm, "u1", "")
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &form))
	require.Len(t, form.Compliance.Sections, len(defaultBotComplianceSections()))
	require.Equal(t, "authorized_use", form.Compliance.Sections[0].ID)

	w = serve(p, http.MethodGet, routeBotForm, "", "")
	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestParseBotComplianceSections_JSON(t *testing.T) {
	raw := `[{"id":"a","title":"A","text":"Body A","required":true},{"title":"B","text":"Body B"}]`
	sections, ok := parseBotComplianceSections(raw)
	require.True(t, ok)
	require.Len(t, sections, 2)
	require.Equal(t, "a", sections[0].ID)
	require.Equal(t, "b", sections[1].ID)
}

func TestNormalizeBotComplianceSections_IDCollisionChain(t *testing.T) {
	// a_3, a, a must not collapse the third onto a_3.
	out, err := normalizeBotComplianceSections([]botComplianceSection{
		{ID: "a_3", Title: "One", Text: "Body one"},
		{ID: "a", Title: "Two", Text: "Body two"},
		{ID: "a", Title: "Three", Text: "Body three"},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"a_3", "a", "a_2"}, []string{out[0].ID, out[1].ID, out[2].ID})
}

func TestCheckBotCompliance_InvalidCustomFailsClosed(t *testing.T) {
	on := &configuration{
		BotComplianceEnabled:  true,
		BotComplianceSections: `[{"title":"Only title"}]`, // missing body → invalid pack
	}
	_, err := checkBotCompliance(on, true, "deadbeef", map[string]string{"x": "y"})
	require.ErrorContains(t, err, "Custom bot Terms are invalid")
	require.Nil(t, on.effectiveBotComplianceSections())
}

func TestOnConfigurationChange_MigratesLegacyBotComplianceStatement(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	// Register specific migration mocks before stubLogLevels so they win.
	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		args.Get(0).(*configuration).ChannelNamePrefixes = "ops-|Ops|32"
	}).Return(nil)
	api.On("KVGet", kvNewInstallDefaultsV1).Return([]byte("1"), nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return(nil, nil).Once()
	api.On("GetPluginConfig").Return(map[string]any{
		"BotComplianceStatement": "Legacy wording only.",
	}).Maybe()
	api.On("KVSet", kvBotComplianceStatementMigrated, []byte("1")).Return(nil).Once()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		raw, _ := m["botcompliancesections"].(string)
		sections, ok := parseBotComplianceSections(raw)
		return ok && len(sections) == 1 && sections[0].Text == "Legacy wording only."
	})).Return(nil).Once()
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return([]byte("1"), nil).Maybe()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	cfg := p.getConfiguration()
	sections, err := cfg.resolvedBotComplianceSections()
	require.NoError(t, err)
	require.Equal(t, "Legacy wording only.", sections[0].Text)
}

func TestOnConfigurationChange_PreservesBotComplianceEnabledOnUpgrade(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.ChannelNamePrefixes = "ops-|Ops|32"
		cfg.ApprovalTeam = "appteam"
		cfg.BotComplianceEnabled = false // schema default after upgrade
	}).Return(nil)
	// Upgrade window: migration KV counts as prior only while
	// kvNewInstallDefaultsV1 is still unset.
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceStatementMigrated).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil).Once()
	// Lowercase keys so key-case normalize is a no-op before the preserve path.
	// Persist the four legacy-default keys so preserveLegacySettingDefaults
	// is a no-op and only BotComplianceEnabled preserve SavePluginConfig runs.
	api.On("GetPluginConfig").Return(map[string]any{
		"approvalteam":              "appteam",
		"channelnameprefixes":       "ops-|Ops|32",
		"allowchannelrequests":      true,
		"twostepapprovermode":       twoStepModeAttribute,
		"allowcustomapprovergroups": false,
		"maxpendingrequestsperuser": legacyMaxPendingRequestsPerUser,
		"auditchanneldetail":        legacyAuditChannelDetail,
		// botcomplianceenabled intentionally absent
	}).Maybe()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(true, nil).Once()
	api.On("KVSet", kvBotComplianceEnabledPreserveV1, []byte("1")).Return(nil).Once()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		enabled, _ := m["botcomplianceenabled"].(bool)
		return enabled
	})).Return(nil).Once()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	require.True(t, p.getConfiguration().BotComplianceEnabled)
}

// TestOnConfigurationChange_BotCompliancePreserveSaveFailureRetries covers the
// CodeRabbit race: defaults claim can succeed with no save (legacy keys already
// stored). If the later Terms preserve save fails, both one-shots must roll
// back so the next load still sees priorInstall via migration KV and retries.
func TestOnConfigurationChange_BotCompliancePreserveSaveFailureRetries(t *testing.T) {
	upgradeConfig := map[string]any{
		"approvalteam":              "appteam",
		"channelnameprefixes":       "ops-|Ops|32",
		"allowchannelrequests":      true,
		"twostepapprovermode":       twoStepModeAttribute,
		"allowcustomapprovergroups": false,
		"maxpendingrequestsperuser": legacyMaxPendingRequestsPerUser,
		"auditchanneldetail":        legacyAuditChannelDetail,
	}
	loadUpgrade := func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.ChannelNamePrefixes = "ops-|Ops|32"
		cfg.ApprovalTeam = "appteam"
		cfg.BotComplianceEnabled = false
	}

	apiFail := &plugintest.API{}
	pFail := &Plugin{}
	pFail.SetAPI(apiFail)
	defer apiFail.AssertExpectations(t)

	apiFail.On("LoadPluginConfiguration", mock.Anything).Run(loadUpgrade).Return(nil)
	apiFail.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	apiFail.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil)
	apiFail.On("KVGet", kvBotComplianceStatementMigrated).Return([]byte("1"), nil)
	apiFail.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil).Once()
	apiFail.On("GetPluginConfig").Return(upgradeConfig).Maybe()
	apiFail.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	// Save fails and rolls back the claim; CAS running→done should not stick.
	apiFail.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(false, nil).Maybe()
	apiFail.On("KVSet", kvBotComplianceEnabledPreserveV1, []byte("1")).Return(nil).Once()
	apiFail.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		enabled, _ := m["botcomplianceenabled"].(bool)
		return enabled
	})).Return(testAppErr("save failed")).Once()
	apiFail.On("KVDelete", kvBotComplianceEnabledPreserveV1).Return(nil).Once()
	apiFail.On("KVDelete", kvNewInstallDefaultsV1).Return(nil).Once()
	stubLogLevels(apiFail)

	require.NoError(t, pFail.OnConfigurationChange())

	apiRetry := &plugintest.API{}
	pRetry := &Plugin{}
	pRetry.SetAPI(apiRetry)
	defer apiRetry.AssertExpectations(t)

	apiRetry.On("LoadPluginConfiguration", mock.Anything).Run(loadUpgrade).Return(nil)
	apiRetry.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	apiRetry.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil)
	apiRetry.On("KVGet", kvBotComplianceStatementMigrated).Return([]byte("1"), nil)
	apiRetry.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil).Once()
	apiRetry.On("GetPluginConfig").Return(upgradeConfig).Maybe()
	apiRetry.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	apiRetry.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(true, nil).Once()
	apiRetry.On("KVSet", kvBotComplianceEnabledPreserveV1, []byte("1")).Return(nil).Once()
	apiRetry.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		enabled, _ := m["botcomplianceenabled"].(bool)
		return enabled
	})).Return(nil).Once()
	stubLogLevels(apiRetry)

	require.NoError(t, pRetry.OnConfigurationChange())
	require.True(t, pRetry.getConfiguration().BotComplianceEnabled)
}

// TestOnConfigurationChange_PreserveWinsBeforeStatementMigration covers the
// re-entry race Jack flagged: if statement migration SavePluginConfig ran
// first with BotComplianceEnabled=false, a later preserve pass would see the
// key as persisted and skip. Preserve must run first and leave true on the
// in-memory config so the statement save map also carries true.
func TestOnConfigurationChange_PreserveWinsBeforeStatementMigration(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	legacyStatement := "Legacy wording only."
	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.ChannelNamePrefixes = "ops-|Ops|32"
		cfg.ApprovalTeam = "appteam"
		cfg.BotComplianceEnabled = false
		cfg.BotComplianceSections = ""
	}).Return(nil)
	api.On("KVGet", kvNewInstallDefaultsV1).Return([]byte("1"), nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil)
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil).Once()
	api.On("KVGet", kvBotComplianceStatementMigrated).Return(nil, nil).Once()
	api.On("GetPluginConfig").Return(map[string]any{
		"approvalteam":           "appteam",
		"channelnameprefixes":    "ops-|Ops|32",
		"allowchannelrequests":   true,
		"BotComplianceStatement": legacyStatement,
		// botcomplianceenabled intentionally absent
	}).Maybe()
	api.On("KVSet", kvBotComplianceEnabledPreserveV1, []byte("1")).Return(nil).Once()
	api.On("KVSet", kvBotComplianceStatementMigrated, []byte("1")).Return(nil).Once()
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		enabled, _ := m["botcomplianceenabled"].(bool)
		sections, _ := m["botcompliancesections"].(string)
		return enabled && strings.Contains(sections, "Legacy wording only.")
	})).Return(nil).Once()
	// Preserve may also SavePluginConfig before the statement migration.
	api.On("SavePluginConfig", mock.MatchedBy(func(m map[string]any) bool {
		enabled, _ := m["botcomplianceenabled"].(bool)
		sections, _ := m["botcompliancesections"].(string)
		return enabled && sections == ""
	})).Return(nil).Maybe()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	require.True(t, p.getConfiguration().BotComplianceEnabled)
	require.Contains(t, p.getConfiguration().BotComplianceSections, "Legacy wording only.")
}

func TestOnConfigurationChange_FreshInstallKeepsBotComplianceDisabled(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	api.On("LoadPluginConfiguration", mock.Anything).Run(func(args mock.Arguments) {
		args.Get(0).(*configuration).BotComplianceEnabled = false
	}).Return(nil)
	// No prior-install migration KV: fresh install must not force Terms on.
	// These are also re-read later in the one-shot blocks, so use Maybe.
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Maybe()
	api.On("KVGet", kvPrefixMaxLenV48).Return(nil, nil).Maybe()
	api.On("KVGet", kvBotComplianceStatementMigrated).Return(nil, nil).Maybe()
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil).Maybe()
	api.On("GetPluginConfig").Return(map[string]any{}).Maybe()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsRunning), mock.Anything).Return(true, nil).Once()
	api.On("KVSetWithOptions", kvNewInstallDefaultsV1, []byte(newInstallDefaultsDone), mock.Anything).Return(true, nil).Once()
	api.On("KVSet", kvPrefixMaxLenV48, []byte("1")).Return(nil).Maybe()
	api.On("KVSet", kvBotComplianceStatementMigrated, []byte("1")).Return(nil).Maybe()
	api.On("KVSet", kvBotComplianceEnabledPreserveV1, []byte("1")).Return(nil).Once()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	require.False(t, p.getConfiguration().BotComplianceEnabled)
}

// TestOnConfigurationChange_TermsPreserveSurvivesSavePluginConfigReentry covers
// Jack's round-2 race: preserveLegacy SavePluginConfig re-enters
// OnConfigurationChange. The claim must stay "running" (not done) and Terms
// must be folded into that first save so re-entry cannot mark Terms preserve
// done with BotComplianceEnabled left false.
func TestOnConfigurationChange_TermsPreserveSurvivesSavePluginConfigReentry(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	// Never-saved prior install: migration KV shows prior; botcomplianceenabled absent.
	live := map[string]any{
		"approvalteam":                 "appteam",
		"channelnameprefixes":          "ops-|Ops|32",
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
	}
	kv := map[string][]byte{
		kvPrefixMaxLenV48:               []byte("1"),
		kvBotComplianceStatementMigrated: []byte("1"),
	}
	reentries := 0

	loadFromLive := func(args mock.Arguments) {
		cfg := args.Get(0).(*configuration)
		cfg.ApprovalTeam = "appteam"
		cfg.ChannelNamePrefixes = "ops-|Ops|32"
		cfg.TwoStepApproverMode = twoStepModeUserGroup
		cfg.AllowCustomApproverGroups = true
		cfg.MaxPendingRequestsPerUser = "10"
		cfg.AuditChannelDetail = "all"
		cfg.BotComplianceEnabled = false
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
		if v, ok := live["botcomplianceenabled"].(bool); ok {
			cfg.BotComplianceEnabled = v
		}
		if v, ok := live["twostepapprovermode"].(string); ok {
			cfg.TwoStepApproverMode = v
		}
		if v, ok := live["allowcustomapprovergroups"].(bool); ok {
			cfg.AllowCustomApproverGroups = v
		}
		if v, ok := live["maxpendingrequestsperuser"].(string); ok {
			cfg.MaxPendingRequestsPerUser = v
		}
		if v, ok := live["auditchanneldetail"].(string); ok {
			cfg.AuditChannelDetail = v
		}
	}

	api.On("LoadPluginConfiguration", mock.Anything).Run(loadFromLive).Return(nil)
	api.On("GetPluginConfig").Return(func() map[string]any { return live }).Maybe()
	api.On("KVGet", mock.Anything).Return(func(key string) ([]byte, *model.AppError) {
		return kv[key], nil
	}).Maybe()
	api.On("KVSet", mock.Anything, mock.Anything).Return(func(key string, value []byte) *model.AppError {
		kv[key] = append([]byte(nil), value...)
		return nil
	}).Maybe()
	api.On("KVDelete", mock.Anything).Return(func(key string) *model.AppError {
		delete(kv, key)
		return nil
	}).Maybe()
	api.On("KVSetWithOptions", mock.Anything, mock.Anything, mock.Anything).Return(
		func(key string, value []byte, opts model.PluginKVSetOptions) (bool, *model.AppError) {
			if opts.Atomic {
				cur := kv[key]
				if string(cur) != string(opts.OldValue) {
					return false, nil
				}
			}
			kv[key] = append([]byte(nil), value...)
			return true, nil
		},
	).Maybe()
	api.On("SavePluginConfig", mock.Anything).Return(func(m map[string]any) *model.AppError {
		for k, v := range m {
			live[k] = v
		}
		reentries++
		// Re-enter like Mattermost does after SavePluginConfig.
		require.NoError(t, p.OnConfigurationChange())
		return nil
	}).Maybe()
	stubLogLevels(api)

	require.NoError(t, p.OnConfigurationChange())
	require.GreaterOrEqual(t, reentries, 1, "SavePluginConfig must re-enter OnConfigurationChange")
	require.True(t, p.getConfiguration().BotComplianceEnabled)
	require.Equal(t, newInstallDefaultsDone, string(kv[kvNewInstallDefaultsV1]))
	require.Equal(t, "1", string(kv[kvBotComplianceEnabledPreserveV1]))
	enabled, _ := live["botcomplianceenabled"].(bool)
	require.True(t, enabled)
}

func TestHasPersistedBotComplianceEnabled(t *testing.T) {
	require.False(t, hasPersistedBotComplianceEnabled(nil))
	require.False(t, hasPersistedBotComplianceEnabled(map[string]any{"ApprovalTeam": "t"}))
	require.True(t, hasPersistedBotComplianceEnabled(map[string]any{"BotComplianceEnabled": false}))
	require.True(t, hasPersistedBotComplianceEnabled(map[string]any{"botcomplianceenabled": true}))
}

func TestLooksLikePriorPluginInstallConfig(t *testing.T) {
	// ApprovalTeam / Allow* alone are not prior: e2e and first-console setup
	// seed those before enable on a fresh install.
	require.False(t, looksLikePriorPluginInstallConfig(nil))
	require.False(t, looksLikePriorPluginInstallConfig(map[string]any{}))
	require.False(t, looksLikePriorPluginInstallConfig(map[string]any{"ApprovalTeam": "appteam"}))
	require.False(t, looksLikePriorPluginInstallConfig(map[string]any{"allowchannelrequests": true}))
	require.True(t, looksLikePriorPluginInstallConfig(map[string]any{
		"botcompliancesections": `[{"id":"statement","title":"T","text":"x","required":true}]`,
	}))
	require.True(t, looksLikePriorPluginInstallConfig(map[string]any{
		"botcompliancestatement": "legacy terms",
	}))
}

func TestLooksLikePriorPluginInstall_MigrationKV(t *testing.T) {
	api := &plugintest.API{}
	p := &Plugin{}
	p.SetAPI(api)
	defer api.AssertExpectations(t)

	// Upgrade window: v0.8 defaults one-shot not yet run, older migration KV present.
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Once()
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil).Once()
	require.True(t, p.looksLikePriorPluginInstall(map[string]any{}))

	// While the claim is "running", migration flags still count as prior
	// (SavePluginConfig re-entry during the claim holder's preserve pass).
	api.On("KVGet", kvNewInstallDefaultsV1).Return([]byte(newInstallDefaultsRunning), nil).Once()
	api.On("KVGet", kvPrefixMaxLenV48).Return([]byte("1"), nil).Once()
	require.True(t, p.looksLikePriorPluginInstall(map[string]any{}))

	// After kvNewInstallDefaultsV1 is done, same-version migration flags no
	// longer count as prior (fresh installs write them too).
	api.On("KVGet", kvNewInstallDefaultsV1).Return([]byte(newInstallDefaultsDone), nil).Once()
	require.False(t, p.looksLikePriorPluginInstall(map[string]any{}))

	// No migration KV and no content markers → fresh, even with ApprovalTeam.
	api.On("KVGet", kvNewInstallDefaultsV1).Return(nil, nil).Once()
	api.On("KVGet", kvPrefixMaxLenV48).Return(nil, nil).Once()
	api.On("KVGet", kvBotComplianceStatementMigrated).Return(nil, nil).Once()
	api.On("KVGet", kvBotComplianceEnabledPreserveV1).Return(nil, nil).Once()
	require.False(t, p.looksLikePriorPluginInstall(map[string]any{"approvalteam": "seeded"}))
}
