package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The bot inventory lists the bots Request Hub created, from the bot index:
// what the requester declared, who requested and approved each bot, the
// compliance statement they accepted, and the bot's state and home names
// looked up as of the export. Bots made outside Request Hub, and those it
// created before it kept the index, are not listed.
//
// CSV and PDF match the Security spreadsheet: one field per row, one bot
// per column (or one bot per row). JSON stays a typed list of inventoryRow
// for tooling. Recommended-extra Security fields appear in CSV/PDF only
// when the export is verbose.

const (
	botStatusActive      = "active"
	botStatusDeactivated = "deactivated"
	botStatusDeleted     = "deleted"
	botStatusUnknown     = "unknown"
)

// Security spreadsheet column names, in order. Keep in sync with
// docs/status-requests/03-implementation-progress.md.
var (
	securityCoreColumns = []string{
		"Requester",
		"Bot name",
		"Status",
		"Request ID",
		"Bot ID",
		"Approved",
		"Mattermost team",
		"Channel",
		"Purpose",
		"Authentication method",
		"Privilege level",
		"Data ingestion / capabilities",
		"Integration endpoint",
		"Hosting env",
		"Data transit security",
		"Activity logs",
		"Questionnaire status",
	}
	securityVerboseColumns = []string{
		"Requester name",
		"Requester ID",
		"Owner name",
		"Owner ID",
		"Backup owner name",
		"Backup owner ID",
		"Approver name(s)",
		"Approver ID(s)",
		"T&Cs acceptance",
		"Questionnaire",
		"Questionnaire answers",
	}

	// Inventory CSV/PDF layout: column = Security sheet (one bot per
	// column); row = one bot per row (fields across). JSON ignores layout.
	inventoryLayoutColumn = "column"
	inventoryLayoutRow    = "row"

	// Soft-wrap long free-text cells in column-layout CSV so a long purpose
	// doesn't stretch one bot column across the sheet when opened in Excel.
	// IDs, hashes and URLs are left alone.
	inventoryCSVWrapWidth = 36
	// Cap bot columns per PDF table page so wrapped cells stay readable.
	inventoryPDFBotsPerPage = 4
)

// inventoryRow is one bot in the inventory.
type inventoryRow struct {
	BotID                string `json:"bot_id"`
	BotUsername          string `json:"bot_username"`
	BotDisplayName       string `json:"bot_display_name"`
	BotStatus            string `json:"bot_status"`
	BotActive            bool   `json:"bot_active"`
	HomeTeamID           string `json:"home_team_id"`
	HomeTeamName         string `json:"home_team_name"`
	HomeChannelID        string `json:"home_channel_id"`
	HomeChannelName      string `json:"home_channel_name"`
	HomeChannelHandle    string `json:"home_channel_handle"`
	Purpose              string `json:"purpose"`
	PrivilegeLevel       string `json:"privilege_level"`
	DataIngestion        string `json:"data_ingestion"`
	HostingEnv           string `json:"hosting_env"`
	HostingOtherDetail   string `json:"hosting_other_detail,omitempty"`
	IntegrationURL       string `json:"integration_endpoint"`
	RequesterID          string `json:"requester_id"`
	RequesterUsername    string `json:"requester_username"`
	OwnerID              string `json:"owner_id"`
	OwnerUsername        string `json:"owner_username"`
	BackupOwnerID        string `json:"backup_owner_id,omitempty"`
	BackupOwnerUsername  string `json:"backup_owner_username,omitempty"`
	HasToken             bool   `json:"has_token"`
	HasIncomingWebhook   bool   `json:"has_incoming_webhook"`
	HasOutgoingWebhook   bool   `json:"has_outgoing_webhook"`
	WebhookOwner         string `json:"webhook_owner,omitempty"`
	RequestID            string `json:"request_id"`
	RequestedAt          int64  `json:"requested_at"`
	ApprovedAt           int64  `json:"approved_at"`
	ApprovedByID         string `json:"approved_by_id"`
	ApprovedByUsername   string `json:"approved_by_username"`
	ComplianceAccepted   bool   `json:"compliance_accepted"`
	ComplianceAcceptedAt int64  `json:"compliance_accepted_at"`
	ComplianceTextSHA256 string `json:"compliance_text_sha256"`
	// Questionnaire is every bot questionnaire answer, so the JSON export
	// holds them all; the CSV and PDF show QuestionnaireSummary, the
	// answers to the card fields (BotQuestionnaireCardFields).
	Questionnaire        *questionnaireAnswers `json:"questionnaire,omitempty"`
	QuestionnaireFileID  string                `json:"questionnaire_file_id,omitempty"`
	QuestionnaireSummary string                `json:"-"`
	// QuestionnaireStatus says whether the bot's questionnaire answers the
	// active template, and where its renewal stands when it doesn't.
	QuestionnaireStatus string `json:"questionnaire_status"`
	RHManaged           bool   `json:"rh_managed"`
	AsOf                int64  `json:"as_of"`
}

