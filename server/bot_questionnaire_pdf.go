package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/form"
	pdfmodel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pkg/errors"
	"golang.org/x/text/unicode/norm"
)

const (
	kvQuestionnaireStagePrefix = "bot_questionnaire_stage_"
	// kvQuestionnaireUnpostedPrefix keeps, by request ID, a requester's PDF
	// that couldn't be posted in any approval thread.
	kvQuestionnaireUnpostedPrefix = "bot_questionnaire_unposted_"
	// questionnaireStageTTL is how long an attached questionnaire waits for
	// its request to be submitted.
	questionnaireStageTTL = 24 * 60 * 60

	// questionnaireAttachWait is how long after a submit a final approval
	// waits for the questionnaire to reach the approval thread: well past
	// the submit's own attach, which is done within seconds.
	questionnaireAttachWait = 2 * time.Minute

	// questionnairePDFTimeout bounds reading or filling one PDF.
	questionnairePDFTimeout = 10 * time.Second

	questionnaireUnreadableMsg = "Could not read this PDF. Save the questionnaire from a PDF reader (not printed or scanned) and attach it again."
	questionnaireNoFieldsMsg   = "This PDF has no fillable fields. Was it printed, scanned or flattened? Fill in the questionnaire downloaded from the bot form and attach that file."
	questionnaireWrongFormMsg  = "This PDF isn't the bot questionnaire. Download it from the bot form, fill it in and attach that file."
	questionnaireStaleMsg      = "The attached questionnaire expired or wasn't found. Attach it again."
	questionnairePasswordMsg   = "This PDF needs a password to open, so its answers can't be read. Save a copy without the password and attach that." //nolint:gosec // G101: a user message, not a credential
	questionnaireXFAMsg        = "This PDF is an XFA form (made in Adobe LiveCycle Designer), which can't be read. Fill in the questionnaire downloaded from the bot form and attach that file."

	templateUnreadableMsg = "Could not read this PDF. Open it in Acrobat, save it again and upload the saved copy."
	templateNoFieldsMsg   = "This PDF has no fillable fields. Add form fields in Acrobat (Prepare Form) and upload it again."
	templatePasswordMsg   = "This PDF needs a password to open. Remove the password in Acrobat (File > Properties > Security) and upload it again." //nolint:gosec // G101: a user message, not a credential
	// %s names what was found, e.g. "scripts and attached files".
	questionnaireActiveMsg = "This PDF contains %s, which aren't allowed because approvers open it. Fill in the questionnaire downloaded from the bot form without adding anything else, and attach it again."
	templateActiveMsg      = "This PDF contains %s, which aren't allowed because every requester opens it. Remove them (in Acrobat, also any field format or validation scripts) and upload it again."
	pdfBusyMsg             = "The server is too busy reading other PDFs right now. Try again in a few minutes."
	templateXFAMsg         = "This PDF is an XFA form (made in Adobe LiveCycle Designer), which can't be read. Rebuild it as a standard form in Acrobat (Prepare Form) and upload it again."
)

// pdfConf is the pdfcpu configuration for every call: the built-in one,
// which never reads or creates pdfcpu's config directory on the server.
//
// Its limits are far below pdfcpu's defaults (hundreds of MB), which a 2 MB
// upload of compressed streams could otherwise expand to: a questionnaire
// is a few pages of text and form fields.
func pdfConf() *pdfmodel.Configuration {
	conf := pdfmodel.NewStatelessConfiguration()
	conf.ValidationMode = pdfmodel.ValidationRelaxed
	conf.Limits.MaxInputBytes = maxQuestionnaireBytes
	conf.Limits.MaxObjectBytes = 8 << 20
	conf.Limits.MaxStreamBytes = 8 << 20
	conf.Limits.MaxDecodeBytes = 16 << 20
	conf.Limits.MaxImagePixels = 25_000_000
	conf.Limits.MaxImageBytes = 32 << 20
	conf.Limits.MaxObjectCount = 100_000
	conf.Limits.MaxObjectStreamCount = 1_000
	conf.Limits.MaxObjectStreamFirst = 1 << 20
	conf.Limits.MaxXRefEntries = 100_000
	conf.Limits.MaxRecursionDepth = 32
	return conf
}

