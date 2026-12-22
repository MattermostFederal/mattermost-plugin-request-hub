package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/form"
	pdfmodel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/pkg/errors"
)

// A questionnaire template is any fillable PDF. Its fields are its schema:
//   - the field name is the answer key;
//   - the tooltip (Acrobat's "Tooltip") is the question;
//   - the Required flag says whether it must be answered;
//   - page and position give the order.
//
// Reserved names (questionnairePrefillFields) are prefilled from the bot
// form; every other field is a question for the requester. Approvers review
// in Mattermost, so a template has no fields for them.

const (
	kvQuestionnaireTemplate = "bot_questionnaire_template"
	// kvQuestionnaireTemplateVersionPrefix keeps every template ever
	// uploaded, by its PDF's SHA-256, so the form a request answered can
	// always be fetched again. Never deleted.
	kvQuestionnaireTemplateVersionPrefix = "bot_questionnaire_template_v_"
	// kvQuestionnaireTemplateHistory lists the template changes, newest
	// last, without the PDFs.
	kvQuestionnaireTemplateHistory = "bot_questionnaire_template_history"
	// maxTemplateHistory bounds that list; the versions themselves stay.
	maxTemplateHistory = 200
	// maxTemplateNameLen bounds a template's name, its PDF title.
	maxTemplateNameLen = 120

	// pdfFieldRequired is the Required bit of a field's /Ff flags.
	pdfFieldRequired = 1 << 1
	// maxFieldDepth bounds the walk up a field's /Parent chain.
	maxFieldDepth = 32

	questionnaireChangedMsg = "The bot questionnaire changed since this copy was downloaded. Download it again from the bot form, copy your answers into it and attach that file."
)

// Field kinds.
const (
	fieldKindText   = "text"
	fieldKindMulti  = "multi"
	fieldKindChoice = "choice"
	fieldKindList   = "list"
	fieldKindCheck  = "check"
	fieldKindRadio  = "radio"
)

// templateField is one field of a questionnaire template.
type templateField struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Kind     string   `json:"kind"`
	Required bool     `json:"required,omitempty"`
	Options  []string `json:"options,omitempty"`
	Page     int      `json:"page"`
}

// role is how the plugin treats the field.
func (f templateField) role() string {
	switch {
	case slices.Contains(questionnairePrefillFields, f.Name):
		return "prefill"
	default:
		return "question"
	}
}

// answerable reports whether the requester's answer to f is kept: every
// question, but no reserved field, which the request already holds.
func (f templateField) answerable() bool {
	return f.role() != "prefill"
}

// pdfForm is a PDF's fields, in page order, with their values.
type pdfForm struct {
	Title  string
	Fields []templateField
	Values map[string]string
}

// fingerprint identifies the template a PDF was filled from: each field's
// name, kind, Required flag, question and choices. Answers and layout don't
// change it; rewording a question or changing a dropdown's options does, so
// a copy downloaded before the change is refused rather than read against
// the new form.
func (f *pdfForm) fingerprint() string {
	return fieldsFingerprint(f.Fields)
}

// fieldsFingerprint is the fingerprint of a template's fields. A stored
// template's fingerprint is worked out again from its fields when it is
// loaded, so a change to what the fingerprint covers can't strand it.
func fieldsFingerprint(fields []templateField) string {
	parts := make([]string, 0, len(fields))
	for _, fld := range fields {
		options := slices.Clone(fld.Options)
		slices.Sort(options)
		parts = append(parts, fmt.Sprintf("%s\x1f%s\x1f%t\x1f%s\x1f%s", fld.Name, fld.Kind, fld.Required, fld.Label, strings.Join(options, "\x1e")))
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])[:16]
}

// widgetInfo is what the page walk learns about a field: the flags pdfcpu's
// export leaves out, and where it sits.
type widgetInfo struct {
	required bool
	label    string
	page     int
	top      float64
	left     float64
}

