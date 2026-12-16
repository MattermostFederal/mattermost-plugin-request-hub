package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

// The bot forensic export traces one bot over a date range, for Security
// to answer "what did this bot do": what Request Hub knows of it, the bot
// record, where it is now, approved-vs-live membership drift, and the
// posts it made. CSV format is a zip of dense sheets; JSON is one nested
// document. Both are capped so one export can't load the server or fill a DM.

const (
	forensicMaxDays  = 90
	forensicMaxPosts = 5000
	forensicMaxBytes = 20 << 20
	// forensicMaxScanned bounds how many posts are read looking for the
	// bot's, so a busy channel can't make the export run for minutes.
	forensicMaxScanned = 200000
	forensicPageSize   = 200
	// forensicTeamDefaultGrace is how close a join into a Mattermost team
	// default may be to approval and still be tagged team_default (not
	// joined_after_approval). Team join can land a few ms before the
	// approved event is recorded. Defaults still need an RH ticket.
	forensicTeamDefaultGrace = 5 * time.Minute
)

const forensicMaxWindow = forensicMaxDays * 24 * time.Hour

// forensicLimitations go in every forensic export, so a reader knows what
// it can't show.
var forensicLimitations = []string{
	"membership_live lists public/private channels the bot is in now. DMs/GMs are omitted (not proof the bot cannot DM).",
	"membership_drift compares that list to the RH approved set. Every live channel needs an RH ticket, including team defaults. likely_cause is a hint only.",
	"Soft-deleted posts are omitted from the post scan (not proof the bot cannot delete).",
	"API calls with the bot token are not in this export; use server audit / SIEM.",
	"Only channels the bot is in now, its home channel and its webhook channels are scanned for posts. Channels it has left (except home/webhook) are not.",
}

// Drift status / likely_cause values written into membership_drift.
const (
	driftStatusOK              = "ok"
	driftStatusUndeclared      = "undeclared"
	driftStatusMissingApproved = "missing_approved"

	driftCauseTeamDefault         = "team_default"
	driftCauseJoinedAfterApproval = "joined_after_approval"
	driftCauseWebhookOrHome       = "webhook_or_home_resync"
	driftCauseUnspecified         = "unspecified"

	reviewReasonUndeclaredMembership = "undeclared_membership"
	reviewReasonMissingApproved      = "missing_approved"
	reviewReasonPostsInUndeclared    = "posts_in_undeclared"
)

// forensicExport is the bot forensic export document (JSON, and the
// source for the CSV zip sheets).
type forensicExport struct {
	BotID       string `json:"bot_id"`
	GeneratedAt int64  `json:"generated_at"`
	Since       int64  `json:"since"`
	Until       int64  `json:"until"`
	// RHManaged is whether Request Hub created the bot and indexed it.
	RHManaged bool            `json:"rh_managed"`
	Index     *botIndexEntry  `json:"index,omitempty"`
	History   *requestHistory `json:"history,omitempty"`
	// Bot is nil when the bot is gone.
	Bot       *model.Bot        `json:"bot,omitempty"`
	BotStatus string            `json:"bot_status"`
	Teams     []forensicTeam    `json:"teams"`
	Scanned   []forensicChannel `json:"scanned_channels"`
	Posts     []forensicPost    `json:"posts"`
	Files     []forensicFile    `json:"files"`
	PostCount int               `json:"post_count"`
	Truncated bool              `json:"truncated"`
	// TruncatedReason says which cap cut the export short.
	TruncatedReason string   `json:"truncated_reason,omitempty"`
	Limitations     []string `json:"limitations"`

	Approved        []forensicApprovedChannel `json:"approved,omitempty"`
	MembershipLive  []forensicLiveChannel     `json:"membership_live,omitempty"`
	MembershipDrift []forensicDriftRow        `json:"membership_drift,omitempty"`
	DriftSummary    *forensicDriftSummary     `json:"drift_summary,omitempty"`
}

type forensicTeam struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Channels    []forensicChannel `json:"channels"`
}