// PDF reads queue for a few slots on each node. A normal read takes
// milliseconds, so the queue is almost always empty; it exists so a burst
// of uploads, or hostile PDFs, can't use more CPU and memory than
// pdfSlots reads at once.
//
//   - pdfSlots bounds the reads running at once. A read that times out
//     keeps its slot until pdfcpu actually returns, since pdfcpu doesn't
//     stop on its context.
//   - pdfQueue holds a ticket for every read running or waiting, so the
//     queue is bounded too: each waiting upload holds its PDF in memory.
//   - pdfQueueWait is how long a read waits in line for a slot.
//
// A read is refused (errPDFBusy) only when the queue is full or the wait
// runs out, which needs every slot stuck on a slow PDF.
var (
	pdfSlots     = make(chan struct{}, max(3, runtime.NumCPU()))
	pdfQueue     = make(chan struct{}, cap(pdfSlots)+maxPDFQueued)
	pdfQueueWait = 60 * time.Second
)

// maxPDFQueued bounds the reads waiting for a slot on one node.
const maxPDFQueued = 100

// errPDFBusy is returned when a PDF read couldn't get a slot.
var errPDFBusy = errors.New("pdf: too many PDFs being read; try again")

// withPDFTimeout queues for one of pdfSlots, then runs fn with a deadline,
// turning a pdfcpu panic on a malformed file into an error. The deadline
// bounds how long the caller waits for fn, not the read itself.
func withPDFTimeout[T any](fn func(ctx context.Context) (T, error)) (T, error) {
	var zero T
	select {
	case pdfQueue <- struct{}{}:
	default:
		return zero, errPDFBusy
	}
	select {
	case pdfSlots <- struct{}{}:
	case <-time.After(pdfQueueWait):
		<-pdfQueue
		return zero, errPDFBusy
	}
	ctx, cancel := context.WithTimeout(context.Background(), questionnairePDFTimeout)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		var r result
		// The slot and queue place are given back before the result is
		// sent, so a caller that has its result holds neither.
		defer func() {
			if rec := recover(); rec != nil {
				r = result{err: errors.Errorf("pdf: panic: %v", rec)}
			}
			<-pdfSlots
			<-pdfQueue
			done <- r
		}()
		r.v, r.err = fn(ctx)
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		return zero, errors.Wrap(ctx.Err(), "pdf")
	}
}

// questionnaireError is a problem with an upload the person can fix.
// Missing lists unanswered questions, when that is the problem.
type questionnaireError struct {
	msg     string
	Missing []string
}

func (e *questionnaireError) Error() string { return e.msg }

// checkPDFBytes refuses an empty, oversized or non-PDF upload. what names
// the file in the message.
func checkPDFBytes(pdf []byte, what string) error {
	if len(pdf) == 0 {
		return &questionnaireError{msg: fmt.Sprintf("The %s file is empty.", what)}
	}
	if len(pdf) > maxQuestionnaireBytes {
		return &questionnaireError{msg: fmt.Sprintf("The %s must be %d MB or smaller.", what, maxQuestionnaireBytes>>20)}
	}
	if !bytes.HasPrefix(bytes.TrimLeft(pdf[:min(len(pdf), 1024)], "\x00\t\n\r\f "), []byte("%PDF-")) {
		return &questionnaireError{msg: fmt.Sprintf("The %s must be a PDF file.", what)}
	}
	return nil
}

// pdfReadError turns a pdfcpu failure reading pdf into a message the
// person can act on: an admin uploading a template, or a requester
// attaching a questionnaire.
func pdfReadError(pdf []byte, err error, template bool) error {
	pick := func(forTemplate, forRequester string) error {
		if template {
			return &questionnaireError{msg: forTemplate}
		}
		return &questionnaireError{msg: forRequester}
	}
	msg := err.Error()
	var active *activeContentError
	switch {
	case errors.Is(err, errPDFBusy):
		return &questionnaireError{msg: pdfBusyMsg}
	case errors.Is(err, errXFAForm):
		return pick(templateXFAMsg, questionnaireXFAMsg)
	case errors.As(err, &active):
		what := strings.Join(active.kinds, " and ")
		return pick(
			fmt.Sprintf(templateActiveMsg, what),
			fmt.Sprintf(questionnaireActiveMsg, what))
	// pdfcpu has no sentinels for these, only text.
	case strings.Contains(msg, "password"):
		return pick(templatePasswordMsg, questionnairePasswordMsg)
	case errors.Is(err, api.ErrNoFormFieldsAffected) || strings.Contains(msg, "no form available"):
		if isXFAForm(pdf) {
			return pick(templateXFAMsg, questionnaireXFAMsg)
		}
		return pick(templateNoFieldsMsg, questionnaireNoFieldsMsg)
	default:
		return pick(templateUnreadableMsg, questionnaireUnreadableMsg)
	}
}