// readPDFForm reads every field of a PDF: values and kinds from pdfcpu's
// export, Required flags and positions from the page annotations.
func readPDFForm(pdf []byte) (*pdfForm, error) {
	return withPDFTimeout(func(ctx context.Context) (*pdfForm, error) {
		fg, err := readPDFFormGroup(ctx, pdf)
		if err != nil {
			return nil, err
		}
		pctx, err := api.ReadContext(ctx, bytes.NewReader(pdf), pdfConf())
		if err != nil {
			return nil, err
		}
		if activeErr := findActiveContent(pctx.XRefTable); activeErr != nil {
			return nil, activeErr
		}
		xfa, err := hasXFA(pctx.XRefTable)
		if err != nil {
			return nil, err
		}
		if xfa {
			return nil, errXFAForm
		}
		widgets, err := walkWidgets(ctx, pctx.XRefTable)
		if err != nil {
			return nil, err
		}
		return buildPDFForm(fg, widgets), nil
	})
}

// readPDFFormGroup is pdfcpu's export of a PDF's form.
func readPDFFormGroup(ctx context.Context, pdf []byte) (*form.FormGroup, error) {
	return api.ExportForm(ctx, bytes.NewReader(pdf), "questionnaire", pdfConf())
}

// walkWidgets finds each field's first widget on the pages, keyed by the
// field's fully qualified name.
func walkWidgets(ctx context.Context, x *pdfmodel.XRefTable) (map[string]widgetInfo, error) {
	out := map[string]widgetInfo{}
	if err := x.EnsurePageCount(); err != nil {
		return nil, errors.Wrap(err, "page count")
	}
	for page := 1; page <= x.PageCount; page++ {
		pd, _, _, err := x.PageDict(ctx, page, false)
		if err != nil || pd == nil {
			return nil, errors.Wrapf(err, "page %d", page)
		}
		annots, err := x.DereferenceArray(pd["Annots"])
		if err != nil {
			continue
		}
		for _, o := range annots {
			d, err := x.DereferenceDict(o)
			if err != nil || d == nil {
				continue
			}
			if st := d.NameEntry("Subtype"); st == nil || *st != "Widget" {
				continue
			}
			name, field := fieldOf(x, d)
			if name == "" {
				continue
			}
			if _, seen := out[name]; seen {
				continue
			}
			info := widgetInfo{page: page, required: inheritedFlags(x, field)&pdfFieldRequired != 0}
			if tu, found, err := x.DereferenceStringEntry(field, "TU"); err == nil && found && tu != nil {
				info.label = *tu
			}
			if arr, err := x.DereferenceArray(d["Rect"]); err == nil && len(arr) == 4 {
				if r, err := x.RectForArray(arr); err == nil && r != nil {
					info.top, info.left = r.UR.Y, r.LL.X
				}
			}
			out[name] = info
		}
	}
	return out, nil
}

// fieldOf returns the field a widget belongs to, and its fully qualified
// name: the widget itself when it carries a name, else its parent.
func fieldOf(x *pdfmodel.XRefTable, widget types.Dict) (string, types.Dict) {
	field := widget
	if _, ok := widget["T"]; !ok {
		parent, err := x.DereferenceDict(widget["Parent"])
		if err != nil || parent == nil {
			return "", nil
		}
		field = parent
	}
	var parts []string
	d := field
	for i := 0; d != nil && i < maxFieldDepth; i++ {
		if t, found, err := x.DereferenceStringEntry(d, "T"); err == nil && found && t != nil {
			parts = append([]string{*t}, parts...)
		}
		next, err := x.DereferenceDict(d["Parent"])
		if err != nil {
			break
		}
		d = next
	}
	return strings.Join(parts, "."), field
}

// inheritedFlags is a field's /Ff, which it may inherit from a parent.
func inheritedFlags(x *pdfmodel.XRefTable, d types.Dict) int {
	for i := 0; d != nil && i < maxFieldDepth; i++ {
		if ff, found, err := x.DereferenceIntegerEntry(d, "Ff"); err == nil && found && ff != nil {
			return ff.Value()
		}
		next, err := x.DereferenceDict(d["Parent"])
		if err != nil {
			return 0
		}
		d = next
	}
	return 0
}