// inventoryLookups caches the users, teams and channels the inventory
// names, since many bots share them.
type inventoryLookups struct {
	p        *Plugin
	users    map[string]string
	teams    map[string]string
	channels map[string]channelLookup
}

type channelLookup struct {
	display string
	handle  string
}

func (l *inventoryLookups) username(id string) string {
	if id == "" {
		return ""
	}
	if name, ok := l.users[id]; ok {
		return name
	}
	name := ""
	if user, appErr := l.p.API.GetUser(id); appErr == nil && user != nil {
		name = user.Username
	}
	l.users[id] = name
	return name
}

func (l *inventoryLookups) teamName(id string) string {
	if id == "" {
		return ""
	}
	if name, ok := l.teams[id]; ok {
		return name
	}
	name := ""
	if team, appErr := l.p.API.GetTeam(id); appErr == nil && team != nil {
		name = team.DisplayName
	}
	l.teams[id] = name
	return name
}

func (l *inventoryLookups) channel(id string) channelLookup {
	if id == "" {
		return channelLookup{}
	}
	if got, ok := l.channels[id]; ok {
		return got
	}
	got := channelLookup{}
	if channel, appErr := l.p.API.GetChannel(id); appErr == nil && channel != nil {
		got.display = channel.DisplayName
		got.handle = channel.Name
	}
	l.channels[id] = got
	return got
}