// pdfBodyError is the message for an upload whose body couldn't be read:
// too large when it went over the limit, otherwise a failed read worth
// retrying. what names the file.
func pdfBodyError(what string, err error) string {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return fmt.Sprintf("The %s must be %d MB or smaller.", what, maxQuestionnaireBytes>>20)
	}
	return fmt.Sprintf("Could not read the uploaded %s; try again.", what)
}

// errXFAForm is returned for a PDF that carries an XFA form, even next to
// an AcroForm: a viewer that shows the XFA form may show fields and answers
// the plugin doesn't read.
var errXFAForm = errors.New("pdf: XFA form")

// isXFAForm reports whether pdf's form is XFA (Adobe LiveCycle Designer),
// which carries its fields in XML that pdfcpu doesn't read.
func isXFAForm(pdf []byte) bool {
	xfa, _ := withPDFTimeout(func(ctx context.Context) (bool, error) {
		pctx, err := api.ReadContext(ctx, bytes.NewReader(pdf), pdfConf())
		if err != nil {
			return false, err
		}
		return hasXFA(pctx.XRefTable)
	})
	return xfa
}

// hasXFA reports whether the document's AcroForm has an XFA entry.
func hasXFA(x *pdfmodel.XRefTable) (bool, error) {
	root, err := x.Catalog()
	if err != nil {
		return false, err
	}
	af, err := x.DereferenceDict(root["AcroForm"])
	if err != nil || af == nil {
		return false, err
	}
	_, ok := af["XFA"]
	return ok, nil
}

// parseQuestionnaire reads a requester's completed questionnaire, filled
// from tmpl. Every problem the requester can fix is a *questionnaireError.
func parseQuestionnaire(pdf []byte, tmpl *questionnaireTemplate) (*questionnaireAnswers, error) {
	if err := checkPDFBytes(pdf, "questionnaire"); err != nil {
		return nil, err
	}
	f, err := readPDFForm(pdf)
	if err != nil {
		return nil, pdfReadError(pdf, err, false)
	}
	if len(f.Fields) == 0 {
		return nil, &questionnaireError{msg: questionnaireNoFieldsMsg}
	}
	if f.fingerprint() != tmpl.Fingerprint {
		// Some of the template's questions present: an older copy.
		for _, q := range tmpl.questions() {
			if _, ok := f.Values[q.Name]; ok {
				return nil, &questionnaireError{msg: questionnaireChangedMsg}
			}
		}
		return nil, &questionnaireError{msg: questionnaireWrongFormMsg}
	}

	q := &questionnaireAnswers{
		Template: tmpl.Name, TemplateSHA256: tmpl.SHA256, Fingerprint: tmpl.Fingerprint,
		PDFSHA256: sha256Hex(pdf), Answers: []questionnaireAnswer{},
	}
	total := 0
	for _, fld := range tmpl.questions() {
		v := cleanAnswer(f.Values[fld.Name])
		if utf8.RuneCountInString(v) > maxQuestionnaireAnswerLen {
			return nil, &questionnaireError{msg: fmt.Sprintf("The answer to %q is too long. Keep each answer to %d characters or fewer.", clip(fld.Label, questionnaireCardLabelLen), maxQuestionnaireAnswerLen)}
		}
		total += len(v)
		q.Answers = append(q.Answers, questionnaireAnswer{Field: fld.Name, Label: fld.Label, Value: v, Required: fld.Required})
	}
	if total > maxQuestionnaireTotalBytes {
		return nil, &questionnaireError{msg: fmt.Sprintf("The questionnaire's answers are too long together (over %d KB). Shorten the longest ones.", maxQuestionnaireTotalBytes>>10)}
	}
	q.BotUsername = strings.ToLower(strings.TrimPrefix(cleanAnswer(f.Values[qfBotUsername]), "@"))
	if missing := q.missing(); len(missing) > 0 {
		return nil, &questionnaireError{msg: "Answer these and attach the questionnaire again: " + strings.Join(missing, "; "), Missing: missing}
	}
	if err := q.checkURLAnswers(); err != nil {
		return nil, &questionnaireError{msg: err.Error() + ". Fix it and attach the questionnaire again."}
	}
	return q, nil
}