// buildPDFForm merges pdfcpu's export with the page walk, ordered by page,
// then top to bottom, then left to right.
func buildPDFForm(fg *form.FormGroup, widgets map[string]widgetInfo) *pdfForm {
	out := &pdfForm{Values: map[string]string{}}
	if fg == nil || len(fg.Forms) == 0 {
		return out
	}
	out.Title = clip(oneLine(fg.Header.Title), maxTemplateNameLen)
	f := fg.Forms[0]
	add := func(name, altName, kind, value string, options []string) {
		if name == "" {
			return
		}
		if _, dup := out.Values[name]; dup {
			return
		}
		w := widgets[name]
		label := strings.TrimSpace(w.label)
		if label == "" {
			label = strings.TrimSpace(altName)
		}
		if label == "" {
			label = name
		}
		// questionnaireUnset is a dropdown's placeholder, not an option or
		// an answer. In a text field it is whatever the requester typed.
		var opts []string
		for _, o := range options {
			if o != "" && o != questionnaireUnset {
				opts = append(opts, o)
			}
		}
		out.Fields = append(out.Fields, templateField{Name: name, Label: cleanAnswer(label), Kind: kind, Required: w.required, Options: opts, Page: w.page})
		if kind == fieldKindChoice && value == questionnaireUnset {
			value = ""
		}
		out.Values[name] = value
	}
	for _, tf := range f.TextFields {
		if tf != nil {
			kind := fieldKindText
			if tf.Multiline {
				kind = fieldKindMulti
			}
			add(tf.Name, tf.AltName, kind, tf.Value, nil)
		}
	}
	for _, df := range f.DateFields {
		if df != nil {
			add(df.Name, df.AltName, fieldKindText, df.Value, nil)
		}
	}
	for _, cb := range f.ComboBoxes {
		if cb != nil {
			add(cb.Name, cb.AltName, fieldKindChoice, cb.Value, cb.Options)
		}
	}
	for _, lb := range f.ListBoxes {
		if lb != nil {
			add(lb.Name, lb.AltName, fieldKindList, strings.Join(lb.Values, ", "), lb.Options)
		}
	}
	for _, rb := range f.RadioButtonGroups {
		if rb != nil {
			add(rb.Name, rb.AltName, fieldKindRadio, rb.Value, rb.Options)
		}
	}
	for _, cb := range f.CheckBoxes {
		if cb != nil {
			v := ""
			if cb.Value {
				v = "Yes"
			}
			add(cb.Name, cb.AltName, fieldKindCheck, v, nil)
		}
	}
	sort.SliceStable(out.Fields, func(i, j int) bool {
		a, b := widgets[out.Fields[i].Name], widgets[out.Fields[j].Name]
		if a.page != b.page {
			return a.page < b.page
		}
		if a.top != b.top {
			return a.top > b.top
		}
		return a.left < b.left
	})
	return out
}

// questionnaireTemplate is an inspected template: the active one, or one an
// admin is uploading.
type questionnaireTemplate struct {
	Name        string          `json:"name"`
	Fingerprint string          `json:"fingerprint"`
	SHA256      string          `json:"sha256"`
	Fields      []templateField `json:"fields"`
	Custom      bool            `json:"custom"`
	UploadedBy  string          `json:"uploaded_by,omitempty"`
	UploadedAt  int64           `json:"uploaded_at,omitempty"`
	PDF         []byte          `json:"pdf,omitempty"`
}

// questions are the fields a requester's answers are kept for, in order.
func (t *questionnaireTemplate) questions() []templateField {
	var out []templateField
	for _, f := range t.Fields {
		if f.answerable() {
			out = append(out, f)
		}
	}
	return out
}

