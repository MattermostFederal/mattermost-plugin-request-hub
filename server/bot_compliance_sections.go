package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	maxBotComplianceSections     = 15
	maxBotComplianceSectionTitle = 120
	maxBotComplianceSectionText  = 8000
)

// botComplianceSection is one Terms step shown to bot requesters.
type botComplianceSection struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	Required bool   `json:"required"`
}

// botComplianceSectionAccept is stored on the request per accepted section.
type botComplianceSectionAccept struct {
	ID         string `json:"id"`
	Title      string `json:"title,omitempty"`
	TextSHA256 string `json:"text_sha256"`
	Text       string `json:"text,omitempty"`
}

// defaultBotComplianceSections is the built-in pack used when Terms are
// required and BotComplianceSections is blank (Use built-in defaults).
func defaultBotComplianceSections() []botComplianceSection {
	return []botComplianceSection{
		{
			ID:       "authorized_use",
			Title:    "Authorized use only",
			Text:     "You will not use this bot, its access tokens, or any associated webhooks for unauthorized, abusive, harmful, deceptive, or illegal activity.",
			Required: true,
		},
		{
			ID:       "responsibility",
			Title:    "Responsibility",
			Text:     "You are responsible for all actions taken with this bot account, including posts, API calls, file access, and webhook traffic, whether performed by you or by systems you connect to the bot.",
			Required: true,
		},
		{
			ID:       "credentials",
			Title:    "Credentials",
			Text:     "You will protect tokens and webhook URLs, store them in an approved secrets manager where required, and revoke or rotate them if they may have been exposed. Delivery DMs that contain secrets may auto-delete; save secrets before they disappear.",
			Required: true,
		},
		{
			ID:       "least_privilege",
			Title:    "Least privilege",
			Text:     "The bot remains a regular Mattermost user (not Team Admin or System Admin). You will not attempt to escalate the bot's role outside approved organizational process.",
			Required: true,
		},
		{
			ID:       "audit_and_review",
			Title:    "Audit and review",
			Text:     "Activity may be audited. Request Hub may retain declaration fields, compliance acceptance, and related history. Misuse may result in revocation of access and other actions under organizational policy.",
			Required: true,
		},
		{
			ID:       "accuracy",
			Title:    "Accuracy",
			Text:     "The purpose, hosting, architecture, and integration details you declare are accurate to the best of your knowledge.",
			Required: true,
		},
	}
}

// effectiveBotComplianceSections returns the Terms pack for requesters.
// Empty custom uses the built-in pack. Non-empty invalid custom returns
// nil — callers must not treat that as built-in (see resolvedBotComplianceSections).
func (c *configuration) effectiveBotComplianceSections() []botComplianceSection {
	sections, err := c.resolvedBotComplianceSections()
	if err != nil {
		return nil
	}
	return sections
}

// resolvedBotComplianceSections returns the Terms pack or an error when
// BotComplianceSections is set but not a valid custom pack.
func (c *configuration) resolvedBotComplianceSections() ([]botComplianceSection, error) {
	raw := strings.TrimSpace(c.BotComplianceSections)
	if raw == "" {
		return defaultBotComplianceSections(), nil
	}
	if sections, ok := parseBotComplianceSections(raw); ok && len(sections) > 0 {
		return sections, nil
	}
	return nil, errors.New("Custom bot Terms are invalid. Fix Bot Compliance Sections in System Console.")
}

func joinBotComplianceSections(sections []botComplianceSection) string {
	var b strings.Builder
	for i, s := range sections {
		if i > 0 {
			b.WriteString("\n\n")
		}
		title := strings.TrimSpace(s.Title)
		text := strings.TrimSpace(s.Text)
		if title != "" {
			b.WriteString(title)
			b.WriteString("\n\n")
		}
		b.WriteString(text)
	}
	return b.String()
}

func parseBotComplianceSections(raw string) ([]botComplianceSection, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	var sections []botComplianceSection
	if err := json.Unmarshal([]byte(raw), &sections); err != nil {
		return nil, false
	}
	cleaned, err := normalizeBotComplianceSections(sections)
	if err != nil || len(cleaned) == 0 {
		return nil, false
	}
	return cleaned, true
}

