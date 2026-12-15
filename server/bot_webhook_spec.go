package main

import (
	"fmt"
	"strings"

	"github.com/pkg/errors"
)

// maxBotWebhooksPerTicket caps incoming+outgoing hooks on one bot request.
const maxBotWebhooksPerTicket = 5

// botWebhookSpec is one incoming or outgoing webhook requested with a bot.
type botWebhookSpec struct {
	Type        string `json:"type"` // webhookTypeIncoming | webhookTypeOutgoing
	ChannelID   string `json:"channel_id"`
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	Username    string `json:"username,omitempty"`     // posts-as; defaults to the bot username on create
	CallbackURL string `json:"callback_url,omitempty"` // outgoing only
}

// normalizeBotWebhooks builds the webhook list from the multi-hook field or
// the legacy single incoming/outgoing fields. Empty when none were requested.
func normalizeBotWebhooks(input botRequestInput) ([]botWebhookSpec, error) {
	if len(input.Webhooks) > 0 {
		out := make([]botWebhookSpec, 0, len(input.Webhooks))
		for i, w := range input.Webhooks {
			spec, err := cleanBotWebhookSpec(w, i+1)
			if err != nil {
				return nil, err
			}
			out = append(out, spec)
		}
		if len(out) > maxBotWebhooksPerTicket {
			return nil, errors.Errorf("At most %d webhooks can be requested with one bot ticket.", maxBotWebhooksPerTicket)
		}
		return out, nil
	}

	var out []botWebhookSpec
	if ch := strings.TrimSpace(input.IncomingWebhookChannelID); ch != "" {
		out = append(out, botWebhookSpec{
			Type:        webhookTypeIncoming,
			ChannelID:   ch,
			DisplayName: strings.TrimSpace(input.IncomingWebhookDisplayName),
		})
	}
	if ch := strings.TrimSpace(input.OutgoingWebhookChannelID); ch != "" {
		out = append(out, botWebhookSpec{
			Type:        webhookTypeOutgoing,
			ChannelID:   ch,
			DisplayName: strings.TrimSpace(input.OutgoingWebhookDisplayName),
			CallbackURL: strings.TrimSpace(input.OutgoingWebhookCallbackURL),
		})
	}
	for i := range out {
		spec, err := cleanBotWebhookSpec(out[i], i+1)
		if err != nil {
			return nil, err
		}
		out[i] = spec
	}
	return out, nil
}

func cleanBotWebhookSpec(w botWebhookSpec, n int) (botWebhookSpec, error) {
	typ := strings.TrimSpace(w.Type)
	switch typ {
	case webhookTypeIncoming, webhookTypeOutgoing:
	default:
		return botWebhookSpec{}, errors.Errorf("Webhook %d: type must be %q or %q.", n, webhookTypeIncoming, webhookTypeOutgoing)
	}
	ch := strings.TrimSpace(w.ChannelID)
	if ch == "" {
		return botWebhookSpec{}, errors.Errorf("Webhook %d: pick a channel.", n)
	}
	name := strings.TrimSpace(w.DisplayName)
	if err := checkByteLen(fmt.Sprintf("Webhook %d name", n), name, maxWebhookNameBytes); err != nil {
		return botWebhookSpec{}, err
	}
	desc := strings.TrimSpace(w.Description)
	if err := checkByteLen(fmt.Sprintf("Webhook %d description", n), desc, maxWebhookDescriptionBytes); err != nil {
		return botWebhookSpec{}, err
	}
	uname := strings.TrimSpace(w.Username)
	if len(uname) > 64 {
		return botWebhookSpec{}, errors.Errorf("Webhook %d: username must be 64 characters or fewer", n)
	}
	callback := strings.TrimSpace(w.CallbackURL)
	if typ == webhookTypeOutgoing {
		if err := checkCallbackURL(callback); err != nil {
			return botWebhookSpec{}, errors.Wrapf(err, "webhook %d", n)
		}
	} else {
		callback = ""
	}
	return botWebhookSpec{Type: typ, ChannelID: ch, DisplayName: name, Description: desc, Username: uname, CallbackURL: callback}, nil
}

// botMembershipChannelSet is home + join channels for a bot request.
func botMembershipChannelSet(homeChannelID string, joinChannelIDs []string) map[string]struct{} {
	set := map[string]struct{}{}
	if id := strings.TrimSpace(homeChannelID); id != "" {
		set[id] = struct{}{}
	}
	for _, id := range joinChannelIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			set[id] = struct{}{}
		}
	}
	return set
}

// syncLegacyWebhookFields copies the first incoming and first outgoing spec
// into the legacy single-hook fields so older readers of stored requests still work.
func syncLegacyWebhookFields(req *botRequest) {
	req.IncomingWebhookChannelID = ""
	req.IncomingWebhookDisplayName = ""
	req.OutgoingWebhookChannelID = ""
	req.OutgoingWebhookDisplayName = ""
	req.OutgoingWebhookCallbackURL = ""
	for _, w := range req.Webhooks {
		switch w.Type {
		case webhookTypeIncoming:
			if req.IncomingWebhookChannelID == "" {
				req.IncomingWebhookChannelID = w.ChannelID
				req.IncomingWebhookDisplayName = w.DisplayName
			}
		case webhookTypeOutgoing:
			if req.OutgoingWebhookChannelID == "" {
				req.OutgoingWebhookChannelID = w.ChannelID
				req.OutgoingWebhookDisplayName = w.DisplayName
				req.OutgoingWebhookCallbackURL = w.CallbackURL
			}
		}
	}
}

// effectiveBotWebhooks returns Webhooks, or synthesizes them from legacy fields.
func effectiveBotWebhooks(req *botRequest) []botWebhookSpec {
	if len(req.Webhooks) > 0 {
		return req.Webhooks
	}
	var out []botWebhookSpec
	if req.IncomingWebhookChannelID != "" {
		out = append(out, botWebhookSpec{
			Type: webhookTypeIncoming, ChannelID: req.IncomingWebhookChannelID,
			DisplayName: req.IncomingWebhookDisplayName,
		})
	}
	if req.OutgoingWebhookChannelID != "" {
		out = append(out, botWebhookSpec{
			Type: webhookTypeOutgoing, ChannelID: req.OutgoingWebhookChannelID,
			DisplayName: req.OutgoingWebhookDisplayName, CallbackURL: req.OutgoingWebhookCallbackURL,
		})
	}
	return out
}