type forensicChannel struct {
	ID          string `json:"id"`
	TeamID      string `json:"team_id,omitempty"`
	Name        string `json:"name,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Type        string `json:"type,omitempty"`
	Archived    bool   `json:"archived,omitempty"`
	// Why says why a channel was scanned: member, home or webhook.
	Why string `json:"why,omitempty"`
	// Missing is set when the channel couldn't be loaded.
	Missing bool `json:"missing,omitempty"`
	// JoinAt is when the bot joined, when known (Unix millis).
	JoinAt int64 `json:"join_at,omitempty"`
}

type forensicPost struct {
	ID        string         `json:"id"`
	ChannelID string         `json:"channel_id"`
	RootID    string         `json:"root_id,omitempty"`
	CreateAt  int64          `json:"create_at"`
	UpdateAt  int64          `json:"update_at"`
	EditAt    int64          `json:"edit_at,omitempty"`
	Type      string         `json:"type,omitempty"`
	Message   string         `json:"message"`
	Props     map[string]any `json:"props,omitempty"`
	FileIDs   []string       `json:"file_ids,omitempty"`
}

type forensicFile struct {
	ID        string `json:"id"`
	PostID    string `json:"post_id"`
	Name      string `json:"name,omitempty"`
	Extension string `json:"extension,omitempty"`
	Size      int64  `json:"size,omitempty"`
	MimeType  string `json:"mime_type,omitempty"`
	CreateAt  int64  `json:"create_at,omitempty"`
	Missing   bool   `json:"missing,omitempty"`
}

type forensicApprovedChannel struct {
	RequestID   string `json:"request_id,omitempty"`
	ApprovedAt  int64  `json:"approved_at,omitempty"`
	Role        string `json:"role"`
	TeamID      string `json:"team_id,omitempty"`
	TeamName    string `json:"team_name,omitempty"`
	ChannelID   string `json:"channel_id"`
	ChannelName string `json:"channel_name,omitempty"`
}

type forensicLiveChannel struct {
	TeamName    string `json:"team_name,omitempty"`
	ChannelName string `json:"channel_name,omitempty"`
	ChannelID   string `json:"channel_id"`
	ChannelType string `json:"channel_type,omitempty"`
	JoinedAt    int64  `json:"joined_at,omitempty"`
}

type forensicDriftRow struct {
	ChannelName          string `json:"channel_name,omitempty"`
	TeamName             string `json:"team_name,omitempty"`
	ChannelID            string `json:"channel_id"`
	InApproved           bool   `json:"in_approved"`
	InLive               bool   `json:"in_live"`
	ApprovedRole         string `json:"approved_role,omitempty"`
	Status               string `json:"status"`
	LikelyCause          string `json:"likely_cause,omitempty"`
	JoinAt               int64  `json:"join_at,omitempty"`
	MinutesAfterApproval *int   `json:"minutes_after_approval,omitempty"`
	PostsInWindow        int    `json:"posts_in_window"`
	EvidenceNote         string `json:"evidence_note,omitempty"`
}

type forensicDriftSummary struct {
	OK                int      `json:"ok"`
	Undeclared        int      `json:"undeclared"`
	MissingApproved   int      `json:"missing_approved"`
	PostsInUndeclared int      `json:"posts_in_undeclared"`
	NeedsReview       bool     `json:"needs_review"`
	ReviewReasons     []string `json:"review_reasons,omitempty"`
	Headline          string   `json:"headline"`
}

// buildForensicExport builds the bot forensic export f asks for.
func (p *Plugin) buildForensicExport(f auditExportFilter, filename string) (*auditExport, error) {
	fx, err := p.buildBotForensic(f.BotID, f.Since, f.Until, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	fx = scrubForensicExportURLs(fx)
	detail := map[string]any{
		"truncated": fx.Truncated, "rh_managed": fx.RHManaged, "channels_scanned": len(fx.Scanned),
	}
	if fx.DriftSummary != nil {
		detail["needs_review"] = fx.DriftSummary.NeedsReview
		detail["undeclared"] = fx.DriftSummary.Undeclared
		detail["missing_approved"] = fx.DriftSummary.MissingApproved
		detail["posts_in_undeclared"] = fx.DriftSummary.PostsInUndeclared
	}
	if f.Format == "csv" {
		data, err := encodeForensicZip(fx)
		if err != nil {
			return nil, err
		}
		return &auditExport{
			data: data, filename: filename + ".zip", contentType: "application/zip", count: fx.PostCount, detail: detail,
		}, nil
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(fx); err != nil {
		return nil, err
	}
	return &auditExport{
		data: buf.Bytes(), filename: filename + ".json", contentType: "application/json", count: fx.PostCount, detail: detail,
	}, nil
}

// scrubForensicExportURLs returns a shallow copy of fx with declared
// integration and architecture URLs, and the questionnaire's link answers,
// scrubbed (no userinfo, query, or fragment) so JSON and forensic.json
// match CSV/PDF inventory hygiene.
func scrubForensicExportURLs(fx *forensicExport) *forensicExport {
	if fx == nil {
		return nil
	}
	out := *fx
	if fx.Index != nil {
		idx := *fx.Index
		idx.IntegrationURL = inventoryEndpointCell(idx.IntegrationURL)
		idx.ArchitectureURL = inventoryEndpointCell(idx.ArchitectureURL)
		idx.Questionnaire = inventoryQuestionnaire(idx.Questionnaire)
		idx.Webhooks = scrubForensicWebhookIDs(idx.Webhooks)
		out.Index = &idx
	}
	if fx.History != nil {
		h := *fx.History
		h.Request = scrubExportURLFieldsInJSON(h.Request)
		out.History = &h
	}
	return &out
}

// scrubForensicWebhookIDs returns a copy of the indexed hooks with incoming
// hook IDs blanked. An incoming webhook's ID is its secret URL path segment:
// anyone holding it can post as the bot. The forensic export is DM'd to
// approved requesters and returned on /audit/bot_forensic, so the ID must
// never ship. Type and channel stay for traceability. Outgoing hook IDs are
// not secrets (the token is), so they are kept.
func scrubForensicWebhookIDs(hooks []botIndexedWebhook) []botIndexedWebhook {
	if len(hooks) == 0 {
		return hooks
	}
	out := make([]botIndexedWebhook, len(hooks))
	copy(out, hooks)
	for i := range out {
		if out[i].Type == webhookTypeIncoming {
			out[i].ID = ""
		}
	}
	return out
}

// scrubExportURLFieldsInJSON rewrites integration_endpoint and
// architecture_url string fields inside a request snapshot blob, and the
// link answers of its questionnaire.
func scrubExportURLFieldsInJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw
	}
	changed := false
	for _, key := range []string{"integration_endpoint", "architecture_url"} {
		s, ok := obj[key].(string)
		if !ok || s == "" {
			continue
		}
		scrubbed := inventoryEndpointCell(s)
		if scrubbed != s {
			obj[key] = scrubbed
			changed = true
		}
	}
	if scrubQuestionnaireURLAnswers(obj["questionnaire"]) {
		changed = true
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

// scrubQuestionnaireURLAnswers scrubs, in place, the value of each
// questionnaireURLFields answer in a decoded questionnaire object. It
// reports whether anything changed.
func scrubQuestionnaireURLAnswers(q any) bool {
	qm, ok := q.(map[string]any)
	if !ok {
		return false
	}
	answers, ok := qm["answers"].([]any)
	if !ok {
		return false
	}
	changed := false
	for _, a := range answers {
		am, ok := a.(map[string]any)
		if !ok {
			continue
		}
		field, _ := am["field"].(string)
		value, ok := am["value"].(string)
		if !ok || !slices.Contains(questionnaireURLFields, field) {
			continue
		}
		if scrubbed := inventoryEndpointCell(value); scrubbed != value {
			am["value"] = scrubbed
			changed = true
		}
	}
	return changed
}

// encodeForensicZip writes the dense CSV pack Security opens in a spreadsheet,
// plus forensic.json for tooling.
func encodeForensicZip(fx *forensicExport) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeCSV := func(name string, rows [][]string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		cw := csv.NewWriter(w)
		for _, row := range rows {
			if err := cw.Write(csvRecord(row...)); err != nil {
				return err
			}
		}
		cw.Flush()
		return cw.Error()
	}

	username := forensicUsername(fx)
	requestID := forensicRequestID(fx)
	channelMeta := forensicChannelLookup(fx)
	driftByChannel := map[string]forensicDriftRow{}
	for _, row := range fx.MembershipDrift {
		driftByChannel[row.ChannelID] = row
	}

	summary := fx.DriftSummary
	if summary == nil {
		summary = &forensicDriftSummary{Headline: "no membership drift computed"}
	}
	if err := writeCSV("00-summary.csv", [][]string{
		{
			"bot_id", "bot_username", "bot_status", "rh_managed", "request_id",
			"since", "until", "generated_at", "needs_review", "undeclared",
			"missing_approved", "posts_in_undeclared", "review_reasons", "headline",
			"truncated", "truncated_reason",
		},
		{
			fx.BotID, username, fx.BotStatus, strconv.FormatBool(fx.RHManaged), requestID,
			rfc3339Milli(fx.Since), rfc3339Milli(fx.Until), rfc3339Milli(fx.GeneratedAt),
			strconv.FormatBool(summary.NeedsReview),
			strconv.Itoa(summary.Undeclared), strconv.Itoa(summary.MissingApproved),
			strconv.Itoa(summary.PostsInUndeclared), strings.Join(summary.ReviewReasons, ","),
			summary.Headline, strconv.FormatBool(fx.Truncated), fx.TruncatedReason,
		},
	}); err != nil {
		_ = zw.Close()
		return nil, err
	}

	approvedRows := [][]string{{
		"request_id", "approved_at", "role", "team_id", "team_name", "channel_id", "channel_name",
	}}
	for _, a := range fx.Approved {
		approvedRows = append(approvedRows, []string{
			a.RequestID, rfc3339Milli(a.ApprovedAt), a.Role, a.TeamID, a.TeamName, a.ChannelID, a.ChannelName,
		})
	}
	if err := writeCSV("01-approved.csv", approvedRows); err != nil {
		_ = zw.Close()
		return nil, err
	}

	liveRows := [][]string{{"team_name", "channel_name", "channel_id", "channel_type", "joined_at"}}
	for _, live := range fx.MembershipLive {
		liveRows = append(liveRows, []string{
			live.TeamName, live.ChannelName, live.ChannelID, live.ChannelType, rfc3339Milli(live.JoinedAt),
		})
	}
	if err := writeCSV("02-membership-live.csv", liveRows); err != nil {
		_ = zw.Close()
		return nil, err
	}

	driftRows := [][]string{{
		"channel_name", "team_name", "channel_id", "in_approved", "in_live", "approved_role",
		"status", "likely_cause", "join_at", "minutes_after_approval", "posts_in_window", "evidence_note",
	}}
	for _, d := range fx.MembershipDrift {
		mins := ""
		if d.MinutesAfterApproval != nil {
			mins = strconv.Itoa(*d.MinutesAfterApproval)
		}
		driftRows = append(driftRows, []string{
			d.ChannelName, d.TeamName, d.ChannelID,
			strconv.FormatBool(d.InApproved), strconv.FormatBool(d.InLive), d.ApprovedRole,
			d.Status, d.LikelyCause, rfc3339Milli(d.JoinAt), mins,
			strconv.Itoa(d.PostsInWindow), d.EvidenceNote,
		})
	}
	if err := writeCSV("03-membership-drift.csv", driftRows); err != nil {
		_ = zw.Close()
		return nil, err
	}

	historyRows := [][]string{{
		"request_id", "kind", "requester_id", "status", "time_utc", "event", "outcome",
		"actor_id", "actor_name", "note", "message", "details",
	}}
	if fx.History != nil {
		for _, ev := range fx.History.Events {
			message, details := csvDetail(ev.Detail)
			historyRows = append(historyRows, []string{
				fx.History.RequestID, fx.History.Kind, fx.History.RequesterID, fx.History.Status,
				rfc3339Milli(ev.At), ev.Event, ev.Outcome, ev.ActorID, ev.ActorName, ev.Note, message, details,
			})
		}
	}
	if err := writeCSV("04-history.csv", historyRows); err != nil {
		_ = zw.Close()
		return nil, err
	}

	postRows := [][]string{{
		"time_utc", "team_name", "channel_name", "channel_id", "post_id", "message", "file_ids", "channel_drift_status",
	}}
	for _, post := range fx.Posts {
		meta := channelMeta[post.ChannelID]
		status := ""
		if d, ok := driftByChannel[post.ChannelID]; ok {
			status = d.Status
		} else if meta.why != "" {
			status = driftStatusOK
		}
		postRows = append(postRows, []string{
			rfc3339Milli(post.CreateAt), meta.teamName, meta.displayName, post.ChannelID, post.ID,
			post.Message, strings.Join(post.FileIDs, ","), status,
		})
	}
	if err := writeCSV("05-posts.csv", postRows); err != nil {
		_ = zw.Close()
		return nil, err
	}

	if len(fx.Files) > 0 {
		fileRows := [][]string{{
			"time_utc", "post_id", "file_id", "file_name", "file_size", "mime_type", "missing",
		}}
		for _, file := range fx.Files {
			fileRows = append(fileRows, []string{
				rfc3339Milli(file.CreateAt), file.PostID, file.ID, file.Name,
				strconv.FormatInt(file.Size, 10), file.MimeType, strconv.FormatBool(file.Missing),
			})
		}
		if err := writeCSV("06-files.csv", fileRows); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}

	lim, err := zw.Create("07-limitations.txt")
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	for _, line := range fx.Limitations {
		if _, writeErr := fmt.Fprintf(lim, "- %s\n", line); writeErr != nil {
			_ = zw.Close()
			return nil, writeErr
		}
	}

	jsonW, err := zw.Create("forensic.json")
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := json.NewEncoder(jsonW).Encode(fx); err != nil {
		_ = zw.Close()
		return nil, err
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type forensicChannelMeta struct {
	teamName    string
	displayName string
	name        string
	why         string
}

func forensicChannelLookup(fx *forensicExport) map[string]forensicChannelMeta {
	out := map[string]forensicChannelMeta{}
	teamName := map[string]string{}
	for _, team := range fx.Teams {
		name := team.Name
		if team.DisplayName != "" {
			name = team.DisplayName
		}
		teamName[team.ID] = name
		for _, ch := range team.Channels {
			out[ch.ID] = forensicChannelMeta{
				teamName: name, displayName: channelDisplay(ch), name: ch.Name, why: ch.Why,
			}
		}
	}
	for _, ch := range fx.Scanned {
		if _, ok := out[ch.ID]; ok {
			continue
		}
		out[ch.ID] = forensicChannelMeta{
			teamName: teamName[ch.TeamID], displayName: channelDisplay(ch), name: ch.Name, why: ch.Why,
		}
	}
	return out
}

func channelDisplay(ch forensicChannel) string {
	if ch.DisplayName != "" {
		return ch.DisplayName
	}
	return ch.Name
}

func forensicUsername(fx *forensicExport) string {
	if fx.Bot != nil {
		return fx.Bot.Username
	}
	if fx.Index != nil {
		return fx.Index.Username
	}
	return ""
}

func forensicRequestID(fx *forensicExport) string {
	if fx.Index != nil {
		return fx.Index.RequestID
	}
	if fx.History != nil {
		return fx.History.RequestID
	}
	return ""
}

func forensicApprovedAt(fx *forensicExport) int64 {
	if fx.History != nil {
		for _, ev := range fx.History.Events {
			switch ev.Event {
			case eventApproved, eventApprovedPartial:
				return ev.At
			}
		}
	}
	if fx.Index != nil && fx.Index.CreatedAt > 0 {
		return fx.Index.CreatedAt
	}
	return 0
}

func rfc3339Milli(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func isTeamDefaultChannelName(name string) bool {
	return name == model.DefaultChannelName || name == "off-topic"
}

func isForensicSystemPost(post forensicPost) bool {
	return strings.HasPrefix(post.Type, "system_")
}

// buildBotForensic traces botID between since and until (Unix millis).
func (p *Plugin) buildBotForensic(botID string, since, until, now int64) (*forensicExport, error) {
	if since <= 0 || until <= 0 || since > until {
		return nil, errors.New("a bot forensic export needs a start date before its end date")
	}
	if until-since > forensicMaxWindow.Milliseconds() {
		return nil, errors.Errorf("a bot forensic export covers at most %d days", forensicMaxDays)
	}
	fx := &forensicExport{
		BotID: botID, GeneratedAt: now, Since: since, Until: until,
		Teams: []forensicTeam{}, Scanned: []forensicChannel{}, Posts: []forensicPost{}, Files: []forensicFile{},
		Limitations: forensicLimitations,
	}

	index, err := p.loadBotIndex(botID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to load the bot index")
	}
	fx.Index, fx.RHManaged = index, index != nil
	var req botRequest
	if index != nil && index.RequestID != "" {
		h, histErr := p.loadHistory(index.RequestID)
		if histErr != nil {
			return nil, errors.Wrap(histErr, "failed to load the bot's request history")
		}
		fx.History = h
		if h != nil && len(h.Request) > 0 {
			if err := json.Unmarshal(h.Request, &req); err != nil {
				p.API.LogWarn("failed to read the bot request snapshot for a forensic export", "request_id", index.RequestID, "error", err.Error())
			}
		}
	}

	bot, appErr := p.API.GetBot(botID, true)
	switch {
	case appErr == nil && bot != nil:
		fx.Bot, fx.BotStatus = bot, botStatusActive
		if bot.DeleteAt != 0 {
			fx.BotStatus = botStatusDeactivated
		}
	case isNotFound(appErr):
		if index == nil {
			return nil, errors.New("there is no bot with that ID")
		}
		fx.BotStatus = botStatusDeleted
	default:
		return nil, errors.Wrap(appErr, "failed to load the bot")
	}

	// Channels to scan, in order: where the bot is now, then its home and
	// webhook channels when it has left them.
	scan := map[string]bool{}
	addScan := func(c forensicChannel) {
		if c.ID == "" || scan[c.ID] {
			return
		}
		scan[c.ID] = true
		fx.Scanned = append(fx.Scanned, c)
	}
	teamJoinedAt := map[string]int64{}
	if fx.BotStatus != botStatusDeleted {
		teams, appErr := p.API.GetTeamsForUser(botID)
		if appErr != nil {
			return nil, errors.Wrap(appErr, "failed to load the bot's teams")
		}
		sort.Slice(teams, func(i, j int) bool { return teams[i].Name < teams[j].Name })
		for _, team := range teams {
			if tm, memErr := p.API.GetTeamMember(team.Id, botID); memErr == nil && tm != nil && tm.CreateAt > 0 {
				teamJoinedAt[team.Id] = tm.CreateAt
			}
			channels, appErr := p.API.GetChannelsForTeamForUser(team.Id, botID, true)
			if appErr != nil {
				return nil, errors.Wrap(appErr, "failed to load the bot's channels")
			}
			sort.Slice(channels, func(i, j int) bool { return channels[i].Name < channels[j].Name })
			ft := forensicTeam{ID: team.Id, Name: team.Name, DisplayName: team.DisplayName, Channels: []forensicChannel{}}
			for _, ch := range channels {
				if ch.IsGroupOrDirect() {
					continue
				}
				fc := forensicChannelOf(ch, "member")
				if isTeamDefaultChannelName(ch.Name) && teamJoinedAt[team.Id] > 0 {
					fc.JoinAt = teamJoinedAt[team.Id]
				}
				ft.Channels = append(ft.Channels, fc)
				addScan(fc)
			}
			fx.Teams = append(fx.Teams, ft)
		}
	}
	homeID := req.HomeChannelID
	if index != nil && index.HomeChannelID != "" {
		homeID = index.HomeChannelID
	}
	for _, extra := range []struct{ id, why string }{
		{homeID, "home"}, {req.IncomingWebhookChannelID, "webhook"}, {req.OutgoingWebhookChannelID, "webhook"},
	} {
		if extra.id == "" || scan[extra.id] {
			continue
		}
		ch, appErr := p.API.GetChannel(extra.id)
		if appErr != nil || ch == nil {
			addScan(forensicChannel{ID: extra.id, Why: extra.why, Missing: true})
			continue
		}
		if ch.IsGroupOrDirect() {
			continue
		}
		addScan(forensicChannelOf(ch, extra.why))
	}

	if err := p.scanBotPosts(fx); err != nil {
		return nil, err
	}
	fx.PostCount = len(fx.Posts)
	p.applyForensicJoinHints(fx, teamJoinedAt)
	p.buildForensicDrift(fx, req, homeID)
	return fx, nil
}

func forensicChannelOf(ch *model.Channel, why string) forensicChannel {
	return forensicChannel{
		ID: ch.Id, TeamID: ch.TeamId, Name: ch.Name, DisplayName: ch.DisplayName,
		Type: string(ch.Type), Archived: ch.DeleteAt != 0, Why: why,
	}
}

// applyForensicJoinHints fills JoinAt from system_join_channel posts when
// the membership stamp was missing (ChannelMember has no create_at in the
// API). Only PostTypeJoinChannel counts: system_add_to_* is authored by
// whoever did the adding, so a bot-owned add_to post means the bot added
// someone else and must not become the bot's own join time.
func (p *Plugin) applyForensicJoinHints(fx *forensicExport, teamJoinedAt map[string]int64) {
	earliestJoin := map[string]int64{}
	for _, post := range fx.Posts {
		if post.Type != model.PostTypeJoinChannel {
			continue
		}
		if prev, ok := earliestJoin[post.ChannelID]; !ok || post.CreateAt < prev {
			earliestJoin[post.ChannelID] = post.CreateAt
		}
	}
	for i := range fx.Teams {
		for j := range fx.Teams[i].Channels {
			ch := &fx.Teams[i].Channels[j]
			if ch.JoinAt == 0 {
				if at, ok := earliestJoin[ch.ID]; ok {
					ch.JoinAt = at
				} else if isTeamDefaultChannelName(ch.Name) && teamJoinedAt[ch.TeamID] > 0 {
					ch.JoinAt = teamJoinedAt[ch.TeamID]
				}
			}
		}
	}
	for i := range fx.Scanned {
		if fx.Scanned[i].JoinAt != 0 {
			continue
		}
		if at, ok := earliestJoin[fx.Scanned[i].ID]; ok {
			fx.Scanned[i].JoinAt = at
		}
	}
}

// buildForensicDrift compares RH-approved channels to live membership and
// sets drift_summary (including needs_review).
func (p *Plugin) buildForensicDrift(fx *forensicExport, req botRequest, homeID string) {
	approvedAt := forensicApprovedAt(fx)
	requestID := forensicRequestID(fx)

	type approvedRef struct {
		role string
		id   string
	}
	var refs []approvedRef
	if homeID != "" {
		refs = append(refs, approvedRef{"home", homeID})
	}
	if req.IncomingWebhookChannelID != "" {
		refs = append(refs, approvedRef{"webhook", req.IncomingWebhookChannelID})
	}
	if req.OutgoingWebhookChannelID != "" && req.OutgoingWebhookChannelID != req.IncomingWebhookChannelID {
		refs = append(refs, approvedRef{"webhook", req.OutgoingWebhookChannelID})
	}

	teamByID := map[string]forensicTeam{}
	for _, team := range fx.Teams {
		teamByID[team.ID] = team
	}
	liveByID := map[string]forensicChannel{}
	for _, team := range fx.Teams {
		teamName := team.Name
		if team.DisplayName != "" {
			teamName = team.DisplayName
		}
		for _, ch := range team.Channels {
			liveByID[ch.ID] = ch
			fx.MembershipLive = append(fx.MembershipLive, forensicLiveChannel{
				TeamName: teamName, ChannelName: channelDisplay(ch), ChannelID: ch.ID,
				ChannelType: ch.Type, JoinedAt: ch.JoinAt,
			})
		}
	}

	approvedIDs := map[string]string{} // id -> role
	for _, ref := range refs {
		if _, seen := approvedIDs[ref.id]; seen {
			continue
		}
		approvedIDs[ref.id] = ref.role
		a := forensicApprovedChannel{
			RequestID: requestID, ApprovedAt: approvedAt, Role: ref.role, ChannelID: ref.id,
		}
		if live, ok := liveByID[ref.id]; ok {
			a.TeamID, a.ChannelName = live.TeamID, channelDisplay(live)
			if team, ok := teamByID[live.TeamID]; ok {
				a.TeamName = team.Name
				if team.DisplayName != "" {
					a.TeamName = team.DisplayName
				}
			}
		} else if ch, appErr := p.API.GetChannel(ref.id); appErr == nil && ch != nil {
			a.TeamID, a.ChannelName = ch.TeamId, ch.DisplayName
			if a.ChannelName == "" {
				a.ChannelName = ch.Name
			}
			if team, ok := teamByID[ch.TeamId]; ok {
				a.TeamName = team.Name
				if team.DisplayName != "" {
					a.TeamName = team.DisplayName
				}
			} else if t, tErr := p.API.GetTeam(ch.TeamId); tErr == nil && t != nil {
				a.TeamName = t.DisplayName
				if a.TeamName == "" {
					a.TeamName = t.Name
				}
			}
		}
		fx.Approved = append(fx.Approved, a)
	}

	postsInWindow := map[string]int{}
	postsInUndeclaredContent := 0
	for _, post := range fx.Posts {
		if isForensicSystemPost(post) {
			continue
		}
		postsInWindow[post.ChannelID]++
	}

	seen := map[string]bool{}
	addDrift := func(row forensicDriftRow) {
		if seen[row.ChannelID] {
			return
		}
		seen[row.ChannelID] = true
		fx.MembershipDrift = append(fx.MembershipDrift, row)
	}

	for _, live := range fx.MembershipLive {
		ch := liveByID[live.ChannelID]
		role, inApproved := approvedIDs[live.ChannelID]
		row := forensicDriftRow{
			ChannelName: live.ChannelName, TeamName: live.TeamName, ChannelID: live.ChannelID,
			InApproved: inApproved, InLive: true, ApprovedRole: role,
			JoinAt: ch.JoinAt, PostsInWindow: postsInWindow[live.ChannelID],
		}
		if inApproved {
			row.Status = driftStatusOK
			row.EvidenceNote = role + " channel"
			if approvedAt > 0 && ch.JoinAt > 0 {
				mins := int((ch.JoinAt - approvedAt) / int64(time.Minute/time.Millisecond))
				row.MinutesAfterApproval = &mins
			}
		} else {
			row.Status = driftStatusUndeclared
			row.LikelyCause, row.EvidenceNote = forensicLikelyCause(ch, approvedAt)
			if approvedAt > 0 && ch.JoinAt > 0 {
				mins := int((ch.JoinAt - approvedAt) / int64(time.Minute/time.Millisecond))
				row.MinutesAfterApproval = &mins
			}
			postsInUndeclaredContent += postsInWindow[live.ChannelID]
		}
		addDrift(row)
	}

	for _, a := range fx.Approved {
		if _, ok := liveByID[a.ChannelID]; ok {
			continue
		}
		row := forensicDriftRow{
			ChannelName: a.ChannelName, TeamName: a.TeamName, ChannelID: a.ChannelID,
			InApproved: true, InLive: false, ApprovedRole: a.Role,
			Status: driftStatusMissingApproved, PostsInWindow: postsInWindow[a.ChannelID],
			EvidenceNote: "approved " + a.Role + " channel; bot is not a member now",
		}
		addDrift(row)
	}

	sort.SliceStable(fx.MembershipDrift, func(i, j int) bool {
		if fx.MembershipDrift[i].Status != fx.MembershipDrift[j].Status {
			return fx.MembershipDrift[i].Status < fx.MembershipDrift[j].Status
		}
		return fx.MembershipDrift[i].ChannelName < fx.MembershipDrift[j].ChannelName
	})

	summary := &forensicDriftSummary{PostsInUndeclared: postsInUndeclaredContent}
	for _, row := range fx.MembershipDrift {
		switch row.Status {
		case driftStatusOK:
			summary.OK++
		case driftStatusUndeclared:
			summary.Undeclared++
		case driftStatusMissingApproved:
			summary.MissingApproved++
		}
	}
	var reasons []string
	if summary.Undeclared > 0 {
		reasons = append(reasons, reviewReasonUndeclaredMembership)
	}
	if summary.MissingApproved > 0 {
		reasons = append(reasons, reviewReasonMissingApproved)
	}
	if summary.PostsInUndeclared > 0 {
		reasons = append(reasons, reviewReasonPostsInUndeclared)
	}
	summary.ReviewReasons = reasons
	summary.NeedsReview = len(reasons) > 0
	summary.Headline = forensicDriftHeadline(summary, fx.MembershipDrift)
	fx.DriftSummary = summary
}

func forensicLikelyCause(ch forensicChannel, approvedAt int64) (cause, note string) {
	defaultish := isTeamDefaultChannelName(ch.Name)
	withinGrace := forensicJoinWithinGrace(ch.JoinAt, approvedAt)
	switch {
	case defaultish && (withinGrace || ch.JoinAt == 0 || approvedAt == 0):
		note = "team default; needs RH ticket"
		if withinGrace {
			note = "join within 5m of approval; team default; needs RH ticket"
		}
		return driftCauseTeamDefault, note
	case ch.JoinAt > 0 && approvedAt > 0 && ch.JoinAt-approvedAt > forensicTeamDefaultGrace.Milliseconds():
		return driftCauseJoinedAfterApproval, "joined more than 5m after approval; needs RH ticket"
	case ch.Why == "home" || ch.Why == "webhook":
		return driftCauseWebhookOrHome, "matches home/webhook under another path"
	default:
		return driftCauseUnspecified, "live channel with no RH ticket"
	}
}

// forensicJoinWithinGrace is true when join and approval are within the
// team-default grace window on either side (team join can precede the
// approved event by a few ms).
func forensicJoinWithinGrace(joinAt, approvedAt int64) bool {
	if approvedAt <= 0 || joinAt <= 0 {
		return false
	}
	diff := joinAt - approvedAt
	if diff < 0 {
		diff = -diff
	}
	return diff <= forensicTeamDefaultGrace.Milliseconds()
}

func forensicDriftHeadline(summary *forensicDriftSummary, rows []forensicDriftRow) string {
	if !summary.NeedsReview {
		return "live membership matches the RH approved set"
	}
	var parts []string
	if summary.Undeclared > 0 {
		defaults := 0
		for _, row := range rows {
			if row.Status == driftStatusUndeclared && row.LikelyCause == driftCauseTeamDefault {
				defaults++
			}
		}
		part := fmt.Sprintf("%d undeclared channel", summary.Undeclared)
		if summary.Undeclared != 1 {
			part += "s"
		}
		if defaults > 0 {
			part += " (likely team defaults within 5m of approval)"
		}
		parts = append(parts, part)
	}
	if summary.MissingApproved > 0 {
		part := fmt.Sprintf("%d missing approved channel", summary.MissingApproved)
		if summary.MissingApproved != 1 {
			part += "s"
		}
		parts = append(parts, part)
	}
	if summary.PostsInUndeclared > 0 {
		parts = append(parts, fmt.Sprintf("%d post(s) in undeclared channels in-window", summary.PostsInUndeclared))
	} else if summary.Undeclared > 0 {
		parts = append(parts, "no posts in those channels in-window")
	}
	return strings.Join(parts, "; ") + "."
}

// scanBotPosts reads fx's channels newest first, keeping the bot's posts
// in the date range, until the caps are hit. Posts and files come out
// oldest first.
func (p *Plugin) scanBotPosts(fx *forensicExport) error {
	seen := map[string]bool{}
	size, scanned := 0, 0
	stop := func(reason string) {
		fx.Truncated, fx.TruncatedReason = true, reason
	}
scan:
	for _, c := range fx.Scanned {
		if c.Missing {
			continue
		}
		for page := 0; ; page++ {
			list, appErr := p.API.GetPostsForChannel(c.ID, page, forensicPageSize)
			if appErr != nil {
				return errors.Wrap(appErr, "failed to read posts in a channel the bot is in")
			}
			if list == nil || len(list.Order) == 0 {
				break
			}
			older := false
			for _, id := range list.Order {
				post := list.Posts[id]
				if post == nil {
					continue
				}
				if scanned++; scanned > forensicMaxScanned {
					stop("scanned " + strconv.Itoa(forensicMaxScanned) + " posts without reaching the start date")
					break scan
				}
				if post.CreateAt < fx.Since {
					older = true
					break
				}
				if post.CreateAt > fx.Until || post.UserId != fx.BotID || seen[post.Id] {
					continue
				}
				seen[post.Id] = true
				// Clone + StripActionIntegrations drops button callback
				// URLs and context so they never reach JSON / zip /
				// live preview (same scrub Mattermost uses in Post.ToJSON).
				safe := post.Clone()
				safe.StripActionIntegrations()
				fp := forensicPost{
					ID: safe.Id, ChannelID: safe.ChannelId, RootID: safe.RootId, CreateAt: safe.CreateAt, UpdateAt: safe.UpdateAt,
					EditAt: safe.EditAt, Type: safe.Type, Message: safe.Message, Props: safe.GetProps(), FileIDs: safe.FileIds,
				}
				if len(fp.Props) == 0 {
					fp.Props = nil
				}
				raw, err := json.Marshal(fp)
				if err != nil {
					return errors.Wrap(err, "failed to marshal a post")
				}
				if size+len(raw) > forensicMaxBytes {
					stop("reached " + strconv.Itoa(forensicMaxBytes>>20) + " MB")
					break scan
				}
				size += len(raw)
				fx.Posts = append(fx.Posts, fp)
				if len(fx.Posts) >= forensicMaxPosts {
					stop("reached " + strconv.Itoa(forensicMaxPosts) + " posts")
					break scan
				}
			}
			if older || len(list.Order) < forensicPageSize {
				break
			}
		}
	}
	sort.SliceStable(fx.Posts, func(i, j int) bool { return fx.Posts[i].CreateAt < fx.Posts[j].CreateAt })
	for _, post := range fx.Posts {
		for _, fileID := range post.FileIDs {
			file := forensicFile{ID: fileID, PostID: post.ID}
			if info, appErr := p.API.GetFileInfo(fileID); appErr == nil && info != nil {
				file.Name, file.Extension, file.Size, file.MimeType, file.CreateAt = info.Name, info.Extension, info.Size, info.MimeType, info.CreateAt
			} else {
				file.Missing = true
			}
			fx.Files = append(fx.Files, file)
		}
	}
	return nil
}

// resolveExportBot turns the --bot flag or form field into a bot's user
// ID: "" stays "", and anything else must name a bot.
func (p *Plugin) resolveExportBot(name string) (string, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	if name == "" {
		return "", nil
	}
	user, appErr := p.API.GetUserByUsername(name)
	if appErr != nil || user == nil {
		return "", errors.Errorf("could not find a bot named @%s", name)
	}
	if !user.IsBot {
		return "", errors.Errorf("@%s is not a bot", name)
	}
	return user.Id, nil
}