// cleanAnswer trims an answer, normalizes line ends and drops control
// characters other than newlines and tabs.
func cleanAnswer(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// fillQuestionnaire prefills tmpl with values, by field name. Fields the
// template doesn't have are ignored. A reserved field that gets a value is
// locked in the PDF.
func fillQuestionnaire(tmpl *questionnaireTemplate, values map[string]string) ([]byte, error) {
	fg, err := withPDFTimeout(func(ctx context.Context) (*form.FormGroup, error) {
		return readPDFFormGroup(ctx, tmpl.PDF)
	})
	if err != nil {
		return nil, errors.Wrap(err, "failed to read the questionnaire template")
	}
	f := &fg.Forms[0]
	safe := make(map[string]string, len(values))
	for k, v := range values {
		safe[k] = pdfFieldText(v)
	}
	values = safe
	lock := func(name string) bool {
		return values[name] != "" && slices.Contains(questionnairePrefillFields, name)
	}
	for _, tf := range f.TextFields {
		if v := values[tf.Name]; v != "" {
			tf.Value, tf.Locked = v, lock(tf.Name)
		}
	}
	for _, df := range f.DateFields {
		if v := values[df.Name]; v != "" {
			df.Value, df.Locked = v, lock(df.Name)
		}
	}
	for _, cb := range f.ComboBoxes {
		if v := values[cb.Name]; v != "" && (cb.Editable || slices.Contains(cb.Options, v)) {
			cb.Value, cb.Locked = v, lock(cb.Name)
		}
	}
	data, err := json.Marshal(fg)
	if err != nil {
		return nil, errors.Wrap(err, "failed to encode the questionnaire values")
	}
	return withPDFTimeout(func(ctx context.Context) ([]byte, error) {
		var out bytes.Buffer
		if err := api.FillForm(ctx, bytes.NewReader(tmpl.PDF), bytes.NewReader(data), &out, pdfConf()); err != nil {
			// A template with none of the prefilled fields has nothing to
			// fill: it is served as it is.
			if errors.Is(err, api.ErrNoFormFieldsAffected) {
				return bytes.Clone(tmpl.PDF), nil
			}
			return nil, err
		}
		return out.Bytes(), nil
	})
}

// pdfFieldTypography maps common punctuation outside Latin-1 to ASCII.
var pdfFieldTypography = strings.NewReplacer(
	"\u2018", "'", "\u2019", "'", "\u201a", "'", "\u201b", "'",
	"\u201c", `"`, "\u201d", `"`, "\u201e", `"`, "\u201f", `"`,
	"\u2013", "-", "\u2014", "-", "\u2212", "-",
	"\u2026", "...", "\u2022", "*", "\u00a0", " ",
)

// pdfFieldText folds a prefill value into Latin-1, the most a form's own
// font can draw. pdfcpu draws anything beyond Latin-1 with a Unicode font
// it must load from disk, which the plugin doesn't ship, so a single curly
// quote, dash or emoji in a name or purpose would fail the whole download.
// Typographic punctuation becomes its ASCII look-alike, accented letters
// lose their accents, and anything left becomes "?".
func pdfFieldText(s string) string {
	s = pdfFieldTypography.Replace(s)
	if !slices.ContainsFunc([]rune(s), func(r rune) bool { return r > unicode.MaxLatin1 }) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r <= unicode.MaxLatin1 {
			b.WriteRune(r)
			continue
		}
		// Decomposing splits a letter from its accents: keep the base letter
		// when it is Latin-1.
		if d := []rune(norm.NFD.String(string(r))); d[0] <= unicode.MaxLatin1 && d[0] != r {
			b.WriteRune(d[0])
			continue
		}
		b.WriteByte('?')
	}
	return b.String()
}

// questionnaireDownloadName is the downloaded file's name.
func questionnaireDownloadName(username string) string {
	if username == "" {
		return "bot-questionnaire.pdf"
	}
	return "bot-questionnaire-" + username + ".pdf"
}