// inspectTemplate reads a PDF as a questionnaire template. warnings are
// problems an admin should know about but that don't stop the upload.
func inspectTemplate(pdf []byte) (*questionnaireTemplate, []string, error) {
	if err := checkPDFBytes(pdf, "template"); err != nil {
		return nil, nil, err
	}
	f, err := readPDFForm(pdf)
	if err != nil {
		return nil, nil, pdfReadError(pdf, err, true)
	}
	if len(f.Fields) == 0 {
		return nil, nil, &questionnaireError{msg: templateNoFieldsMsg}
	}
	t := &questionnaireTemplate{Name: f.Title, Fingerprint: f.fingerprint(), SHA256: sha256Hex(pdf), Fields: f.Fields, PDF: pdf}
	if t.Name == "" {
		t.Name = "Bot questionnaire"
	}
	if len(t.questions()) == 0 {
		return nil, nil, &questionnaireError{msg: "This PDF has no questions: every field is prefilled from the bot form. Add at least one other field."}
	}
	return t, templateWarnings(t), nil
}

// templateWarnings is what an admin should fix in t, though it can be
// used. It needs only t's fields, so a stored template's warnings don't
// depend on reading its PDF again.
func templateWarnings(t *questionnaireTemplate) []string {
	qs := t.questions()
	var warnings []string
	if !slices.ContainsFunc(t.Fields, func(f templateField) bool { return f.Name == qfBotUsername }) {
		warnings = append(warnings, "No bot_username field, so the plugin can't check that a questionnaire was filled in for the bot being requested.")
	}
	if !slices.ContainsFunc(qs, func(f templateField) bool { return f.Required }) {
		warnings = append(warnings, "No question is marked Required, so a blank questionnaire would be accepted. Tick Required in each field's properties in Acrobat.")
	}
	labels := map[string]string{}
	for _, q := range qs {
		if q.Label == q.Name {
			warnings = append(warnings, fmt.Sprintf("%s has no tooltip, so approvers see the field name as the question. Set its tooltip in Acrobat.", q.Name))
		}
		if other, dup := labels[q.Label]; dup {
			warnings = append(warnings, fmt.Sprintf("%s and %s have the same tooltip, so approvers can't tell them apart.", other, q.Name))
		}
		labels[q.Label] = q.Name
	}
	return warnings
}

// activeQuestionnaireTemplate is the uploaded template, or the built-in one.
func (p *Plugin) activeQuestionnaireTemplate() (*questionnaireTemplate, error) {
	data, appErr := p.API.KVGet(kvQuestionnaireTemplate)
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to load the bot questionnaire template")
	}
	if data != nil {
		var t questionnaireTemplate
		if err := json.Unmarshal(data, &t); err == nil && len(t.PDF) > 0 && len(t.Fields) > 0 {
			t.Custom = true
			t.Fingerprint = fieldsFingerprint(t.Fields)
			return &t, nil
		}
		p.API.LogWarn("the stored bot questionnaire template is unreadable; using the built-in one")
	}
	return builtinQuestionnaireTemplate()
}

// builtinQuestionnaireTemplate is the embedded default template.
func builtinQuestionnaireTemplate() (*questionnaireTemplate, error) {
	t, _, err := inspectTemplate(defaultQuestionnairePDF)
	if err != nil {
		return nil, errors.Wrap(err, "failed to read the built-in bot questionnaire")
	}
	t.Name = defaultQuestionnaireName
	return t, nil
}

// templateChange is one entry in the template history.
type templateChange struct {
	Action      string `json:"action"` // "uploaded" or "reset"
	Name        string `json:"name"`
	SHA256      string `json:"sha256"`
	Fingerprint string `json:"fingerprint"`
	Questions   int    `json:"questions"`
	ActorID     string `json:"actor_id"`
	ActorName   string `json:"actor_name"`
	At          int64  `json:"at"`
}

// templatePreview is what the System Console shows about a template.
type templatePreview struct {
	Name        string           `json:"name"`
	Fingerprint string           `json:"fingerprint"`
	SHA256      string           `json:"sha256"`
	History     []templateChange `json:"history"`
	Custom      bool             `json:"custom"`
	UploadedBy  string           `json:"uploaded_by,omitempty"`
	UploadedAt  int64            `json:"uploaded_at,omitempty"`
	Questions   []templateField  `json:"questions"`
	Prefilled   []string         `json:"prefilled"`
	Warnings    []string         `json:"warnings"`
	Error       string           `json:"error,omitempty"`
}

