package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizePluginSettingsMap_LowercaseWinsOverPascalCase(t *testing.T) {
	canonical, err := configurationToMap(&configuration{})
	require.NoError(t, err)

	raw := map[string]any{
		"AllowChannelRequests":   true,  // stale PascalCase
		"allowchannelrequests":   false, // System Console / e2e last write
		"ApprovalTeam":           "old",
		"approvalteam":           "new",
		"BotComplianceStatement": "legacy", // non-setting, keep
	}
	cleaned, changed := normalizePluginSettingsMap(raw, canonical)
	require.True(t, changed)
	require.Equal(t, false, cleaned["allowchannelrequests"])
	require.Equal(t, "new", cleaned["approvalteam"])
	require.NotContains(t, cleaned, "AllowChannelRequests")
	require.NotContains(t, cleaned, "ApprovalTeam")
	require.Equal(t, "legacy", cleaned["BotComplianceStatement"])
}

func TestNormalizePluginSettingsMap_RewritesPascalOnly(t *testing.T) {
	canonical, err := configurationToMap(&configuration{})
	require.NoError(t, err)

	raw := map[string]any{"TwoStepApproverMode": "system_admin"}
	cleaned, changed := normalizePluginSettingsMap(raw, canonical)
	require.True(t, changed)
	require.Equal(t, "system_admin", cleaned["twostepapprovermode"])
	require.NotContains(t, cleaned, "TwoStepApproverMode")
}

func TestMisCasedPluginSettingKeys(t *testing.T) {
	canonical, err := configurationToMap(&configuration{})
	require.NoError(t, err)
	require.Equal(t, []string{"AllowChannelRequests", "TwoStepApproverMode"},
		misCasedPluginSettingKeys(map[string]any{
			"AllowChannelRequests":  true,
			"allowbottokenrequests": true,
			"TwoStepApproverMode":   "system_admin",
		}, canonical))
}