// handleBotQuestionnairePDF serves the questionnaire prefilled from the
// bot form: the form's values from the query, and the requester, team and
// date from the server.
func (p *Plugin) handleBotQuestionnairePDF(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var values map[string]string
	var err error
	if renewBotID := r.URL.Query().Get("renew_bot_id"); renewBotID != "" {
		// A renewal is prefilled from the bot itself, and taken even while
		// new bot requests are off.
		user, appErr := p.API.GetUser(userID)
		if appErr != nil || user == nil {
			http.Error(w, "could not load your account", http.StatusInternalServerError)
			return
		}
		values, err = p.renewalPrefill(user, renewBotID)
	} else {
		if !p.getConfiguration().RequestEnabled(requestTypeBot) {
			http.Error(w, botRequestsDisabledMsg, http.StatusForbidden)
			return
		}
		values, err = p.questionnairePrefill(userID, r.URL.Query())
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		p.API.LogError("failed to load the bot questionnaire template", "user_id", userID, "error", err.Error())
		http.Error(w, "could not prepare the questionnaire", http.StatusInternalServerError)
		return
	}
	pdf, err := fillQuestionnaire(tmpl, values)
	if err != nil {
		p.API.LogError("failed to prefill the bot questionnaire", "user_id", userID, "error", err.Error())
		http.Error(w, "could not prepare the questionnaire", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+questionnaireDownloadName(values[qfBotUsername])+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write(pdf); err != nil {
		p.API.LogWarn("failed to write the bot questionnaire", "user_id", userID, "error", err.Error())
	}
}

// questionnairePrefill validates the bot form's values from query and adds
// what the server knows. Blank values are allowed: the form may be partly
// filled in.
func (p *Plugin) questionnairePrefill(userID string, query map[string][]string) (map[string]string, error) {
	get := func(k string) string {
		if v := query[k]; len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	username := strings.ToLower(strings.TrimPrefix(get("username"), "@"))
	if username != "" && (len(username) > maxBotUsernameLen || !model.IsValidUsername(username)) {
		return nil, errors.New("Bot username must be lowercase letters, numbers, and . - _ (3-22 characters).")
	}
	displayName, purpose := get("display_name"), get("purpose")
	if err := checkTextLen("Display name", displayName, maxDisplayNameLen); err != nil {
		return nil, err
	}
	if err := checkTextLen("Purpose", purpose, maxBotPurposeLen); err != nil {
		return nil, err
	}
	values := map[string]string{
		qfBotUsername:     username,
		qfBotDisplayName:  displayName,
		qfPurpose:         purpose,
		qfMattermostRole:  mmPrivilegeLabel(mmPrivilegeMemberUserOnly),
		qfDateSubmitted:   time.Now().UTC().Format("2006-01-02"),
		qfIntegrationType: questionnaireIntegrationType(get("token") == "true", get("incoming") == "true", get("outgoing") == "true"),
	}
	if user, appErr := p.API.GetUser(userID); appErr == nil && user != nil {
		values[qfRequester] = questionnaireUserLabel(user)
		values[qfOwner] = questionnaireUserLabel(user)
	}
	// The team, channel and backup owner are filled in only when the
	// requester could pick them on the form: a link can't show the names
	// of teams, channels or people the requester can't see.
	teamID := get("team_id")
	if model.IsValidId(teamID) {
		if member, appErr := p.API.GetTeamMember(teamID, userID); appErr == nil && member != nil && member.DeleteAt == 0 {
			values[qfHomeTeam] = p.teamDisplayName(teamID)
		} else {
			teamID = ""
		}
	}
	if channelID := get("channel_id"); teamID != "" && model.IsValidId(channelID) {
		ch, appErr := p.API.GetChannel(channelID)
		if appErr == nil && ch != nil && ch.TeamId == teamID && ch.DeleteAt == 0 {
			if member, appErr := p.API.GetChannelMember(channelID, userID); appErr == nil && member != nil {
				values[qfHomeChannel] = fmt.Sprintf("%s (~%s)", ch.DisplayName, ch.Name)
			}
		}
	}
	// The backup owner needs the home team too: the form offers only its
	// members, and a link must not confirm that any other username exists.
	if name := strings.TrimPrefix(get("backup_owner"), "@"); name != "" && teamID != "" {
		if backup, appErr := p.API.GetUserByUsername(name); appErr == nil && backup != nil && backup.DeleteAt == 0 && !backup.IsBot && p.isActiveTeamMember(teamID, backup.Id) {
			// Name only by username unless the server shows full names.
			values[qfBackupOwner] = "@" + backup.Username
			if cfg := p.API.GetConfig(); cfg != nil && cfg.PrivacySettings.ShowFullName != nil && *cfg.PrivacySettings.ShowFullName {
				values[qfBackupOwner] = questionnaireUserLabel(backup)
			}
		}
	}
	return values, nil
}

// questionnaireUserLabel is how the questionnaire names a person:
// "Full Name (@username)", or "@username".
func questionnaireUserLabel(u *model.User) string {
	if full := strings.TrimSpace(u.GetFullName()); full != "" {
		return full + " (@" + u.Username + ")"
	}
	return "@" + u.Username
}

// questionnaireIntegrationType says what the request asks for: the bot
// account and any token and webhooks.
func questionnaireIntegrationType(token, incoming, outgoing bool) string {
	parts := []string{"Bot account"}
	if token {
		parts = append(parts, "access token")
	}
	if incoming {
		parts = append(parts, "incoming webhook")
	}
	if outgoing {
		parts = append(parts, "outgoing webhook")
	}
	return strings.Join(parts, ", ")
}

// slashQuestionnaireText is the reply to a bot slash command while the
// questionnaire is required: the command can't attach a file.
func (p *Plugin) slashQuestionnaireText() string {
	msg := "Bot requests need the completed bot questionnaire, which the slash command can't attach. Open **Request a Bot** from the channel header menu instead: it prefills the questionnaire and takes the completed PDF."
	if site := strings.TrimRight(p.siteURL(), "/"); site != "" {
		msg += fmt.Sprintf(" You can also [download a blank questionnaire](%s/plugins/%s%s) to start on.", site, manifest.Id, routeBotQuestionnairePDF)
	}
	return msg
}

// questionnaireStage is an uploaded questionnaire waiting for its request.
// Each user has at most one, under kvQuestionnaireStagePrefix+UserID: a new
// upload replaces it, so nobody can pile up staged PDFs. ID is what the
// bot form submits, so a replaced upload reads as expired.
type questionnaireStage struct {
	ID      string                `json:"id"`
	UserID  string                `json:"user_id"`
	Answers *questionnaireAnswers `json:"answers"`
	PDF     []byte                `json:"pdf"`

	// raw is the stored value, to delete only this upload.
	raw []byte
}

// handleBotQuestionnaireUpload reads a completed questionnaire and stages
// it for the requester's next bot request. The answers are checked now, so
// the form shows any problem before submit.
func (p *Plugin) handleBotQuestionnaireUpload(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// A bot owner renewing a questionnaire may upload while new bot
	// requests are off.
	if !p.getConfiguration().RequestEnabled(requestTypeBot) && !p.userHasRenewal(userID) {
		writeJSON(w, map[string]string{"error": botRequestsDisabledMsg})
		return
	}
	pdf, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, map[string]string{"error": pdfBodyError("questionnaire", err)})
		return
	}
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		p.API.LogError("failed to load the bot questionnaire template", "user_id", userID, "error", err.Error())
		writeJSON(w, map[string]string{"error": "Could not read the questionnaire; try again."})
		return
	}
	answers, err := parseQuestionnaire(pdf, tmpl)
	if err != nil {
		var qe *questionnaireError
		if errors.As(err, &qe) {
			writeJSON(w, map[string]any{"error": qe.msg, "missing": qe.Missing})
			return
		}
		p.API.LogError("failed to read a bot questionnaire", "user_id", userID, "error", err.Error())
		writeJSON(w, map[string]string{"error": questionnaireUnreadableMsg})
		return
	}
	// The request records the template's hash, so the template must be
	// kept before the questionnaire is accepted.
	if err = p.archiveTemplateVersion(tmpl); err != nil {
		p.API.LogError("failed to archive the bot questionnaire template", "user_id", userID, "sha256", tmpl.SHA256, "error", err.Error())
		writeJSON(w, map[string]string{"error": "Could not save the questionnaire; try again."})
		return
	}
	id, err := p.stageQuestionnaire(userID, answers, pdf)
	if err != nil {
		p.API.LogError("failed to stage a bot questionnaire", "user_id", userID, "error", err.Error())
		writeJSON(w, map[string]string{"error": "Could not save the questionnaire; try again."})
		return
	}
	answered, total := answers.answered()
	writeJSON(w, map[string]any{"id": id, "answered": answered, "total": total, "bot_username": answers.BotUsername})
}

