package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
)

const (
	botComplianceRequiredMsg = "Accept the bot compliance statement to submit this request."
	botComplianceChangedMsg  = "The bot compliance statement changed after you opened the form. Read it again and resubmit."
	botComplianceUnseenMsg   = "Open the bot form again so it shows the current compliance statement, then resubmit."
	botComplianceMCPMsg      = "Bot requests through an agent are off while the bot compliance statement is required. Use the Request a Bot Account form or the bot slash command."

	// complianceHashShort is how many characters of the hash name the
	// statement in notes and cards.
	complianceHashShort = 8
)

// botCompliance records the requester's acceptance of the compliance
// statement: when, and the exact text, so a later change to the setting
// doesn't rewrite what they accepted. Sections holds per-step acceptances
// when the Terms pack has more than a single blob.
type botCompliance struct {
	AcceptedAt int64                        `json:"accepted_at"`
	TextSHA256 string                       `json:"text_sha256"`
	Text       string                       `json:"text"`
	Sections   []botComplianceSectionAccept `json:"sections,omitempty"`
}

// BotComplianceRequired reports whether bot requesters must accept the
// compliance statement.
func (c *configuration) BotComplianceRequired() bool {
	return c.BotComplianceEnabled
}

// BotComplianceText returns the pack text bot requesters accept (joined
// section titles + bodies). Used for slash-command display and the pack hash.
func (c *configuration) BotComplianceText() string {
	return joinBotComplianceSections(c.effectiveBotComplianceSections())
}

// complianceHash is the SHA-256 of a compliance statement, in hex.
func complianceHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func shortHash(hash string) string {
	if len(hash) > complianceHashShort {
		return hash[:complianceHashShort]
	}
	return hash
}

// checkBotCompliance returns the acceptance to store with a bot request, or
// nil when no acceptance is required. shownHash is the hash of the statement
// the requester was shown, and it must match the current statement, so the
// stored acceptance names text they actually saw. A missing hash is refused
// too: only the slash command, whose --accept-compliance means "the
// statement configured now", passes the current hash itself.
func checkBotCompliance(c *configuration, accepted bool, shownHash string, sectionHashes map[string]string) (*botCompliance, error) {
	return checkBotComplianceSections(c, accepted, shownHash, sectionHashes)
}

// complianceAuditDetail is what a submission records about the acceptance.
func complianceAuditDetail(bc *botCompliance) map[string]any {
	if bc == nil {
		return nil
	}
	return map[string]any{
		"compliance_accepted":    true,
		"compliance_accepted_at": bc.AcceptedAt,
		"compliance_text_sha256": bc.TextSHA256,
	}
}

// complianceNote is the short line naming the accepted statement.
func complianceNote(bc *botCompliance) string {
	return fmt.Sprintf("accepted the bot compliance statement (sha256 %s)", shortHash(bc.TextSHA256))
}

// slashComplianceText is the reply to a bot slash command sent without
// --accept-compliance while the statement is required.
func slashComplianceText(c *configuration) string {
	return "Bot requests need you to accept this statement:\n\n> " +
		strings.ReplaceAll(c.BotComplianceText(), "\n", "\n> ") +
		"\n\nTo accept it, run the command again with `--accept-compliance`."
}

// botFormDTO is what the webapp needs from the server for bot forms: the
// Terms and Conditions statement shown in the submit popup, and the hosting
// codes the bot inventory export can be narrowed by.
type botFormDTO struct {
	Compliance    botComplianceDTO    `json:"compliance"`
	HostingEnvs   []botOptionDTO      `json:"hosting_envs"`
	Questionnaire botQuestionnaireDTO `json:"questionnaire"`
}

// botQuestionnaireDTO tells the bot form to offer the onboarding
// questionnaire, and whether a request must attach it.
type botQuestionnaireDTO struct {
	Enabled  bool `json:"enabled"`
	Required bool `json:"required"`
}

type botOptionDTO struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type botComplianceDTO struct {
	Enabled  bool                      `json:"enabled"`
	Text     string                    `json:"text,omitempty"`
	SHA256   string                    `json:"sha256,omitempty"`
	Sections []botComplianceSectionDTO `json:"sections,omitempty"`
}

type botComplianceSectionDTO struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	Required bool   `json:"required"`
	SHA256   string `json:"sha256"`
}

// handleBotForm serves whether the compliance statement is required and
// its sections/text/hash for the Terms and Conditions popup on submit.
func (p *Plugin) handleBotForm(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireUserID(w, r); !ok {
		return
	}
	c := p.getConfiguration()
	out := botFormDTO{Questionnaire: botQuestionnaireDTO{Enabled: true, Required: c.QuestionnaireRequired()}}
	for _, code := range c.HostingEnvs() {
		out.HostingEnvs = append(out.HostingEnvs, botOptionDTO{Value: code, Label: hostingEnvLabel(code)})
	}
	if c.BotComplianceRequired() {
		sections, err := c.resolvedBotComplianceSections()
		if err != nil {
			// Enabled but empty: UI/API must not show a silent built-in fallback.
			out.Compliance = botComplianceDTO{Enabled: true}
		} else {
			text := joinBotComplianceSections(sections)
			out.Compliance = botComplianceDTO{
				Enabled:  true,
				Text:     text,
				SHA256:   complianceHash(text),
				Sections: botComplianceSectionDTOs(sections),
			}
		}
	}
	writeJSON(w, out)
}