func previewOf(t *questionnaireTemplate, warnings []string, cardFields []string) templatePreview {
	out := templatePreview{
		Name: t.Name, Fingerprint: t.Fingerprint, SHA256: t.SHA256, Custom: t.Custom, History: []templateChange{},
		UploadedBy: t.UploadedBy, UploadedAt: t.UploadedAt,
		Questions: t.questions(), Prefilled: []string{}, Warnings: warnings,
	}
	for _, f := range t.Fields {
		if f.role() == "prefill" {
			out.Prefilled = append(out.Prefilled, f.Name)
		}
	}
	for _, c := range cardFields {
		if !slices.ContainsFunc(out.Questions, func(q templateField) bool { return q.Name == c }) {
			out.Warnings = append(out.Warnings, fmt.Sprintf("Card field %s isn't a question in this template, so it isn't shown.", c))
		}
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	return out
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// templateHistory is the template changes, oldest first.
func (p *Plugin) templateHistory() []templateChange {
	out := []templateChange{}
	data, appErr := p.API.KVGet(kvQuestionnaireTemplateHistory)
	if appErr != nil {
		p.API.LogWarn("failed to load the bot questionnaire template history", "error", appErr.Error())
		return out
	}
	if data != nil {
		if err := json.Unmarshal(data, &out); err != nil {
			p.API.LogWarn("the bot questionnaire template history is unreadable", "error", err.Error())
			return []templateChange{}
		}
	}
	return out
}

// appendTemplateHistory adds change to the template history with
// compare-and-set, so two admins changing the template at once on different
// nodes both stay in it.
func (p *Plugin) appendTemplateHistory(change templateChange) {
	for range 5 {
		raw, appErr := p.API.KVGet(kvQuestionnaireTemplateHistory)
		if appErr != nil {
			p.API.LogError("failed to load the bot questionnaire template history", "error", appErr.Error())
			return
		}
		history := []templateChange{}
		if raw != nil {
			if err := json.Unmarshal(raw, &history); err != nil {
				p.API.LogError("the bot questionnaire template history is unreadable; starting it again", "error", err.Error())
				history = []templateChange{}
			}
		}
		history = append(history, change)
		if len(history) > maxTemplateHistory {
			history = history[len(history)-maxTemplateHistory:]
		}
		set, err := p.kvUpdateIfUnchanged(kvQuestionnaireTemplateHistory, raw, history)
		if err != nil {
			p.API.LogError("failed to save the bot questionnaire template history", "error", err.Error())
			return
		}
		if set {
			return
		}
	}
	p.API.LogError("failed to save the bot questionnaire template history: it kept changing")
}

// recordTemplateChange keeps the change in the template history and the
// audit trail: the server audit log and, by AuditChannelDetail, the audit
// channel. prev is the template it replaced.
func (p *Plugin) recordTemplateChange(user *model.User, action string, t, prev *questionnaireTemplate) {
	change := templateChange{
		Action: action, Name: t.Name, SHA256: t.SHA256, Fingerprint: t.Fingerprint,
		Questions: len(t.questions()), ActorID: user.Id, ActorName: user.Username, At: model.GetMillis(),
	}
	p.appendTemplateHistory(change)

	required := 0
	for _, q := range t.questions() {
		if q.Required {
			required++
		}
	}
	detail := map[string]any{
		"template_name": t.Name, "template_sha256": t.SHA256, "template_fingerprint": t.Fingerprint,
		"questions": change.Questions, "required": required, "builtin": !t.Custom,
	}
	if prev != nil {
		detail["previous_template_name"] = prev.Name
		detail["previous_template_sha256"] = prev.SHA256
	}
	event, note := eventQuestionnaireTemplateChanged, fmt.Sprintf("@%s replaced the bot questionnaire template with \"%s\" (%d questions, sha256 %s)", user.Username, escapeMarkdown(clip(oneLine(t.Name), questionnaireCardLabelLen)), change.Questions, shortHash(t.SHA256))
	if action == "reset" {
		event, note = eventQuestionnaireTemplateReset, fmt.Sprintf("@%s reset the bot questionnaire template to the built-in one (sha256 %s)", user.Username, shortHash(t.SHA256))
	}
	p.recordEvent(auditEntry{Event: event, ActorID: user.Id, ActorName: user.Username, Note: note, Detail: detail})
}

// questionnaireTemplateVersion is the template whose PDF has sha256: the
// built-in one, or one uploaded at some point.
func (p *Plugin) questionnaireTemplateVersion(sha string) (*questionnaireTemplate, error) {
	if sha == sha256Hex(defaultQuestionnairePDF) {
		return builtinQuestionnaireTemplate()
	}
	if len(sha) != 64 || strings.Trim(sha, "0123456789abcdef") != "" {
		return nil, nil
	}
	data, appErr := p.API.KVGet(kvQuestionnaireTemplateVersionPrefix + sha)
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to load the bot questionnaire template version")
	}
	if data == nil {
		return nil, nil
	}
	var t questionnaireTemplate
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, errors.Wrap(err, "failed to decode the bot questionnaire template version")
	}
	return &t, nil
}