func (p *Plugin) stageQuestionnaire(userID string, answers *questionnaireAnswers, pdf []byte) (string, error) {
	id := model.NewId()
	data, err := json.Marshal(questionnaireStage{ID: id, UserID: userID, Answers: answers, PDF: pdf})
	if err != nil {
		return "", errors.Wrap(err, "failed to encode the questionnaire")
	}
	if _, appErr := p.API.KVSetWithOptions(kvQuestionnaireStagePrefix+userID, data, model.PluginKVSetOptions{ExpireInSeconds: questionnaireStageTTL}); appErr != nil {
		return "", errors.Wrap(appErr, "failed to store the questionnaire")
	}
	return id, nil
}

// loadQuestionnaireStage returns userID's staged questionnaire id. Someone
// else's, an expired one, a replaced one and a missing one all read as not
// found.
func (p *Plugin) loadQuestionnaireStage(userID, id string) (*questionnaireStage, error) {
	if !model.IsValidId(id) {
		return nil, errors.New(questionnaireStaleMsg)
	}
	data, appErr := p.API.KVGet(kvQuestionnaireStagePrefix + userID)
	if appErr != nil {
		p.API.LogError("failed to load a staged questionnaire", "user_id", userID, "error", appErr.Error())
		return nil, errors.New("Could not load the attached questionnaire; try again.")
	}
	if data == nil {
		return nil, errors.New(questionnaireStaleMsg)
	}
	var st questionnaireStage
	if err := json.Unmarshal(data, &st); err != nil || st.Answers == nil || st.UserID != userID || st.ID != id {
		return nil, errors.New(questionnaireStaleMsg)
	}
	st.raw = data
	return &st, nil
}

