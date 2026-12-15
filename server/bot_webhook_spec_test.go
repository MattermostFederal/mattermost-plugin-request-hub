package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeBotWebhooks_FromMultiAndLegacy(t *testing.T) {
	t.Run("multi-hook list wins over legacy fields", func(t *testing.T) {
		got, err := normalizeBotWebhooks(botRequestInput{
			Webhooks: []botWebhookSpec{
				{Type: webhookTypeIncoming, ChannelID: "c1", DisplayName: "A"},
				{Type: webhookTypeOutgoing, ChannelID: "c2", DisplayName: "B", CallbackURL: "https://hooks.example.com/out"},
			},
			IncomingWebhookChannelID: "legacy",
		})
		require.NoError(t, err)
		require.Len(t, got, 2)
		require.Equal(t, webhookTypeIncoming, got[0].Type)
		require.Equal(t, "c1", got[0].ChannelID)
		require.Equal(t, webhookTypeOutgoing, got[1].Type)
		require.Equal(t, "https://hooks.example.com/out", got[1].CallbackURL)
	})

	t.Run("legacy single incoming and outgoing", func(t *testing.T) {
		got, err := normalizeBotWebhooks(botRequestInput{
			IncomingWebhookChannelID:   "in1",
			IncomingWebhookDisplayName: "Alerts",
			OutgoingWebhookChannelID:   "out1",
			OutgoingWebhookDisplayName: "Relay",
			OutgoingWebhookCallbackURL: "https://hooks.example.com/out",
		})
		require.NoError(t, err)
		require.Len(t, got, 2)
		require.Equal(t, "in1", got[0].ChannelID)
		require.Equal(t, "out1", got[1].ChannelID)
	})

	t.Run("soft cap", func(t *testing.T) {
		hooks := make([]botWebhookSpec, maxBotWebhooksPerTicket+1)
		for i := range hooks {
			hooks[i] = botWebhookSpec{Type: webhookTypeIncoming, ChannelID: "c1", DisplayName: "h"}
		}
		_, err := normalizeBotWebhooks(botRequestInput{Webhooks: hooks})
		require.Error(t, err)
		require.Contains(t, err.Error(), "At most 5 webhooks")
	})

	t.Run("outgoing needs http callback", func(t *testing.T) {
		_, err := normalizeBotWebhooks(botRequestInput{
			Webhooks: []botWebhookSpec{{Type: webhookTypeOutgoing, ChannelID: "c1", CallbackURL: "ftp://x"}},
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "http or https")
	})
}

func TestSyncLegacyAndEffectiveBotWebhooks(t *testing.T) {
	req := &botRequest{
		Webhooks: []botWebhookSpec{
			{Type: webhookTypeIncoming, ChannelID: "i1", DisplayName: "In1"},
			{Type: webhookTypeIncoming, ChannelID: "i2", DisplayName: "In2"},
			{Type: webhookTypeOutgoing, ChannelID: "o1", DisplayName: "Out1", CallbackURL: "https://hooks.example.com/a"},
			{Type: webhookTypeOutgoing, ChannelID: "o2", DisplayName: "Out2", CallbackURL: "https://hooks.example.com/b"},
		},
	}
	syncLegacyWebhookFields(req)
	require.Equal(t, "i1", req.IncomingWebhookChannelID)
	require.Equal(t, "In1", req.IncomingWebhookDisplayName)
	require.Equal(t, "o1", req.OutgoingWebhookChannelID)
	require.Equal(t, "Out1", req.OutgoingWebhookDisplayName)
	require.Equal(t, "https://hooks.example.com/a", req.OutgoingWebhookCallbackURL)

	require.Equal(t, req.Webhooks, effectiveBotWebhooks(req))

	legacyOnly := &botRequest{
		IncomingWebhookChannelID: "legacy-in", IncomingWebhookDisplayName: "L",
		OutgoingWebhookChannelID: "legacy-out", OutgoingWebhookCallbackURL: "https://hooks.example.com/l",
	}
	got := effectiveBotWebhooks(legacyOnly)
	require.Len(t, got, 2)
	require.Equal(t, "legacy-in", got[0].ChannelID)
	require.Equal(t, "legacy-out", got[1].ChannelID)
}

func TestBotMembershipChannelSet(t *testing.T) {
	set := botMembershipChannelSet(" home ", []string{"a", "", "a", "b"})
	require.Contains(t, set, "home")
	require.Contains(t, set, "a")
	require.Contains(t, set, "b")
	require.Len(t, set, 3)
}

func TestCleanBotWebhookSpec_NameByteCap(t *testing.T) {
	_, err := cleanBotWebhookSpec(botWebhookSpec{
		Type: webhookTypeIncoming, ChannelID: "c1",
		DisplayName: strings.Repeat("é", maxWebhookNameBytes/2+1),
	}, 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Webhook 1 name")
}

func TestCleanBotWebhookSpec_DescriptionAndUsername(t *testing.T) {
	got, err := cleanBotWebhookSpec(botWebhookSpec{
		Type: webhookTypeIncoming, ChannelID: "c1",
		DisplayName: "Alerts", Description: "  build noise  ", Username: "  posts-as  ",
	}, 1)
	require.NoError(t, err)
	require.Equal(t, "build noise", got.Description)
	require.Equal(t, "posts-as", got.Username)

	_, err = cleanBotWebhookSpec(botWebhookSpec{
		Type: webhookTypeIncoming, ChannelID: "c1",
		Description: strings.Repeat("d", maxWebhookDescriptionBytes+1),
	}, 2)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Webhook 2 description")

	_, err = cleanBotWebhookSpec(botWebhookSpec{
		Type: webhookTypeIncoming, ChannelID: "c1",
		Username: strings.Repeat("u", 65),
	}, 3)
	require.Error(t, err)
	require.Contains(t, err.Error(), "username must be 64")
}

func TestNormalizeBotWebhooks_KeepsDescriptionUsername(t *testing.T) {
	got, err := normalizeBotWebhooks(botRequestInput{
		Webhooks: []botWebhookSpec{{
			Type: webhookTypeIncoming, ChannelID: "c1", DisplayName: "In",
			Description: "custom desc", Username: "custom-user",
		}},
	})
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "custom desc", got[0].Description)
	require.Equal(t, "custom-user", got[0].Username)
}