// buildBotInventory lists the indexed bots f covers, oldest first: in f's
// hosting environment, requested by f's requester, approved between f's
// dates.
func (p *Plugin) buildBotInventory(f auditExportFilter, asOf int64) ([]inventoryRow, error) {
	entries, err := p.listBotIndex()
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].CreatedAt < entries[j].CreatedAt })
	cardFields := p.getConfiguration().QuestionnaireCardFields()
	activeSHA := ""
	if tmpl, tmplErr := p.activeQuestionnaireTemplate(); tmplErr == nil {
		activeSHA = tmpl.SHA256
	} else {
		p.API.LogWarn("failed to load the bot questionnaire template for the inventory", "error", tmplErr.Error())
	}
	look := &inventoryLookups{p: p, users: map[string]string{}, teams: map[string]string{}, channels: map[string]channelLookup{}}
	rows := make([]inventoryRow, 0, len(entries))
	for _, e := range entries {
		if (f.HostingEnv != "" && e.HostingEnv != f.HostingEnv) || (f.Requester != "" && e.RequesterID != f.Requester) ||
			(f.Since > 0 && e.CreatedAt < f.Since) || (f.Until > 0 && e.CreatedAt > f.Until) {
			continue
		}
		ownerID := strings.TrimSpace(e.OwnerUserID)
		if ownerID == "" {
			ownerID = e.RequesterID
		}
		ch := look.channel(e.HomeChannelID)
		row := inventoryRow{
			BotID: e.BotUserID, BotUsername: e.Username, BotDisplayName: e.DisplayName,
			HomeTeamID: e.HomeTeamID, HomeTeamName: look.teamName(e.HomeTeamID),
			HomeChannelID: e.HomeChannelID, HomeChannelName: ch.display, HomeChannelHandle: ch.handle,
			Purpose: e.Purpose, PrivilegeLevel: e.PrivilegeLevel, DataIngestion: e.DataIngestion,
			HostingEnv: e.HostingEnv, HostingOtherDetail: e.HostingOtherDetail, IntegrationURL: e.IntegrationURL,
			RequesterID: e.RequesterID, RequesterUsername: look.username(e.RequesterID),
			OwnerID: ownerID, OwnerUsername: look.username(ownerID),
			BackupOwnerID: e.BackupOwnerUserID, BackupOwnerUsername: look.username(e.BackupOwnerUserID),
			HasToken: e.HasToken, HasIncomingWebhook: e.HasIncomingWebhook, HasOutgoingWebhook: e.HasOutgoingWebhook,
			RequestID: e.RequestID, RequestedAt: e.RequestedAt, ApprovedAt: e.CreatedAt,
			ApprovedByID: e.ApprovedBy, ApprovedByUsername: look.username(e.ApprovedBy),
			RHManaged: true, AsOf: asOf,
		}
		if e.HasIncomingWebhook || e.HasOutgoingWebhook {
			row.WebhookOwner = inventoryWebhookOwner(row)
		}
		row.Questionnaire, row.QuestionnaireFileID = inventoryQuestionnaire(e.Questionnaire), e.QuestionnaireFileID
		row.QuestionnaireSummary = inventoryQuestionnaireSummary(row.Questionnaire, cardFields)
		if c := e.Compliance; c != nil {
			row.ComplianceAccepted, row.ComplianceAcceptedAt, row.ComplianceTextSHA256 = true, c.AcceptedAt, c.TextSHA256
		}
		row.BotStatus = botStatusUnknown
		bot, appErr := p.API.GetBot(e.BotUserID, true)
		switch {
		case appErr == nil && bot != nil:
			row.BotUsername, row.BotDisplayName = bot.Username, bot.DisplayName
			row.BotStatus, row.BotActive = botStatusActive, bot.DeleteAt == 0
			if !row.BotActive {
				row.BotStatus = botStatusDeactivated
			}
			// Prefer the live Mattermost bot owner when present (as-of export).
			if id := strings.TrimSpace(bot.OwnerId); id != "" {
				row.OwnerID = id
				row.OwnerUsername = look.username(id)
			}
			if row.HasIncomingWebhook || row.HasOutgoingWebhook {
				row.WebhookOwner = inventoryWebhookOwner(row)
			}
		case isNotFound(appErr):
			row.BotStatus = botStatusDeleted
		default:
			p.API.LogWarn("failed to load a bot for the inventory", "bot_user_id", e.BotUserID, "error", appErr.Error())
		}
		row.QuestionnaireStatus = p.inventoryQuestionnaireStatus(e, activeSHA, asOf)
		if row.BotStatus == botStatusDeleted && e.RetiredAt == 0 && row.QuestionnaireStatus != inventoryQuestionnaireCurrent {
			// A deleted bot has nothing left to renew.
			row.QuestionnaireStatus = inventoryQuestionnaireDeleted
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// buildInventoryExport builds the bot inventory export in f's format.
func (p *Plugin) buildInventoryExport(f auditExportFilter, filename string) (*auditExport, error) {
	now := time.Now()
	rows, err := p.buildBotInventory(f, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	layout := inventoryLayout(f)
	out := &auditExport{count: len(rows), detail: map[string]any{"verbose": f.Verbose, "layout": layout}}
	switch f.Format {
	case "json":
		data, err := inventoryJSON(rows)
		if err != nil {
			return nil, err
		}
		out.data, out.filename, out.contentType = data, filename+".json", "application/json"
	case "csv":
		data, err := inventoryCSV(rows, f.Verbose, layout)
		if err != nil {
			return nil, err
		}
		out.data, out.filename, out.contentType = data, filename+".csv", "text/csv; charset=utf-8"
	default:
		out.data, out.filename, out.contentType = p.inventoryPDF(f, rows, now), filename+".pdf", "application/pdf"
	}
	return out, nil
}

// securityColumns returns a fresh copy of the Security field names so
// callers can't mutate the package-level slices.
func securityColumns(verbose bool) []string {
	out := make([]string, len(securityCoreColumns), len(securityCoreColumns)+len(securityVerboseColumns))
	copy(out, securityCoreColumns)
	if verbose {
		out = append(out, securityVerboseColumns...)
	}
	return out
}

// inventoryLayout is f's layout, defaulting to column (Security sheet).
func inventoryLayout(f auditExportFilter) string {
	switch strings.ToLower(strings.TrimSpace(f.Layout)) {
	case inventoryLayoutRow:
		return inventoryLayoutRow
	default:
		return inventoryLayoutColumn
	}
}

func inventoryBotLabel(r inventoryRow) string {
	if r.BotUsername != "" {
		return r.BotUsername
	}
	return r.BotID
}

// inventoryBotColumnKeys returns a unique header for each bot column. When
// two bots share a username (or the username is empty), the bot ID is
// included so one bot can't overwrite another in a map or CSV header.
func inventoryBotColumnKeys(rows []inventoryRow) []string {
	counts := make(map[string]int, len(rows))
	labels := make([]string, len(rows))
	for i, r := range rows {
		labels[i] = inventoryBotLabel(r)
		counts[labels[i]]++
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		if counts[labels[i]] > 1 {
			out[i] = labels[i] + " (" + r.BotID + ")"
			continue
		}
		out[i] = labels[i]
	}
	return out
}

// inventoryCSV writes the Security fields in f's layout:
//   - column (default): Field | bot | bot | …  (one bot per column)
//   - row: header = field names; one bot per data row
func inventoryCSV(rows []inventoryRow, verbose bool, layout string) ([]byte, error) {
	if layout == inventoryLayoutRow {
		return inventoryCSVByRow(rows, verbose)
	}
	return inventoryCSVByColumn(rows, verbose)
}

func inventoryCSVByColumn(rows []inventoryRow, verbose bool) ([]byte, error) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	keys := inventoryBotColumnKeys(rows)
	header := make([]string, 0, 1+len(keys))
	header = append(header, "Field")
	header = append(header, keys...)
	_ = cw.Write(csvRecord(header...))
	for _, col := range securityColumns(verbose) {
		record := make([]string, 0, 1+len(rows))
		record = append(record, col)
		for _, r := range rows {
			record = append(record, inventoryCSVCell(securityCell(r, col), col))
		}
		_ = cw.Write(csvRecord(record...))
	}
	cw.Flush()
	return buf.Bytes(), cw.Error()
}

// inventoryCSVCell soft-wraps long free-text Security fields only. Hashes,
// IDs and URLs stay intact so tooling and SHA-256 values aren't rewritten.
func inventoryCSVCell(s, col string) string {
	switch col {
	case "Purpose", "Data ingestion / capabilities", "Hosting env":
		return wrapInventoryCSVCell(s, inventoryCSVWrapWidth)
	default:
		return s
	}
}

// wrapInventoryCSVCell inserts newlines at rune boundaries so spreadsheet
// apps wrap long values instead of widening a single bot column.
func wrapInventoryCSVCell(s string, width int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if width <= 0 || len(runes) <= width {
		return s
	}
	var b strings.Builder
	for len(runes) > 0 {
		if len(runes) <= width {
			b.WriteString(string(runes))
			break
		}
		chunk := runes[:width]
		cut := -1
		for i := len(chunk) - 1; i >= width/3; i-- {
			switch chunk[i] {
			case ' ', '\t', '-', '/', '_', ',', ';':
				cut = i
			}
			if cut >= 0 {
				break
			}
		}
		if cut < 0 {
			cut = width
		}
		end := cut
		for end > 0 && (runes[end-1] == ' ' || runes[end-1] == '\t') {
			end--
		}
		b.WriteString(string(runes[:end]))
		b.WriteByte('\n')
		start := cut
		for start < len(runes) && (runes[start] == ' ' || runes[start] == '\t') {
			start++
		}
		runes = runes[start:]
	}
	return b.String()
}

func inventoryCSVByRow(rows []inventoryRow, verbose bool) ([]byte, error) {
	cols := securityColumns(verbose)
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	_ = cw.Write(csvRecord(cols...))
	for _, r := range rows {
		record := make([]string, 0, len(cols))
		for _, col := range cols {
			record = append(record, securityCell(r, col))
		}
		_ = cw.Write(csvRecord(record...))
	}
	cw.Flush()
	return buf.Bytes(), cw.Error()
}

// inventoryJSON encodes one typed inventoryRow per bot (snake_case fields
// for tooling). Layout and verbose apply to CSV/PDF only. Integration
// endpoints are scrubbed the same way as CSV/PDF.
func inventoryJSON(rows []inventoryRow) ([]byte, error) {
	if rows == nil {
		rows = []inventoryRow{}
	}
	out := make([]inventoryRow, len(rows))
	copy(out, rows)
	for i := range out {
		out[i].IntegrationURL = inventoryEndpointCell(out[i].IntegrationURL)
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func securityCell(r inventoryRow, col string) string {
	switch col {
	case "Requester":
		if r.RequesterUsername != "" {
			return r.RequesterUsername
		}
		return r.RequesterID
	case "Bot name":
		return r.BotUsername
	case "Status":
		return r.BotStatus
	case "Request ID":
		return r.RequestID
	case "Bot ID":
		return r.BotID
	case "Approved":
		return inventoryApprovedCell(r)
	case "Mattermost team":
		return r.HomeTeamName
	case "Channel":
		return inventoryChannelCell(r)
	case "Purpose":
		return r.Purpose
	case "Authentication method":
		return inventoryAuthMethod(r)
	case "Privilege level":
		return privilegeLabel(r.PrivilegeLevel)
	case "Data ingestion / capabilities":
		return r.DataIngestion
	case "Integration endpoint":
		return inventoryEndpointCell(r.IntegrationURL)
	case "Hosting env":
		return inventoryHostingCell(r)
	case "Data transit security":
		return inventoryTransitSecurity(r.IntegrationURL)
	case "Activity logs":
		return strconv.FormatBool(r.RHManaged)
	case "Questionnaire status":
		return r.QuestionnaireStatus
	case "Requester name":
		return r.RequesterUsername
	case "Requester ID":
		return r.RequesterID
	case "Owner name":
		return r.OwnerUsername
	case "Owner ID":
		return r.OwnerID
	case "Backup owner name":
		return r.BackupOwnerUsername
	case "Backup owner ID":
		return r.BackupOwnerID
	case "Approver name(s)":
		return r.ApprovedByUsername
	case "Approver ID(s)":
		return r.ApprovedByID
	case "T&Cs acceptance":
		return inventoryTCsAcceptance(r)
	case "Questionnaire":
		if r.Questionnaire == nil {
			return "not attached"
		}
		return questionnaireStatus(r.Questionnaire)
	case "Questionnaire answers":
		return r.QuestionnaireSummary
	default:
		return ""
	}
}

// inventoryEndpointCell drops userinfo, query and fragment so exports
// never reprint credentials that may have been pasted into a URL. Used for
// CSV, PDF, inventory JSON, and forensic JSON.
func inventoryEndpointCell(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return raw
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// inventoryApprovedCell is yes when Request Hub recorded an approval for
// this bot (every indexed bot was approved to be created).
func inventoryApprovedCell(r inventoryRow) string {
	if r.ApprovedByID != "" || r.ApprovedAt > 0 {
		return "yes"
	}
	if r.RHManaged {
		return "yes"
	}
	return "no"
}

func inventoryChannelCell(r inventoryRow) string {
	if r.HomeChannelID == "" && r.HomeChannelHandle == "" && r.HomeChannelName == "" {
		return ""
	}
	switch {
	case r.HomeChannelHandle != "":
		return "~" + r.HomeChannelHandle + " (home)"
	case r.HomeChannelName != "":
		return r.HomeChannelName + " (home)"
	default:
		return r.HomeChannelID + " (home, not found)"
	}
}

func inventoryHostingCell(r inventoryRow) string {
	label := hostingEnvLabel(r.HostingEnv)
	if r.HostingOtherDetail != "" {
		if label == "" {
			return r.HostingOtherDetail
		}
		return label + " — " + r.HostingOtherDetail
	}
	return label
}

func inventoryTransitSecurity(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" {
		return ""
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "HTTPS required for declared URLs"
	}
	return "Declared URL is not HTTPS"
}

func inventoryAuthMethod(r inventoryRow) string {
	s := inventoryAuthSummary(r)
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// inventoryQuestionnaire is q as the export shows it: a copy whose link
// answers (questionnaireURLFields) are scrubbed like the endpoint column,
// so a token in a query string doesn't leave in the JSON or the summaries.
func inventoryQuestionnaire(q *questionnaireAnswers) *questionnaireAnswers {
	if q == nil {
		return nil
	}
	out := *q
	out.Answers = slices.Clone(q.Answers)
	for i := range out.Answers {
		if slices.Contains(questionnaireURLFields, out.Answers[i].Field) {
			out.Answers[i].Value = inventoryEndpointCell(out.Answers[i].Value)
		}
	}
	return &out
}

// inventoryQuestionnaireSummary is the answers to cardFields, one
// "question: answer" line each, each answer cut to the card's length.
func inventoryQuestionnaireSummary(q *questionnaireAnswers, cardFields []string) string {
	var lines []string
	for _, a := range questionnaireSummary(q, cardFields) {
		lines = append(lines, clip(oneLine(a.Label), questionnaireCardLabelLen)+": "+clip(oneLine(a.Value), questionnaireCardSummaryLen))
	}
	return strings.Join(lines, "\n")
}

func inventoryTCsAcceptance(r inventoryRow) string {
	if !r.ComplianceAccepted || r.ComplianceTextSHA256 == "" {
		return ""
	}
	at := rfc3339(r.ComplianceAcceptedAt)
	if at == "" {
		return "sha256:" + r.ComplianceTextSHA256
	}
	return "sha256:" + r.ComplianceTextSHA256 + " @ " + at
}

// inventoryPDF lays the inventory out for reading in f's layout.
func (p *Plugin) inventoryPDF(f auditExportFilter, rows []inventoryRow, now time.Time) []byte {
	layout := inventoryLayout(f)
	doc := newPDF("Request Hub bot inventory", now)
	doc.text("Request Hub bot inventory", 18, true)
	doc.space(4)
	doc.text(fmt.Sprintf("Generated %s. %s. %d %s.", formatAuditTime(now.UnixMilli()), strings.TrimSuffix(p.describeExportFilter(f), "."),
		len(rows), plural(len(rows), "bot", "bots")), 10, false)
	doc.space(4)
	if layout == inventoryLayoutColumn {
		doc.text("Column layout: field names down the left, one bot per column. Long values wrap inside each cell so a long purpose does not widen a column. "+
			"Purpose, hosting and the integration endpoint are what the requester declared. Privilege and data ingestion are the plugin's fixed policy for newer bots, and what the requester declared for older ones.", 9, false)
	} else {
		doc.text("Row layout: one bot per block with Security field names. "+
			"Purpose, hosting and the integration endpoint are what the requester declared. Privilege and data ingestion are the plugin's fixed policy for newer bots, and what the requester declared for older ones.", 9, false)
	}
	doc.text("Bot status and home names are as of this export. Bots made outside Request Hub, and bots it created before it kept a bot index, are not listed.", 9, false)
	if len(rows) == 0 {
		doc.space(12)
		doc.text("No bots match.", 11, false)
		return doc.bytes()
	}
	if layout == inventoryLayoutColumn {
		inventoryPDFByColumn(doc, rows, f.Verbose)
		return doc.bytes()
	}
	for _, r := range rows {
		doc.space(10)
		doc.ensure(220)
		doc.rule()
		heading := inventoryBotLabel(r)
		if r.BotUsername != "" {
			heading = "@" + r.BotUsername
		}
		if r.BotDisplayName != "" {
			heading += " (" + r.BotDisplayName + ")"
		}
		doc.text(heading, 12, true)
		doc.space(2)
		for _, col := range securityColumns(f.Verbose) {
			doc.field(col, orBlank(securityCell(r, col), "—"), 9)
		}
	}
	return doc.bytes()
}

// inventoryPDFByColumn draws a wrapped table: Field | bot | bot | …
// Bots are chunked across pages so each cell keeps a readable width.
func inventoryPDFByColumn(doc *pdfDoc, rows []inventoryRow, verbose bool) {
	const size = 8.0
	fields := securityColumns(verbose)
	keys := inventoryBotColumnKeys(rows)
	for start := 0; start < len(rows); start += inventoryPDFBotsPerPage {
		end := min(start+inventoryPDFBotsPerPage, len(rows))
		chunk := rows[start:end]
		chunkKeys := keys[start:end]
		cols := 1 + len(chunk)
		colW := pdfTextWidth / float64(cols)
		if start > 0 || len(rows) > inventoryPDFBotsPerPage {
			doc.space(10)
			doc.text(fmt.Sprintf("Bots %d–%d of %d", start+1, end, len(rows)), 10, true)
		}
		headers := make([]string, 0, cols)
		headers = append(headers, "Field")
		headers = append(headers, chunkKeys...)
		doc.space(6)
		doc.tableRow(headers, colW, size, true)
		doc.rule()
		for _, field := range fields {
			cells := make([]string, 0, cols)
			cells = append(cells, field)
			for _, r := range chunk {
				cells = append(cells, orBlank(securityCell(r, field), "—"))
			}
			doc.tableRowContinuing(cells, headers, colW, size, false)
		}
	}
}

func orBlank(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// inventoryWebhookOwner is "@bot (bot owned by @owner)" for bot-bundled hooks.
// Usernames only (IDs are already on the owner_id / bot_id columns).
func inventoryWebhookOwner(r inventoryRow) string {
	bot := "@" + r.BotUsername
	if r.BotUsername == "" {
		bot = r.BotID
	}
	owner := "@" + r.OwnerUsername
	if r.OwnerUsername == "" {
		owner = r.OwnerID
		if owner == "" {
			owner = "unknown"
		}
	}
	return fmt.Sprintf("%s (bot owned by %s)", bot, owner)
}

func inventoryAuthSummary(r inventoryRow) string {
	var parts []string
	if r.HasToken {
		parts = append(parts, "bot access token")
	}
	if r.HasIncomingWebhook {
		parts = append(parts, "incoming webhook")
	}
	if r.HasOutgoingWebhook {
		parts = append(parts, "outgoing webhook")
	}
	return strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Questionnaire statuses in the inventory.
const (
	inventoryQuestionnaireCurrent = "current"
	inventoryQuestionnaireNone    = "no questionnaire"
	inventoryQuestionnaireOlder   = "older template"
	inventoryQuestionnaireRetired = "retired"
	inventoryQuestionnaireUnknown = "unknown (template could not be read)"
	inventoryQuestionnaireDeleted = "bot deleted"
	inventoryRenewalDue           = "renewal due"
	inventoryRenewalUnderReview   = "renewal under review"
	inventoryRenewalDeactivated   = "deactivated: renewal overdue"
	inventoryRenewalAdminOverrode = "renewal overdue (reactivated by an admin)"
)

// inventoryQuestionnaireStatus is e's questionnaire status as of now,
// read against the active template rather than only the stored state, so
// the export is right even before the daily sweep has run.
func (p *Plugin) inventoryQuestionnaireStatus(e botIndexEntry, activeSHA string, now int64) string {
	switch {
	case e.RetiredAt != 0:
		return inventoryQuestionnaireRetired
	case activeSHA == "":
		return inventoryQuestionnaireUnknown
	case !questionnaireOutOfDate(e, activeSHA):
		return inventoryQuestionnaireCurrent
	case !renewalOpen(e, activeSHA, p.getConfiguration().QuestionnaireRequired()):
		if e.Questionnaire == nil {
			return inventoryQuestionnaireNone
		}
		return inventoryQuestionnaireOlder
	}
	r := e.Renewal
	switch {
	case r == nil:
		return inventoryRenewalDue
	case r.DeactivatedAt != 0 && !r.AdminReactivated:
		return inventoryRenewalDeactivated
	case r.AdminReactivated:
		return inventoryRenewalAdminOverrode
	case p.renewalRequestLive(r.PendingRequestID, now):
		return inventoryRenewalUnderReview
	case r.Deadline != 0:
		return inventoryRenewalDue + " by " + time.UnixMilli(r.Deadline).UTC().Format("2006-01-02")
	}
	return inventoryRenewalDue
}