// claimQuestionnaireStage takes st for one request by deleting it, unless
// the user has staged another since or another request took it first.
func (p *Plugin) claimQuestionnaireStage(st *questionnaireStage) error {
	claimed, appErr := p.API.KVCompareAndDelete(kvQuestionnaireStagePrefix+st.UserID, st.raw)
	if appErr != nil {
		p.API.LogError("failed to claim a staged questionnaire", "user_id", st.UserID, "error", appErr.Error())
		return errors.New("Could not save the attached questionnaire; try again.")
	}
	if !claimed {
		return errors.New(questionnaireStaleMsg)
	}
	return nil
}

// releaseQuestionnaireStage puts back a claimed st whose request couldn't
// be sent, unless the user has staged another since.
func (p *Plugin) releaseQuestionnaireStage(st *questionnaireStage) {
	if _, appErr := p.API.KVSetWithOptions(kvQuestionnaireStagePrefix+st.UserID, st.raw, model.PluginKVSetOptions{
		Atomic: true, OldValue: nil, ExpireInSeconds: questionnaireStageTTL,
	}); appErr != nil {
		p.API.LogWarn("failed to put back a staged questionnaire", "user_id", st.UserID, "error", appErr.Error())
	}
}

// questionnaireForSubmit returns the questionnaire a bot request carries,
// or nil when it carries none and none is required.
func (p *Plugin) questionnaireForSubmit(requesterID, id, username string) (*questionnaireStage, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		if p.getConfiguration().QuestionnaireRequired() {
			return nil, errors.New(botQuestionnaireRequiredMsg)
		}
		return nil, nil
	}
	st, err := p.loadQuestionnaireStage(requesterID, id)
	if err != nil {
		return nil, err
	}
	// The template may have changed since the upload was checked: a held
	// questionnaire must still answer the active one's questions.
	tmpl, err := p.activeQuestionnaireTemplate()
	if err != nil {
		p.API.LogError("failed to load the bot questionnaire template", "user_id", requesterID, "error", err.Error())
		return nil, errors.New("Could not check the attached questionnaire; try again.")
	}
	if st.Answers.Fingerprint != tmpl.Fingerprint {
		return nil, errors.New(questionnaireChangedMsg)
	}
	if st.Answers.BotUsername != "" && st.Answers.BotUsername != username {
		return nil, errors.Errorf("The attached questionnaire is for @%s, but this request is for @%s. Download the questionnaire again so it matches.", st.Answers.BotUsername, username)
	}
	// Same questions, so the answers are to the active version: record it,
	// or a bot approved now would be due to renew at once. The template
	// it names must be one that can be fetched again by its hash.
	if st.Answers.TemplateSHA256 != tmpl.SHA256 {
		if err := p.archiveTemplateVersion(tmpl); err != nil {
			p.API.LogError("failed to archive the bot questionnaire template", "user_id", requesterID, "sha256", tmpl.SHA256, "error", err.Error())
			return nil, errors.New("Could not check the attached questionnaire; try again.")
		}
		st.Answers.Template, st.Answers.TemplateSHA256 = tmpl.Name, tmpl.SHA256
	}
	return st, nil
}