func normalizeBotComplianceSections(in []botComplianceSection) ([]botComplianceSection, error) {
	if len(in) > maxBotComplianceSections {
		return nil, errors.Errorf("at most %d Terms sections are allowed", maxBotComplianceSections)
	}
	out := make([]botComplianceSection, 0, len(in))
	seen := map[string]struct{}{}
	for i, s := range in {
		id := strings.TrimSpace(s.ID)
		title := strings.TrimSpace(s.Title)
		text := strings.TrimSpace(s.Text)
		if title == "" && text == "" {
			continue
		}
		if title == "" {
			return nil, errors.Errorf("section %d needs a title", i+1)
		}
		if text == "" {
			return nil, errors.Errorf("section %q needs body text", title)
		}
		if len(title) > maxBotComplianceSectionTitle {
			return nil, errors.Errorf("section title %q is too long (max %d)", title, maxBotComplianceSectionTitle)
		}
		if len(text) > maxBotComplianceSectionText {
			return nil, errors.Errorf("section %q body is too long (max %d)", title, maxBotComplianceSectionText)
		}
		if id == "" || !isBotComplianceSectionID(id) {
			id = slugBotComplianceSectionID(title, i)
		}
		if _, dup := seen[id]; dup {
			base := id
			for n := 2; ; n++ {
				cand := fmt.Sprintf("%s_%d", base, n)
				if _, exists := seen[cand]; !exists {
					id = cand
					break
				}
			}
		}
		seen[id] = struct{}{}
		out = append(out, botComplianceSection{
			ID:       id,
			Title:    title,
			Text:     text,
			Required: true, // v1: every configured section must be accepted
		})
	}
	if len(out) == 0 {
		return nil, errors.New("add at least one Terms section")
	}
	return out, nil
}

func isBotComplianceSectionID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func slugBotComplianceSectionID(title string, index int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_':
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "_") {
				b.WriteByte('_')
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	id := strings.Trim(b.String(), "_")
	if id == "" {
		return fmt.Sprintf("section_%d", index+1)
	}
	return id
}

func botComplianceSectionHashMap(sections []botComplianceSection) map[string]string {
	out := make(map[string]string, len(sections))
	for _, s := range sections {
		out[s.ID] = complianceHash(s.Text)
	}
	return out
}

func botComplianceSectionDTOs(sections []botComplianceSection) []botComplianceSectionDTO {
	out := make([]botComplianceSectionDTO, 0, len(sections))
	for _, s := range sections {
		out = append(out, botComplianceSectionDTO{
			ID:       s.ID,
			Title:    s.Title,
			Text:     s.Text,
			Required: true,
			SHA256:   complianceHash(s.Text),
		})
	}
	return out
}

// checkBotComplianceSections validates pack + per-section hashes.
func checkBotComplianceSections(c *configuration, accepted bool, shownPackHash string, sectionHashes map[string]string) (*botCompliance, error) {
	if !c.BotComplianceRequired() {
		return nil, nil
	}
	if !accepted {
		return nil, errors.New(botComplianceRequiredMsg)
	}
	sections, err := c.resolvedBotComplianceSections()
	if err != nil {
		return nil, err
	}
	packText := joinBotComplianceSections(sections)
	packHash := complianceHash(packText)
	switch shownPackHash = strings.TrimSpace(shownPackHash); {
	case shownPackHash == "":
		return nil, errors.New(botComplianceUnseenMsg)
	case shownPackHash != packHash:
		return nil, errors.New(botComplianceChangedMsg)
	}
	accepts := make([]botComplianceSectionAccept, 0, len(sections))
	for _, s := range sections {
		want := complianceHash(s.Text)
		got := strings.TrimSpace(sectionHashes[s.ID])
		if got == "" {
			return nil, errors.Errorf("Accept every Terms section, including %q.", s.Title)
		}
		if got != want {
			return nil, errors.New(botComplianceChangedMsg)
		}
		accepts = append(accepts, botComplianceSectionAccept{
			ID:         s.ID,
			Title:      s.Title,
			TextSHA256: want,
			Text:       s.Text,
		})
	}
	return &botCompliance{
		AcceptedAt: model.GetMillis(),
		TextSHA256: packHash,
		Text:       packText,
		Sections:   accepts,
	}, nil
}