// archiveTemplateVersion keeps t under its hash if it isn't already, so a
// request that answers it can be traced to the exact form even after a
// plugin upgrade changes the built-in template.
func (p *Plugin) archiveTemplateVersion(t *questionnaireTemplate) error {
	key := kvQuestionnaireTemplateVersionPrefix + t.SHA256
	if data, appErr := p.API.KVGet(key); appErr == nil && data != nil {
		return nil
	}
	data, err := json.Marshal(t)
	if err != nil {
		return errors.Wrap(err, "failed to encode the bot questionnaire template")
	}
	if appErr := p.API.KVSet(key, data); appErr != nil {
		return errors.Wrap(appErr, "failed to archive the bot questionnaire template")
	}
	return nil
}

// requireSystemAdminHTTP writes a 403 unless the caller is a System Admin.
func (p *Plugin) requireSystemAdminHTTP(w http.ResponseWriter, r *http.Request) (*model.User, bool) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return nil, false
	}
	user, appErr := p.API.GetUser(userID)
	if appErr != nil || user == nil || !user.IsSystemAdmin() {
		http.Error(w, "only System Admins can manage the bot questionnaire", http.StatusForbidden)
		return nil, false
	}
	return user, true
}

// handleQuestionnaireTemplate shows (GET), replaces (POST, a raw PDF) or
// resets (DELETE) the bot questionnaire template. System Admins only.
func (p *Plugin) handleQuestionnaireTemplate(w http.ResponseWriter, r *http.Request) {
	user, ok := p.requireSystemAdminHTTP(w, r)
	if !ok {
		return
	}
	userID := user.Id
	cardFields := p.getConfiguration().QuestionnaireCardFields()
	switch r.Method {
	case http.MethodGet:
		t, err := p.activeQuestionnaireTemplate()
		if err != nil {
			p.API.LogError("failed to load the bot questionnaire template", "error", err.Error())
			http.Error(w, "could not load the bot questionnaire template", http.StatusInternalServerError)
			return
		}
		preview := previewOf(t, templateWarnings(t), cardFields)
		preview.History = p.templateHistory()
		writeJSON(w, preview)
	case http.MethodPost:
		pdf, err := io.ReadAll(r.Body)
		if err != nil {
			writeJSON(w, templatePreview{Error: pdfBodyError("template", err)})
			return
		}
		t, warnings, err := inspectTemplate(pdf)
		if err != nil {
			var qe *questionnaireError
			if errors.As(err, &qe) {
				writeJSON(w, templatePreview{Error: qe.msg})
				return
			}
			p.API.LogError("failed to read an uploaded bot questionnaire template", "user_id", userID, "error", err.Error())
			writeJSON(w, templatePreview{Error: templateUnreadableMsg})
			return
		}
		prev, prevErr := p.activeQuestionnaireTemplate()
		if prevErr != nil {
			prev = nil
		}
		t.UploadedBy, t.UploadedAt, t.Custom = userID, model.GetMillis(), true
		data, err := json.Marshal(t)
		if err != nil {
			http.Error(w, "could not save the template", http.StatusInternalServerError)
			return
		}
		// Archive the version first, so the active template is always one
		// that can be fetched again by its hash.
		if appErr := p.API.KVSet(kvQuestionnaireTemplateVersionPrefix+t.SHA256, data); appErr != nil {
			p.API.LogError("failed to archive the bot questionnaire template", "error", appErr.Error())
			writeJSON(w, templatePreview{Error: "Could not save the template; try again."})
			return
		}
		if appErr := p.API.KVSet(kvQuestionnaireTemplate, data); appErr != nil {
			p.API.LogError("failed to store the bot questionnaire template", "error", appErr.Error())
			writeJSON(w, templatePreview{Error: "Could not save the template; try again."})
			return
		}
		p.recordTemplateChange(user, "uploaded", t, prev)
		if prev == nil || prev.SHA256 != t.SHA256 {
			p.kickQuestionnaireRenewals()
		}
		preview := previewOf(t, warnings, cardFields)
		preview.History = p.templateHistory()
		writeJSON(w, preview)
	case http.MethodDelete:
		prev, prevErr := p.activeQuestionnaireTemplate()
		if prevErr != nil {
			prev = nil
		}
		// Ready the built-in template first: if it can't be read (say the
		// PDF queue is full), the current template stays in place.
		t, err := builtinQuestionnaireTemplate()
		if err != nil {
			p.API.LogError("failed to load the built-in bot questionnaire template", "error", err.Error())
			http.Error(w, "could not load the built-in template; the current template is unchanged", http.StatusInternalServerError)
			return
		}
		warnings := templateWarnings(t)
		if appErr := p.API.KVDelete(kvQuestionnaireTemplate); appErr != nil {
			p.API.LogError("failed to reset the bot questionnaire template", "error", appErr.Error())
			http.Error(w, "could not reset the template", http.StatusInternalServerError)
			return
		}
		p.recordTemplateChange(user, "reset", t, prev)
		if prev == nil || prev.SHA256 != t.SHA256 {
			p.kickQuestionnaireRenewals()
		}
		preview := previewOf(t, warnings, cardFields)
		preview.History = p.templateHistory()
		writeJSON(w, preview)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleQuestionnaireTemplatePDF serves a blank template to a System
// Admin: the active one; ?builtin=true for the built-in one, to start from;
// ?sha256=<hash> for any version ever used, to see what a request answered.
func (p *Plugin) handleQuestionnaireTemplatePDF(w http.ResponseWriter, r *http.Request) {
	if _, ok := p.requireSystemAdminHTTP(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	pdf, filename := defaultQuestionnairePDF, "bot-request-questionnaire.pdf"
	if sha := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sha256"))); sha != "" {
		t, err := p.questionnaireTemplateVersion(sha)
		if err != nil {
			p.API.LogError("failed to load a bot questionnaire template version", "sha256", sha, "error", err.Error())
			http.Error(w, "could not load that template version", http.StatusInternalServerError)
			return
		}
		if t == nil {
			http.Error(w, "no template version with that hash", http.StatusNotFound)
			return
		}
		pdf, filename = t.PDF, "bot-questionnaire-template-"+sha[:8]+".pdf"
	} else if r.URL.Query().Get("builtin") != "true" {
		t, err := p.activeQuestionnaireTemplate()
		if err != nil {
			http.Error(w, "could not load the bot questionnaire template", http.StatusInternalServerError)
			return
		}
		pdf = t.PDF
		if t.Custom {
			filename = "bot-questionnaire-template.pdf"
		}
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(pdf)
}