// attachQuestionnaire posts the full answers, with the PDF, as a reply to
// each of the request's approval cards. It returns the file and post of the
// first reply that carries the PDF, or, when none does, the first reply.
// Failures are logged: the answers are already on the request.
//
// submitBotRequest keeps a copy of the PDF under
// kvQuestionnaireUnpostedPrefix+request ID before the cards go out. The
// submit removes it once the PDF is in a thread and the file ID is stored
// on the request; otherwise it stays for good, so the requester's file is
// never lost.
func (p *Plugin) attachQuestionnaire(req *botRequest, pdf []byte) (fileID, postID string) {
	var problems []string
	defer func() {
		keptKey := ""
		if fileID == "" {
			keptKey = kvQuestionnaireUnpostedPrefix + req.ID
		}
		p.auditQuestionnaireAttached(req, fileID, postID, keptKey, problems)
	}()
	cardIDs, err := p.loadApprovalCards(req.ID)
	if err != nil || len(cardIDs) == 0 {
		p.API.LogError("failed to find the approval cards for the questionnaire", "request_id", req.ID, "error", fmt.Sprint(err))
		problems = append(problems, "no approval card found")
		return "", ""
	}
	filename := questionnaireDownloadName(req.Username)
	messages := questionnaireThreadMessages(req.Questionnaire)
	firstReplyID := ""
	defer func() {
		if fileID == "" {
			postID = firstReplyID
		}
	}()
	for _, cardID := range cardIDs {
		card, appErr := p.API.GetPost(cardID)
		if appErr != nil {
			p.API.LogError("failed to load an approval card for the questionnaire", "request_id", req.ID, "post_id", cardID, "error", appErr.Error())
			problems = append(problems, "could not load approval card "+cardID)
			continue
		}
		var fileIDs []string
		if info, appErr := p.API.UploadFile(pdf, card.ChannelId, filename); appErr != nil {
			p.API.LogError("failed to upload the bot questionnaire", "request_id", req.ID, "error", appErr.Error())
			problems = append(problems, "could not upload the PDF to channel "+card.ChannelId)
		} else {
			fileIDs = []string{info.Id}
		}
		for i, msg := range messages {
			post := &model.Post{UserId: p.botUserID, ChannelId: card.ChannelId, RootId: card.Id, Message: msg}
			if i == 0 {
				post.FileIds = fileIDs
			}
			created, appErr := p.API.CreatePost(post)
			if appErr != nil {
				p.API.LogError("failed to post the bot questionnaire", "request_id", req.ID, "error", appErr.Error())
				problems = append(problems, "could not post the answers under approval card "+cardID)
				break
			}
			if i == 0 && firstReplyID == "" {
				firstReplyID = created.Id
			}
			if i == 0 && fileID == "" && len(fileIDs) > 0 {
				fileID, postID = fileIDs[0], created.Id
			}
		}
	}
	return fileID, postID
}

// keepQuestionnaireCopy stores the requester's PDF under the request
// before its approval cards go out, so a PDF that then reaches no thread is
// still kept.
func (p *Plugin) keepQuestionnaireCopy(requestID string, pdf []byte) error {
	if appErr := p.API.KVSet(kvQuestionnaireUnpostedPrefix+requestID, pdf); appErr != nil {
		return errors.Wrap(appErr, "failed to keep the bot questionnaire")
	}
	return nil
}

// dropQuestionnaireCopy removes the copy keepQuestionnaireCopy stored. A
// failure only leaves a spare copy behind.
func (p *Plugin) dropQuestionnaireCopy(requestID string) {
	if appErr := p.API.KVDelete(kvQuestionnaireUnpostedPrefix + requestID); appErr != nil {
		p.API.LogWarn("failed to remove the kept copy of a bot questionnaire", "request_id", requestID, "error", appErr.Error())
	}
}

// auditQuestionnaireAttached records in the request's history where the
// questionnaire went: the file and post, with the hashes that tie them to
// the template and to the answers on the request. problems makes it a
// failed event.
func (p *Plugin) auditQuestionnaireAttached(req *botRequest, fileID, postID, keptKey string, problems []string) {
	q := req.Questionnaire
	if q == nil {
		return
	}
	detail := map[string]any{
		"file_id": fileID, "post_id": postID,
		"template_name": q.Template, "template_sha256": q.TemplateSHA256, "template_fingerprint": q.Fingerprint,
		"pdf_sha256": q.PDFSHA256,
	}
	event, note := eventQuestionnaireAttached, fmt.Sprintf("posted the bot questionnaire for @%s in the approval thread (PDF sha256 %s)", req.Username, shortHash(q.PDFSHA256))
	if len(problems) > 0 {
		detail["problems"] = problems
		event, note = eventQuestionnaireAttachFailed, fmt.Sprintf("could not post all of the bot questionnaire for @%s in the approval thread: %s. The answers are kept on the request.", req.Username, strings.Join(problems, "; "))
	}
	if keptKey != "" {
		detail["pdf_kv_key"] = keptKey
		note += " The PDF is kept in the plugin's key-value store as " + keptKey + "."
	}
	p.recordEvent(auditEntry{
		Event: event, Kind: pendingKindBot, RequestID: req.ID, RequesterID: req.RequesterID,
		Note: note, Detail: detail, Snapshot: req, ThreadPostID: req.ApprovalPostID,
	})
}
