package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/form"
	pdfmodel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func questionnaireFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "questionnaire", name)) //nolint:gosec // fixture names are constants in these tests
	require.NoError(t, err)
	return data
}

func builtinTemplate(t *testing.T) *questionnaireTemplate {
	t.Helper()
	tmpl, err := builtinQuestionnaireTemplate()
	require.NoError(t, err)
	return tmpl
}

// stubBuiltinTemplate makes the built-in template the active one, and lets
// it be archived.
func stubBuiltinTemplate(api *plugintest.API) {
	api.On("KVGet", kvQuestionnaireTemplate).Return(nil, nil).Maybe()
	api.On("KVGet", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvQuestionnaireTemplateVersionPrefix) })).Return(nil, nil).Maybe()
	api.On("KVSet", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvQuestionnaireTemplateVersionPrefix) }), mock.Anything).Return(nil).Maybe()
}

func fieldNames(fields []templateField) []string {
	var out []string
	for _, f := range fields {
		out = append(out, f.Name)
	}
	return out
}

func TestBuiltinTemplate_ReadsItsOwnSchema(t *testing.T) {
	tmpl, warnings, err := inspectTemplate(defaultQuestionnairePDF)
	require.NoError(t, err)
	require.Empty(t, warnings, "the built-in template should be an example of a clean template")
	require.Equal(t, defaultQuestionnaireName, tmpl.Name)
	require.Equal(t, sha256Hex(defaultQuestionnairePDF), tmpl.SHA256)

	require.Equal(t, []string{
		"hosting", "integration_endpoint", "data", "architecture_link",
	}, fieldNames(tmpl.questions()), "questions in page order; the reserved fields are prefilled, not asked")
	byName := map[string]templateField{}
	for _, f := range tmpl.Fields {
		byName[f.Name] = f
	}
	require.True(t, byName[qfIntegrationEndpoint].Required)
	require.False(t, byName[qfArchitectureLink].Required)
	require.Equal(t, fieldKindChoice, byName[qfHosting].Kind)
	for _, label := range validHostingEnvs {
		require.Contains(t, byName[qfHosting].Options, label, "hosting answers map back to their codes")
	}
	for _, f := range questionnairePrefillFields {
		require.Contains(t, byName, f, "the built-in template prefills every reserved field")
	}
	require.True(t, byName["data"].Required)
	require.True(t, byName["hosting"].Required)
	require.Equal(t, fieldKindMulti, byName["data"].Kind)
	require.Contains(t, byName["data"].Label, "What data will it post or read")
	require.Equal(t, "prefill", byName[qfBotUsername].role())
}

func TestInspectTemplate_Custom(t *testing.T) {
	tmpl, warnings, err := inspectTemplate(questionnaireFixture(t, "custom_template.pdf"))
	require.NoError(t, err)
	require.Equal(t, "Acme Bot Intake", tmpl.Name)
	qs := tmpl.questions()
	require.Equal(t, []string{"reason", "agree_policy", "env", "notes"}, fieldNames(qs))
	byName := map[string]templateField{}
	for _, f := range qs {
		byName[f.Name] = f
	}
	require.Equal(t, "Why does Acme need this bot?", byName["reason"].Label)
	require.True(t, byName["reason"].Required)
	require.Equal(t, fieldKindCheck, byName["agree_policy"].Kind)
	require.True(t, byName["agree_policy"].Required)
	require.Equal(t, 2, byName["notes"].Page)
	require.Equal(t, "notes", byName["notes"].Label, "no tooltip: the name stands in")
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "notes has no tooltip")
}

func TestInspectTemplate_Refusals(t *testing.T) {
	for name, tc := range map[string]struct {
		pdf     []byte
		wantErr string
	}{
		"flattened":  {questionnaireFixture(t, "flattened.pdf"), templateNoFieldsMsg},
		"password":   {questionnaireFixture(t, "password.pdf"), templatePasswordMsg},
		"XFA":        {questionnaireFixture(t, "xfa.pdf"), templateXFAMsg},
		"XFA hybrid": {questionnaireFixture(t, "xfa_hybrid.pdf"), templateXFAMsg},
		"script":     {questionnaireFixture(t, "custom_template_script.pdf"), "contains scripts, which aren't allowed because every requester opens it"},
		"not a pdf":  {[]byte("hello"), "must be a PDF"},
		"empty":      {nil, "template file is empty"},
		"too big":    {append([]byte("%PDF-1.7\n"), make([]byte, maxQuestionnaireBytes)...), "2 MB or smaller"},
		"unreadable": {append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0xff, 0x00, '<', '<'}, 4096)...), templateUnreadableMsg},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := inspectTemplate(tc.pdf)
			var qe *questionnaireError
			require.ErrorAs(t, err, &qe)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}

	// A form whose only field has no tooltip and isn't required is
	// accepted, with warnings saying so.
	_, warnings, err := inspectTemplate(questionnaireFixture(t, "other_form.pdf"))
	require.NoError(t, err)
	joined := strings.Join(warnings, "\n")
	require.Contains(t, joined, "No bot_username field")
	require.Contains(t, joined, "No question is marked Required")
	require.Contains(t, joined, "favorite_color has no tooltip")
}

func TestFingerprint_ChangesWithWording(t *testing.T) {
	a, err := readPDFForm(questionnaireFixture(t, "complete.pdf"))
	require.NoError(t, err)
	b, err := readPDFForm(questionnaireFixture(t, "reworded.pdf"))
	require.NoError(t, err)
	c, err := readPDFForm(defaultQuestionnairePDF)
	require.NoError(t, err)
	require.Equal(t, c.fingerprint(), a.fingerprint(), "answers don't change the fingerprint")
	require.NotEqual(t, a.fingerprint(), b.fingerprint(), "rewording a question does")
}

func TestParseQuestionnaire_Complete(t *testing.T) {
	pdf := questionnaireFixture(t, "complete.pdf")
	tmpl := builtinTemplate(t)
	q, err := parseQuestionnaire(pdf, tmpl)
	require.NoError(t, err)
	require.Equal(t, defaultQuestionnaireName, q.Template)
	require.Equal(t, tmpl.SHA256, q.TemplateSHA256)
	require.Equal(t, tmpl.Fingerprint, q.Fingerprint)
	require.Equal(t, sha256Hex(pdf), q.PDFSHA256)
	require.Equal(t, "svcbot", q.BotUsername)
	endpoint, _ := q.value(qfIntegrationEndpoint)
	require.Equal(t, "https://ci.example/hooks/mm", endpoint.Value)
	require.Contains(t, endpoint.Label, "URL of the integration")
	data, _ := q.value("data")
	require.Equal(t, "Build status only.\nSecond line.\n@channel never; see [docs](https://evil.example) **bold**", data.Value)
	hosting, _ := q.value(qfHosting)
	require.Equal(t, "Cloud VM / Kubernetes", hosting.Value)
	_, kept := q.value(qfBotUsername)
	require.False(t, kept, "locked prefill fields are on the request already")
	answered, total := q.answered()
	require.Equal(t, 4, total)
	require.Equal(t, 4, answered)
}

func TestParseQuestionnaire_EncryptedWithoutAnOpenPassword(t *testing.T) {
	// Forms from Acrobat are often encrypted with only an owner password.
	q, err := parseQuestionnaire(questionnaireFixture(t, "encrypted.pdf"), builtinTemplate(t))
	require.NoError(t, err)
	answered, total := q.answered()
	require.Equal(t, total, answered)
}

func TestParseQuestionnaire_OptionalMayBeBlank(t *testing.T) {
	q, err := parseQuestionnaire(questionnaireFixture(t, "optional_blank.pdf"), builtinTemplate(t))
	require.NoError(t, err)
	answered, total := q.answered()
	require.Equal(t, 3, answered)
	require.Equal(t, 4, total)
}

func TestParseQuestionnaire_CustomTemplate(t *testing.T) {
	tmpl, _, err := inspectTemplate(questionnaireFixture(t, "custom_template.pdf"))
	require.NoError(t, err)
	q, err := parseQuestionnaire(questionnaireFixture(t, "custom_complete.pdf"), tmpl)
	require.NoError(t, err)
	require.Equal(t, "Acme Bot Intake", q.Template)
	agree, _ := q.value("agree_policy")
	require.Equal(t, "Yes", agree.Value)
	reason, _ := q.value("reason")
	require.Equal(t, "Deploy alerts.", reason.Value)
	env, _ := q.value("env")
	require.Equal(t, "prod", env.Value)

	// The built-in template's copies aren't this template's.
	_, err = parseQuestionnaire(questionnaireFixture(t, "complete.pdf"), tmpl)
	require.ErrorContains(t, err, "isn't the bot questionnaire")
}

func TestParseQuestionnaire_Refusals(t *testing.T) {
	tmpl := builtinTemplate(t)
	for _, tc := range []struct {
		name    string
		data    func(t *testing.T) []byte
		wantErr string
	}{
		{"missing answers", func(t *testing.T) []byte { return questionnaireFixture(t, "missing.pdf") }, "Answer these"},
		{"downloaded before a rewording", func(t *testing.T) []byte { return questionnaireFixture(t, "reworded.pdf") }, "changed since this copy was downloaded"},
		{"flattened", func(t *testing.T) []byte { return questionnaireFixture(t, "flattened.pdf") }, "no fillable fields"},
		{"password to open", func(t *testing.T) []byte { return questionnaireFixture(t, "password.pdf") }, questionnairePasswordMsg},
		{"XFA form", func(t *testing.T) []byte { return questionnaireFixture(t, "xfa.pdf") }, questionnaireXFAMsg},
		{"AcroForm with an XFA form beside it", func(t *testing.T) []byte { return questionnaireFixture(t, "xfa_hybrid.pdf") }, questionnaireXFAMsg},
		{"script when opened", func(t *testing.T) []byte { return questionnaireFixture(t, "script_open.pdf") }, "contains scripts, which aren't allowed"},
		{"script on a field", func(t *testing.T) []byte { return questionnaireFixture(t, "script_field.pdf") }, "contains scripts, which aren't allowed"},
		{"attached file", func(t *testing.T) []byte { return questionnaireFixture(t, "attachment.pdf") }, "contains attached files"},
		{"launches a program", func(t *testing.T) []byte { return questionnaireFixture(t, "launch.pdf") }, "contains actions that open programs, files, web links or web forms"},
		{"another form", func(t *testing.T) []byte { return questionnaireFixture(t, "other_form.pdf") }, "isn't the bot questionnaire"},
		{"long answer", func(t *testing.T) []byte { return questionnaireFixture(t, "long_answer.pdf") }, "is too long"},
		{"empty", func(*testing.T) []byte { return nil }, "file is empty"},
		{"not a pdf", func(*testing.T) []byte { return []byte("hello, not a pdf") }, "must be a PDF"},
		{"garbage after the header", func(*testing.T) []byte {
			return append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0xff, 0x00, '<', '<'}, 4096)...)
		}, "Could not read this PDF"},
		{"truncated", func(t *testing.T) []byte { d := questionnaireFixture(t, "complete.pdf"); return d[:len(d)/2] }, ""},
		{"oversize", func(*testing.T) []byte { return append([]byte("%PDF-1.7\n"), make([]byte, maxQuestionnaireBytes)...) }, "2 MB or smaller"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseQuestionnaire(tc.data(t), tmpl)
			require.Error(t, err)
			var qe *questionnaireError
			require.ErrorAs(t, err, &qe, "every refusal is one the requester can act on")
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}

	_, err := parseQuestionnaire(questionnaireFixture(t, "missing.pdf"), tmpl)
	var qe *questionnaireError
	require.ErrorAs(t, err, &qe)
	require.Len(t, qe.Missing, 2)
	require.Contains(t, qe.Missing[0], "URL of the integration")
	require.Contains(t, qe.Missing[1], "What data will it post or read")
}

func TestWithPDFTimeout_RecoversAndTimesOut(t *testing.T) {
	_, err := withPDFTimeout(func(context.Context) (int, error) { panic("boom") })
	require.ErrorContains(t, err, "panic: boom")

	// The worker outlives the deadline (pdfcpu doesn't stop on its
	// context) and is held until the caller has returned, so the caller can
	// only take the timeout path.
	release, exited := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		close(release)
		<-exited
		// The wrapper gives back its slot and queue place just after the
		// callback returns.
		require.Eventually(t, func() bool { return len(pdfSlots) == 0 && len(pdfQueue) == 0 }, 5*time.Second, time.Millisecond)
	})
	start := time.Now()
	_, err = withPDFTimeout(func(ctx context.Context) (int, error) {
		defer close(exited)
		<-ctx.Done()
		<-release
		return 0, nil
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(start), questionnairePDFTimeout+5*time.Second)
}

func TestCleanAnswer(t *testing.T) {
	require.Equal(t, "a\nb\tc", cleanAnswer("  a\r\nb\tc\x00\x07 "))
}

func lockedFields(t *testing.T, pdf []byte) map[string]bool {
	t.Helper()
	locked, err := withPDFTimeout(func(ctx context.Context) (map[string]bool, error) {
		fg, err := readPDFFormGroup(ctx, pdf)
		if err != nil {
			return nil, err
		}
		out := map[string]bool{}
		for _, tf := range fg.Forms[0].TextFields {
			out[tf.Name] = tf.Locked
		}
		for _, df := range fg.Forms[0].DateFields {
			out[df.Name] = df.Locked
		}
		for _, cb := range fg.Forms[0].ComboBoxes {
			out[cb.Name] = cb.Locked
		}
		return out, nil
	})
	require.NoError(t, err)
	return locked
}

func TestFillQuestionnaire_PrefillsAndLocks(t *testing.T) {
	pdf, err := fillQuestionnaire(builtinTemplate(t), map[string]string{
		qfBotUsername: "svcbot", qfPurpose: "Posts CI results",
		qfDateSubmitted: "2026-12-03", qfIntegrationType: "Bot account, incoming webhook",
		qfBackupOwner: "Pat Lee (@pat)", qfHomeChannel: "Builds (~builds)",
		qfHomeTeam: "", "not_in_template": "ignored",
	})
	require.NoError(t, err)
	f, err := readPDFForm(pdf)
	require.NoError(t, err)
	require.Equal(t, "svcbot", f.Values[qfBotUsername])
	require.Equal(t, "Posts CI results", f.Values[qfPurpose])
	require.Equal(t, "2026-12-03", f.Values[qfDateSubmitted])
	require.Equal(t, "Bot account, incoming webhook", f.Values[qfIntegrationType])
	require.Equal(t, "Pat Lee (@pat)", f.Values[qfBackupOwner])
	require.Equal(t, "Builds (~builds)", f.Values[qfHomeChannel])
	require.Empty(t, f.Values[qfHosting], "hosting is a question now, not prefilled")
	require.Equal(t, builtinTemplate(t).Fingerprint, f.fingerprint(), "a prefilled copy is still the same template")

	locked := lockedFields(t, pdf)
	require.True(t, locked[qfBotUsername])
	require.True(t, locked[qfPurpose])
	require.True(t, locked[qfIntegrationType])
	require.True(t, locked[qfBackupOwner])
	require.True(t, locked[qfHomeChannel])
	require.False(t, locked[qfHosting])
	require.False(t, locked[qfHomeTeam], "a blank prefill stays fillable")
	require.False(t, locked["data"])

	// A custom template gets only the reserved fields it has.
	tmpl, _, err := inspectTemplate(questionnaireFixture(t, "custom_template.pdf"))
	require.NoError(t, err)
	pdf, err = fillQuestionnaire(tmpl, map[string]string{qfBotUsername: "svcbot", qfOwner: "Rae"})
	require.NoError(t, err)
	f, err = readPDFForm(pdf)
	require.NoError(t, err)
	require.Equal(t, "svcbot", f.Values[qfBotUsername])
	require.True(t, lockedFields(t, pdf)[qfBotUsername])
}

func TestFillQuestionnaire_TextBeyondLatin1(t *testing.T) {
	require.Equal(t, `Pat's "bot" - builds...`, pdfFieldText("Pat’s “bot” — builds…"))
	require.Equal(t, "José Müller", pdfFieldText("José Müller"), "Latin-1 is kept as is")
	require.Equal(t, "?ukasz", pdfFieldText("Łukasz"), "a letter with no Latin-1 base becomes ?")
	require.Equal(t, "Seyma", pdfFieldText("Şeyma"), "accents come off letters beyond Latin-1")
	require.Equal(t, "Ops ?", pdfFieldText("Ops 🚀"))

	// A curly quote, dash, emoji or non-Latin script in any prefilled value
	// used to fail the whole download.
	for _, tmpl := range []*questionnaireTemplate{builtinTemplate(t), mustInspect(t, "custom_template.pdf")} {
		pdf, err := fillQuestionnaire(tmpl, map[string]string{
			qfBotUsername: "svcbot", qfPurpose: "Posts the team’s builds — Привет",
			qfOwner: "Rae 🚀", qfHomeTeam: "Ops – East",
		})
		require.NoError(t, err)
		f, err := readPDFForm(pdf)
		require.NoError(t, err)
		require.Equal(t, "svcbot", f.Values[qfBotUsername])
	}
	pdf, err := fillQuestionnaire(builtinTemplate(t), map[string]string{qfPurpose: "Posts the team’s builds — fast"})
	require.NoError(t, err)
	f, err := readPDFForm(pdf)
	require.NoError(t, err)
	require.Equal(t, "Posts the team's builds - fast", f.Values[qfPurpose])
}

func mustInspect(t *testing.T, fixture string) *questionnaireTemplate {
	t.Helper()
	tmpl, _, err := inspectTemplate(questionnaireFixture(t, fixture))
	require.NoError(t, err)
	return tmpl
}

func sampleAnswers() *questionnaireAnswers {
	return &questionnaireAnswers{Template: "Acme Intake", PDFSHA256: strings.Repeat("a", 64), TemplateSHA256: strings.Repeat("b", 64), Answers: []questionnaireAnswer{
		{Field: "backup_owner", Label: "Backup owner", Value: "@all"},
		{Field: "data", Label: "What data? see [x](https://evil.example)", Value: "@channel see [x](https://evil.example)"},
		{Field: "external_systems", Label: "External systems", Value: strings.Repeat("y", 500)},
		{Field: "notes", Label: "Notes", Value: ""},
	}}
}

func TestQuestionnaireAttachmentFields_UseCardFieldsAndEscape(t *testing.T) {
	cardFields := questionnaireCardFields("backup_owner, data,external_systems  missing_field")
	require.Equal(t, []string{"backup_owner", "data", "external_systems", "missing_field"}, cardFields)
	require.Len(t, questionnaireCardFields("a,b,c,d,e,f,g,h"), maxQuestionnaireCardFields)

	none := questionnaireAttachmentFields(nil, cardFields)
	require.Len(t, none, 1)
	require.Equal(t, "Questionnaire", none[0].Title)
	require.Equal(t, "not attached", none[0].Value)

	fields := questionnaireAttachmentFields(sampleAnswers(), cardFields)
	require.Len(t, fields, 4, "status plus the three card fields the questionnaire has")
	var lines []string
	for _, f := range fields {
		lines = append(lines, f.Title+": "+f.Value.(string))
	}
	joined := strings.Join(lines, "\n")
	require.NotContains(t, joined, "@channel")
	require.NotContains(t, joined, "@all")
	require.NotContains(t, joined, "](https://")
	require.Contains(t, joined, "Backup owner: @\u200ball")
	require.Contains(t, joined, "…")
	require.Contains(t, joined, "Questionnaire: Acme Intake, 3/4 answered")

	require.Len(t, questionnaireAttachmentFields(sampleAnswers(), nil), 1, "no card fields: the status only")
}

func TestQuestionnaireThreadMessages_QuoteAndSplit(t *testing.T) {
	q, err := parseQuestionnaire(questionnaireFixture(t, "complete.pdf"), builtinTemplate(t))
	require.NoError(t, err)
	msgs := questionnaireThreadMessages(q)
	require.Len(t, msgs, 1)
	require.Contains(t, msgs[0], "PDF SHA-256: `"+q.PDFSHA256+"`")
	require.Contains(t, msgs[0], "Template SHA-256: `"+q.TemplateSHA256+"`")
	require.Contains(t, msgs[0], "> @\u200bchannel never")
	require.NotContains(t, msgs[0], "](https://evil")
	require.Contains(t, strings.Join(questionnaireThreadMessages(sampleAnswers()), ""), "> _(no answer)_")

	for i := range q.Answers {
		q.Answers[i].Value = strings.Repeat("z", maxQuestionnaireAnswerLen)
	}
	msgs = questionnaireThreadMessages(q)
	require.Greater(t, len(msgs), 1)
	joined := strings.Join(msgs, "\n\n")
	for _, m := range msgs {
		require.LessOrEqual(t, len([]rune(m)), questionnaireThreadPostLen)
	}
	for _, a := range q.Answers {
		require.Contains(t, joined, "**"+escapeMarkdown(a.Label)+"**", "every question is posted")
	}

	// A question with a huge tooltip and an answer of special characters
	// on many lines still makes posts within the limit.
	q.Answers = []questionnaireAnswer{{Field: "data", Label: strings.Repeat("*", 17000), Value: strings.Repeat("*\n", maxQuestionnaireAnswerLen/2)}}
	msgs = questionnaireThreadMessages(q)
	for _, m := range msgs {
		require.LessOrEqual(t, len([]rune(m)), questionnaireThreadPostLen)
	}
	require.Contains(t, msgs[len(msgs)-1], "> \\*", "the answer is posted")
}

// serveRaw sends body as is, for the PDF upload routes.
func serveRaw(p *Plugin, method, path, userID string, body []byte) *httptest.ResponseRecorder {
	r, _ := http.NewRequest(method, path, bytes.NewReader(body))
	if userID != "" {
		r.Header.Set(headerUserID, userID)
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	return w
}

// uploadQuestionnaire posts a PDF to the upload route as u_req.
func uploadQuestionnaire(p *Plugin, pdf []byte) map[string]any {
	w := serveRaw(p, http.MethodPost, routeBotQuestionnaire, "u_req", pdf)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

// cardField is the value of the attachment field titled title, or "".
func cardField(att *model.MessageAttachment, title string) string {
	for _, f := range att.Fields {
		if f.Title == title {
			return f.Value.(string)
		}
	}
	return ""
}

func TestHandleBotQuestionnaireUpload(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	stubBuiltinTemplate(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true})

	var staged []byte
	api.On("KVSetWithOptions", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvQuestionnaireStagePrefix) }), mock.Anything,
		model.PluginKVSetOptions{ExpireInSeconds: questionnaireStageTTL}).
		Run(func(args mock.Arguments) { staged = args.Get(1).([]byte) }).Return(true, nil)

	out := uploadQuestionnaire(p, questionnaireFixture(t, "complete.pdf"))
	require.Nil(t, out["error"])
	require.True(t, model.IsValidId(out["id"].(string)))
	require.EqualValues(t, 4, out["answered"])
	require.EqualValues(t, 4, out["total"])
	var st questionnaireStage
	require.NoError(t, json.Unmarshal(staged, &st))
	require.Equal(t, "u_req", st.UserID)
	require.Equal(t, questionnaireFixture(t, "complete.pdf"), st.PDF)
	// The template version it answered is archived for the audit trail.
	api.AssertCalled(t, "KVSet", kvQuestionnaireTemplateVersionPrefix+sha256Hex(defaultQuestionnairePDF), mock.Anything)

	out = uploadQuestionnaire(p, questionnaireFixture(t, "missing.pdf"))
	require.Contains(t, out["error"], "Answer these")
	require.Len(t, out["missing"], 2)

	// Bigger than the questionnaire limit.
	out = uploadQuestionnaire(p, append([]byte("%PDF-1.7\n"), make([]byte, maxQuestionnaireBytes+10)...))
	require.Contains(t, out["error"], "2 MB or smaller")

	// The upload route's limit doesn't loosen any other route's.
	w := serve(p, http.MethodPost, routeSubmitBotWebapp, "u_req", `{"username":"`+strings.Repeat("a", maxBotSubmitBodyBytes)+`"}`)
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Turned off, and the user has no bot to renew.
	p.setConfiguration(&configuration{})
	api.On("GetUser", "u_req").Return(regularUser(), nil)
	api.On("KVGet", kvBotIndexKeys).Return(nil, nil)
	api.On("KVList", mock.Anything, mock.Anything).Return([]string{}, nil).Maybe()
	out = uploadQuestionnaire(p, questionnaireFixture(t, "complete.pdf"))
	require.Equal(t, botRequestsDisabledMsg, out["error"])
}

func TestHandleBotQuestionnaireUpload_UsesTheUploadedTemplate(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	tmpl, _, err := inspectTemplate(questionnaireFixture(t, "custom_template.pdf"))
	require.NoError(t, err)
	data, err := json.Marshal(tmpl)
	require.NoError(t, err)
	api.On("KVGet", kvQuestionnaireTemplate).Return(data, nil)
	api.On("KVGet", kvQuestionnaireTemplateVersionPrefix+tmpl.SHA256).Return(data, nil)
	api.On("KVSetWithOptions", mock.Anything, mock.Anything, mock.Anything).Return(true, nil)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true})

	out := uploadQuestionnaire(p, questionnaireFixture(t, "custom_complete.pdf"))
	require.Nil(t, out["error"])
	require.EqualValues(t, 4, out["total"])

	out = uploadQuestionnaire(p, questionnaireFixture(t, "complete.pdf"))
	require.Contains(t, out["error"], "isn't the bot questionnaire")
}

func TestHandleBotQuestionnairePDF_Prefills(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	stubBuiltinTemplate(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true})
	team, other := "teamaaaaaaaaaaaaaaaaaaaaaa", "otherteam000000000000000000"
	home, elsewhere := "channelaaaaaaaaaaaaaaaaaaa", "channelbbbbbbbbbbbbbbbbbbb"
	showFullName := true
	api.On("GetConfig").Return(&model.Config{PrivacySettings: model.PrivacySettings{ShowFullName: &showFullName}})
	api.On("GetUser", "u_req").Return(&model.User{Id: "u_req", Username: "reqer", FirstName: "Rae", LastName: "Quinn"}, nil)
	api.On("GetUserByUsername", "pat").Return(&model.User{Id: "backupaaaaaaaaaaaaaaaaaaaa", Username: "pat", FirstName: "Pat", LastName: "Lee"}, nil)
	api.On("GetUserByUsername", "gone").Return(&model.User{Id: "goneaaaaaaaaaaaaaaaaaaaaaa", Username: "gone", DeleteAt: 1}, nil)
	api.On("GetUserByUsername", "ci-bot").Return(&model.User{Id: "botaaaaaaaaaaaaaaaaaaaaaaa", Username: "ci-bot", IsBot: true}, nil)
	api.On("GetTeamMember", team, "u_req").Return(&model.TeamMember{TeamId: team}, nil)
	api.On("GetTeamMember", other, "u_req").Return(nil, model.NewAppError("t", "x", nil, "", http.StatusNotFound))
	api.On("GetTeamMember", team, "backupaaaaaaaaaaaaaaaaaaaa").Return(&model.TeamMember{TeamId: team}, nil)
	api.On("GetUserByUsername", "outsider").Return(&model.User{Id: "outsideraaaaaaaaaaaaaaaaaa", Username: "outsider"}, nil)
	api.On("GetTeamMember", team, "outsideraaaaaaaaaaaaaaaaaa").Return(nil, model.NewAppError("t", "x", nil, "", http.StatusNotFound))
	api.On("GetTeam", team).Return(&model.Team{Id: team, DisplayName: "Ops"}, nil)
	api.On("GetChannel", home).Return(&model.Channel{Id: home, TeamId: team, Name: "builds", DisplayName: "Builds"}, nil)
	api.On("GetChannel", elsewhere).Return(&model.Channel{Id: elsewhere, TeamId: other, Name: "secret", DisplayName: "Secret"}, nil)
	api.On("GetChannelMember", home, "u_req").Return(&model.ChannelMember{}, nil)

	q := "?username=SvcBot&display_name=Service+Bot&purpose=Posts&team_id=" + team + "&channel_id=" + home +
		"&backup_owner=%40pat&token=true&outgoing=true"
	w := serve(p, http.MethodGet, routeBotQuestionnairePDF+q, "u_req", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "application/pdf", w.Header().Get("Content-Type"))
	require.Contains(t, w.Header().Get("Content-Disposition"), "bot-questionnaire-svcbot.pdf")
	f, err := readPDFForm(w.Body.Bytes())
	require.NoError(t, err)
	require.Equal(t, "svcbot", f.Values[qfBotUsername])
	require.Equal(t, "Service Bot", f.Values[qfBotDisplayName])
	require.Equal(t, "Rae Quinn (@reqer)", f.Values[qfRequester])
	require.Equal(t, "Rae Quinn (@reqer)", f.Values[qfOwner])
	require.Equal(t, "Pat Lee (@pat)", f.Values[qfBackupOwner])
	require.Equal(t, "Ops", f.Values[qfHomeTeam])
	require.Equal(t, "Builds (~builds)", f.Values[qfHomeChannel])
	require.Equal(t, mmPrivilegeLabel(mmPrivilegeMemberUserOnly), f.Values[qfMattermostRole])
	require.Equal(t, "Bot account, access token, outgoing webhook", f.Values[qfIntegrationType])

	// Nothing the requester couldn't pick is named: a team they aren't
	// in, a channel of another team, a deactivated backup owner.
	w = serve(p, http.MethodGet, routeBotQuestionnairePDF+"?team_id="+other+"&channel_id="+elsewhere+"&backup_owner=gone", "u_req", "")
	require.Equal(t, http.StatusOK, w.Code)
	f, err = readPDFForm(w.Body.Bytes())
	require.NoError(t, err)
	require.Empty(t, f.Values[qfHomeTeam])
	require.Empty(t, f.Values[qfHomeChannel])
	require.Empty(t, f.Values[qfBackupOwner])
	require.Equal(t, "Bot account", f.Values[qfIntegrationType])
	w = serve(p, http.MethodGet, routeBotQuestionnairePDF+"?team_id="+team+"&channel_id="+elsewhere, "u_req", "")
	f, err = readPDFForm(w.Body.Bytes())
	require.NoError(t, err)
	require.Equal(t, "Ops", f.Values[qfHomeTeam])
	require.Empty(t, f.Values[qfHomeChannel], "a channel must belong to the home team")
	w = serve(p, http.MethodGet, routeBotQuestionnairePDF+"?team_id="+team+"&backup_owner=ci-bot", "u_req", "")
	f, err = readPDFForm(w.Body.Bytes())
	require.NoError(t, err)
	require.Empty(t, f.Values[qfBackupOwner], "a bot can't be a backup owner")
	// A backup owner is named only when they're on the home team, so the
	// link can't confirm that any other username exists.
	w = serve(p, http.MethodGet, routeBotQuestionnairePDF+"?team_id="+team+"&backup_owner=outsider", "u_req", "")
	f, err = readPDFForm(w.Body.Bytes())
	require.NoError(t, err)
	require.Empty(t, f.Values[qfBackupOwner], "a backup owner off the home team isn't named")
	w = serve(p, http.MethodGet, routeBotQuestionnairePDF+"?backup_owner=pat", "u_req", "")
	f, err = readPDFForm(w.Body.Bytes())
	require.NoError(t, err)
	require.Empty(t, f.Values[qfBackupOwner], "no home team, no backup owner")
	showFullName = false
	w = serve(p, http.MethodGet, routeBotQuestionnairePDF+"?team_id="+team+"&backup_owner=pat", "u_req", "")
	f, err = readPDFForm(w.Body.Bytes())
	require.NoError(t, err)
	require.Equal(t, "@pat", f.Values[qfBackupOwner], "full names follow ShowFullName")

	w = serve(p, http.MethodGet, routeBotQuestionnairePDF+"?username=no%20spaces", "u_req", "")
	require.Equal(t, http.StatusBadRequest, w.Code)
	w = serve(p, http.MethodPost, routeBotQuestionnairePDF, "u_req", "")
	require.Equal(t, http.StatusMethodNotAllowed, w.Code)
}

func TestHandleQuestionnaireTemplate_AdminOnly(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	api.On("GetUser", "u_member").Return(&model.User{Id: "u_member", Roles: "system_user"}, nil)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{})
	for _, route := range []string{routeQuestionnaireTemplate, routeQuestionnaireTemplatePDF} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			w := serveRaw(p, method, route, "u_member", questionnaireFixture(t, "custom_template.pdf"))
			require.Equal(t, http.StatusForbidden, w.Code, "%s %s", method, route)
		}
		require.Equal(t, http.StatusUnauthorized, serveRaw(p, http.MethodGet, route, "", nil).Code)
	}
	api.AssertNotCalled(t, "KVSet", mock.Anything, mock.Anything)
}

func TestHandleQuestionnaireTemplate_UploadResetAndAudit(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetUser", "u_admin").Return(&model.User{Id: "u_admin", Username: "admin", Roles: "system_admin system_user"}, nil)
	kv := map[string][]byte{}
	api.On("KVGet", mock.Anything).Return(func(k string) []byte { return kv[k] }, nil)
	api.On("KVSet", mock.Anything, mock.Anything).Run(func(args mock.Arguments) { kv[args.String(0)] = args.Get(1).([]byte) }).Return(nil)
	api.On("KVCompareAndSet", mock.Anything, mock.Anything, mock.Anything).Return(func(k string, old, next []byte) bool {
		if !bytes.Equal(kv[k], old) {
			return false
		}
		kv[k] = next
		return true
	}, nil)
	api.On("KVDelete", kvQuestionnaireTemplate).Run(func(mock.Arguments) { delete(kv, kvQuestionnaireTemplate) }).Return(nil)
	// After the CAS fake: stubLogs answers every other CAS with true.
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{BotQuestionnaireCardFields: "reason, data"})
	events := captureAudit(p)

	// Before any upload: the built-in template.
	var preview templatePreview
	w := serveRaw(p, http.MethodGet, routeQuestionnaireTemplate, "u_admin", nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &preview))
	require.False(t, preview.Custom)
	require.Equal(t, defaultQuestionnaireName, preview.Name)
	require.Contains(t, strings.Join(preview.Warnings, "\n"), "Card field reason isn't a question")

	// Refused uploads change nothing.
	w = serveRaw(p, http.MethodPost, routeQuestionnaireTemplate, "u_admin", questionnaireFixture(t, "flattened.pdf"))
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &preview))
	require.Contains(t, preview.Error, "no fillable fields")
	require.Empty(t, kv)
	require.Empty(t, *events)

	// Upload a custom one.
	custom := questionnaireFixture(t, "custom_template.pdf")
	w = serveRaw(p, http.MethodPost, routeQuestionnaireTemplate, "u_admin", custom)
	require.Equal(t, http.StatusOK, w.Code)
	preview = templatePreview{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &preview))
	require.Empty(t, preview.Error)
	require.True(t, preview.Custom)
	require.Equal(t, "Acme Bot Intake", preview.Name)
	require.Equal(t, sha256Hex(custom), preview.SHA256)
	require.Equal(t, []string{"reason", "agree_policy", "env", "notes"}, fieldNames(preview.Questions))
	require.Equal(t, []string{qfBotUsername, qfPurpose}, preview.Prefilled)
	require.Contains(t, strings.Join(preview.Warnings, "\n"), "Card field data isn't a question")
	require.Len(t, preview.History, 1)
	require.Equal(t, "uploaded", preview.History[0].Action)
	require.Equal(t, "admin", preview.History[0].ActorName)
	require.NotNil(t, kv[kvQuestionnaireTemplateVersionPrefix+sha256Hex(custom)], "every version is archived")

	active, err := p.activeQuestionnaireTemplate()
	require.NoError(t, err)
	require.True(t, active.Custom)
	require.Equal(t, sha256Hex(custom), active.SHA256)

	require.Len(t, *events, 1)
	e := (*events)[0]
	require.Equal(t, eventQuestionnaireTemplateChanged, e.Event)
	require.Equal(t, "u_admin", e.ActorID)
	require.Equal(t, sha256Hex(custom), e.Detail["template_sha256"])
	require.Equal(t, sha256Hex(defaultQuestionnairePDF), e.Detail["previous_template_sha256"])
	require.Equal(t, 4, e.Detail["questions"])
	require.Equal(t, 3, e.Detail["required"])
	require.Contains(t, e.Note, `@admin replaced the bot questionnaire template with "Acme Bot Intake"`)

	// Download it, and any version by hash.
	w = serveRaw(p, http.MethodGet, routeQuestionnaireTemplatePDF, "u_admin", nil)
	require.Equal(t, custom, w.Body.Bytes())
	w = serveRaw(p, http.MethodGet, routeQuestionnaireTemplatePDF+"?builtin=true", "u_admin", nil)
	require.Equal(t, defaultQuestionnairePDF, w.Body.Bytes())
	w = serveRaw(p, http.MethodGet, routeQuestionnaireTemplatePDF+"?sha256="+sha256Hex(custom), "u_admin", nil)
	require.Equal(t, custom, w.Body.Bytes())
	w = serveRaw(p, http.MethodGet, routeQuestionnaireTemplatePDF+"?sha256="+strings.Repeat("0", 64), "u_admin", nil)
	require.Equal(t, http.StatusNotFound, w.Code)
	w = serveRaw(p, http.MethodGet, routeQuestionnaireTemplatePDF+"?sha256=../../x", "u_admin", nil)
	require.Equal(t, http.StatusNotFound, w.Code)

	// Reset.
	w = serveRaw(p, http.MethodDelete, routeQuestionnaireTemplate, "u_admin", nil)
	require.Equal(t, http.StatusOK, w.Code)
	preview = templatePreview{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &preview))
	require.False(t, preview.Custom)
	require.Len(t, preview.History, 2)
	require.Equal(t, "reset", preview.History[1].Action)
	require.Len(t, *events, 2)
	require.Equal(t, eventQuestionnaireTemplateReset, (*events)[1].Event)
	require.Equal(t, sha256Hex(custom), (*events)[1].Detail["previous_template_sha256"])
	require.NotNil(t, kv[kvQuestionnaireTemplateVersionPrefix+sha256Hex(custom)], "a reset keeps the archived version")
}

// stubStagedQuestionnaire stores fixture as owner's staged questionnaire
// id, under the key u_req's submit reads. It returns the answers, the
// stored stage and the fixture's bytes, which the stage holds.
func stubStagedQuestionnaire(t *testing.T, api *plugintest.API, id, owner, fixture string) (*questionnaireAnswers, []byte, []byte) {
	t.Helper()
	pdf := questionnaireFixture(t, fixture)
	q, err := parseQuestionnaire(pdf, builtinTemplate(t))
	require.NoError(t, err)
	data, err := json.Marshal(questionnaireStage{ID: id, UserID: owner, Answers: q, PDF: pdf})
	require.NoError(t, err)
	api.On("KVGet", kvQuestionnaireStagePrefix+"u_req").Return(data, nil)
	return q, data, pdf
}

func TestSubmitBotRequest_Questionnaire(t *testing.T) {
	stageID := model.NewId()
	cfg := func(required bool) *configuration {
		return &configuration{
			TwoStepApproverMode: twoStepModeSystemAdmin, ApprovalTeam: "appteam", AllowBotTokenRequests: true,
			BotQuestionnaireRequired: required, BotQuestionnaireCardFields: "integration_endpoint, data",
		}
	}

	t.Run("required and missing", func(t *testing.T) {
		api := &plugintest.API{}
		stubNamesFree(api)
		stubLogs(api)
		p := newTestPlugin(api)
		p.setConfiguration(cfg(true))
		_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot"}))
		require.EqualError(t, err, botQuestionnaireRequiredMsg)
	})

	t.Run("optional and missing", func(t *testing.T) {
		api := &plugintest.API{}
		stored := stubBotSubmit(t, api)
		p := newTestPlugin(api)
		p.setConfiguration(cfg(false))
		_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot"}))
		require.NoError(t, err)
		require.Nil(t, stored.Questionnaire)
	})

	for _, tc := range []struct{ name, owner, fixture, wantErr string }{
		{"someone else's", "u_other", "complete.pdf", questionnaireStaleMsg},
		{"for another bot", "u_req", "other_username.pdf", "is for @otherbot, but this request is for @svcbot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &plugintest.API{}
			stubNamesFree(api)
			stubLogs(api)
			p := newTestPlugin(api)
			p.setConfiguration(cfg(true))
			stubStagedQuestionnaire(t, api, stageID, tc.owner, tc.fixture)
			stubBuiltinTemplate(api)
			_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot", QuestionnaireID: stageID}))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}

	t.Run("replaced by a newer upload", func(t *testing.T) {
		api := &plugintest.API{}
		stubNamesFree(api)
		stubLogs(api)
		p := newTestPlugin(api)
		p.setConfiguration(cfg(true))
		stubStagedQuestionnaire(t, api, model.NewId(), "u_req", "complete.pdf")
		_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot", QuestionnaireID: stageID}))
		require.EqualError(t, err, questionnaireStaleMsg)
	})

	t.Run("template changed since the upload", func(t *testing.T) {
		// Held against the built-in template; an admin has since activated
		// a custom one with other questions.
		api := &plugintest.API{}
		stubNamesFree(api)
		stubLogs(api)
		p := newTestPlugin(api)
		p.setConfiguration(cfg(true))
		stubStagedQuestionnaire(t, api, stageID, "u_req", "complete.pdf")
		custom, err := inspectTemplateForTest(t, questionnaireFixture(t, "custom_template.pdf"))
		require.NoError(t, err)
		api.On("KVGet", kvQuestionnaireTemplate).Return(custom, nil)
		_, err = p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot", QuestionnaireID: stageID}))
		require.EqualError(t, err, questionnaireChangedMsg)
	})

	t.Run("expired", func(t *testing.T) {
		api := &plugintest.API{}
		stubNamesFree(api)
		stubLogs(api)
		p := newTestPlugin(api)
		p.setConfiguration(cfg(true))
		api.On("KVGet", kvQuestionnaireStagePrefix+"u_req").Return(nil, nil)
		_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot", QuestionnaireID: stageID}))
		require.EqualError(t, err, questionnaireStaleMsg)
		_, err = p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot", QuestionnaireID: "../x"}))
		require.EqualError(t, err, questionnaireStaleMsg)
	})

	type attached struct {
		stored, final *botRequest
		reply, card   *model.Post
		events        *[]auditEntry
		q             *questionnaireAnswers
		uploaded      []byte
		api           *plugintest.API
	}
	attach := func(t *testing.T, uploadFails bool) attached {
		var a attached
		api := &plugintest.API{}
		a.api = api
		var staged, pdf []byte
		a.q, staged, pdf = stubStagedQuestionnaire(t, api, stageID, "u_req", "complete.pdf")
		stubBuiltinTemplate(api)
		api.On("KVGet", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvApprovalCardsPrefix) })).Return([]byte(`["post-1"]`), nil)
		api.On("GetPost", "post-1").Return(&model.Post{Id: "post-1", ChannelId: "bots-ch"}, nil)
		upload := api.On("UploadFile", pdf, "bots-ch", "bot-questionnaire-svcbot.pdf").Run(func(args mock.Arguments) { a.uploaded = args.Get(0).([]byte) })
		if uploadFails {
			upload.Return(nil, model.NewAppError("t", "x", nil, "", http.StatusInternalServerError))
		} else {
			upload.Return(&model.FileInfo{Id: "file-1"}, nil)
		}
		api.On("CreatePost", mock.MatchedBy(func(post *model.Post) bool { return post.RootId == "post-1" })).
			Run(func(args mock.Arguments) { a.reply = args.Get(0).(*model.Post) }).Return(&model.Post{Id: "reply-1"}, nil)
		api.On("KVCompareAndDelete", kvQuestionnaireStagePrefix+"u_req", staged).Return(true, nil)
		// A copy is kept before the card goes out, and removed once the
		// PDF is in the thread and its file ID is stored, so a final
		// approval never sees neither.
		isKept := mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvQuestionnaireUnpostedPrefix) })
		api.On("KVSet", isKept, pdf).Return(nil).Once()
		if !uploadFails {
			api.On("KVDelete", isKept).Run(func(mock.Arguments) {
				require.Equal(t, "file-1", a.final.QuestionnaireFileID, "the file ID is stored before the kept copy goes")
			}).Return(nil).Once()
		}
		api.On("CreatePost", mock.MatchedBy(func(post *model.Post) bool { return post.ChannelId == "bots-ch" && post.RootId == "" })).
			Run(func(args mock.Arguments) { a.card = args.Get(0).(*model.Post) }).Return(&model.Post{Id: "post-1"}, nil)
		// persistTicketPosts saves the record again with its posts and the
		// questionnaire's file.
		a.final = &botRequest{}
		api.On("KVCompareAndSet", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvBotRequestPrefix) }), mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) { require.NoError(t, json.Unmarshal(args.Get(2).([]byte), a.final)) }).Return(true, nil)
		a.stored = stubBotSubmit(t, api)
		p := newTestPlugin(api)
		p.setConfiguration(cfg(true))
		a.events = captureAudit(p)

		_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot", QuestionnaireID: stageID}))
		require.NoError(t, err)
		api.AssertCalled(t, "KVCompareAndDelete", kvQuestionnaireStagePrefix+"u_req", staged)
		api.AssertCalled(t, "KVSet", isKept, pdf)
		return a
	}
	find := func(events []auditEntry, event string) *auditEntry {
		for i := range events {
			if events[i].Event == event {
				return &events[i]
			}
		}
		return nil
	}

	t.Run("attached", func(t *testing.T) {
		a := attach(t, false)
		q := a.q

		require.NotNil(t, a.stored.Questionnaire)
		require.Equal(t, q.PDFSHA256, a.stored.Questionnaire.PDFSHA256)
		require.Equal(t, "file-1", a.final.QuestionnaireFileID)
		require.Equal(t, "reply-1", a.final.QuestionnairePostID)
		require.NotNil(t, a.reply)
		require.Equal(t, []string{"file-1"}, []string(a.reply.FileIds))
		require.Contains(t, a.reply.Message, "Bot Request Questionnaire, 4/4 answered")
		require.NotNil(t, a.card)
		card := a.card.Attachments()[0]
		require.Contains(t, cardField(card, "Questionnaire"), "Bot Request Questionnaire, 4/4 answered")
		require.Equal(t, "@backup", cardField(card, "Backup owner"))
		require.Equal(t, markdownHTTPSLink("https://ci.example/hooks/mm"), cardField(card, "Integration endpoint"))
		require.Equal(t, "Cloud VM / Kubernetes", cardField(card, "Runs from"))
		require.Equal(t, hostingCloudOrK8s, a.final.HostingEnv, "a known hosting answer keeps its code")
		require.Equal(t, "https://docs.example/arch", a.final.ArchitectureURL)
		require.Equal(t, testBackupOwnerID, a.final.BackupOwnerUserID)
		require.Contains(t, fieldValues(card), "Build status only")

		submitted := find(*a.events, eventSubmitted)
		require.NotNil(t, submitted)
		require.Equal(t, q.PDFSHA256, submitted.Detail["questionnaire_pdf_sha256"])
		require.Equal(t, q.TemplateSHA256, submitted.Detail["questionnaire_template_sha256"])
		require.Equal(t, q.Fingerprint, submitted.Detail["questionnaire_template_fingerprint"])
		require.Equal(t, 4, submitted.Detail["questionnaire_answered"])
		require.Contains(t, submitted.Note, "attached the bot questionnaire (Bot Request Questionnaire, 4/4 answered, sha256 "+q.PDFSHA256[:8]+")")

		att := find(*a.events, eventQuestionnaireAttached)
		require.NotNil(t, att, "the attach step is in the request's history")
		require.Equal(t, a.stored.ID, att.RequestID)
		require.Equal(t, "file-1", att.Detail["file_id"])
		require.Equal(t, "reply-1", att.Detail["post_id"])
		require.Equal(t, q.PDFSHA256, att.Detail["pdf_sha256"])
		require.Equal(t, sha256Hex(a.uploaded), att.Detail["pdf_sha256"], "the audit names the bytes posted")
		require.Nil(t, att.Detail["pdf_kv_key"])
		require.Nil(t, find(*a.events, eventQuestionnaireAttachFailed))
		a.api.AssertCalled(t, "KVDelete", kvQuestionnaireUnpostedPrefix+a.stored.ID)
	})

	t.Run("attach fails", func(t *testing.T) {
		a := attach(t, true)
		require.Empty(t, a.final.QuestionnaireFileID)
		require.Equal(t, "reply-1", a.final.QuestionnairePostID, "the answers are still posted")
		require.Empty(t, a.reply.FileIds)
		require.Nil(t, find(*a.events, eventQuestionnaireAttached))
		failed := find(*a.events, eventQuestionnaireAttachFailed)
		require.NotNil(t, failed)
		require.Contains(t, failed.Note, "could not upload the PDF to channel bots-ch")
		require.Equal(t, kvQuestionnaireUnpostedPrefix+a.final.ID, failed.Detail["pdf_kv_key"], "the PDF reached no thread, so it is kept")
		require.True(t, auditEventSpecs[eventQuestionnaireAttachFailed].failed)
		a.api.AssertNotCalled(t, "KVDelete", kvQuestionnaireUnpostedPrefix+a.final.ID)
	})

	t.Run("copy can't be kept", func(t *testing.T) {
		// Nothing is sent and the held upload stays, so the requester can
		// submit again.
		api := &plugintest.API{}
		_, _, pdf := stubStagedQuestionnaire(t, api, stageID, "u_req", "complete.pdf")
		stubBuiltinTemplate(api)
		api.On("KVSet", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvQuestionnaireUnpostedPrefix) }), pdf).
			Return(model.NewAppError("t", "x", nil, "", http.StatusInternalServerError))
		// The request already stored is cleaned up.
		api.On("KVDelete", mock.Anything).Return(nil).Maybe()
		stubBotSubmit(t, api)
		p := newTestPlugin(api)
		p.setConfiguration(cfg(true))
		_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot", QuestionnaireID: stageID}))
		require.EqualError(t, err, "Could not save the attached questionnaire; try again.")
		api.AssertNotCalled(t, "UploadFile", mock.Anything, mock.Anything, mock.Anything)
		api.AssertNotCalled(t, "KVCompareAndDelete", kvQuestionnaireStagePrefix+"u_req", mock.Anything)
	})

	t.Run("another submit took the upload first", func(t *testing.T) {
		// Two submits with the same upload: only the one that claims it
		// sends a request.
		api := &plugintest.API{}
		_, staged, pdf := stubStagedQuestionnaire(t, api, stageID, "u_req", "complete.pdf")
		stubBuiltinTemplate(api)
		isKept := mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvQuestionnaireUnpostedPrefix) })
		api.On("KVSet", isKept, pdf).Return(nil).Once()
		api.On("KVCompareAndDelete", kvQuestionnaireStagePrefix+"u_req", staged).Return(false, nil)
		api.On("KVDelete", mock.Anything).Return(nil).Maybe()
		stubBotSubmit(t, api)
		p := newTestPlugin(api)
		p.setConfiguration(cfg(true))
		_, err := p.submitBotRequest("u_req", declared(botRequestInput{Username: "svcbot", DisplayName: "Service Bot", QuestionnaireID: stageID}))
		require.EqualError(t, err, questionnaireStaleMsg)
		api.AssertNotCalled(t, "UploadFile", mock.Anything, mock.Anything, mock.Anything)
		api.AssertNotCalled(t, "CreatePost", mock.Anything)
		api.AssertCalled(t, "KVDelete", isKept)
	})
}

func TestSecurityCell_Questionnaire(t *testing.T) {
	require.Equal(t, "not attached", securityCell(inventoryRow{}, "Questionnaire"))
	require.Empty(t, securityCell(inventoryRow{}, "Questionnaire answers"))

	q := sampleAnswers()
	r := inventoryRow{Questionnaire: q, QuestionnaireSummary: inventoryQuestionnaireSummary(q, []string{"backup_owner", "notes", "absent"})}
	require.Equal(t, "Acme Intake, 3/4 answered", securityCell(r, "Questionnaire"))
	require.Equal(t, "Backup owner: @all\nNotes: ", securityCell(r, "Questionnaire answers"))
	for _, col := range []string{"Questionnaire", "Questionnaire answers"} {
		require.Contains(t, securityColumns(true), col)
		require.NotContains(t, securityColumns(false), col)
	}
}

func TestExerciseQuestionnaire_AnswersTheActiveTemplate(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	stubBuiltinTemplate(api)
	p := newTestPlugin(api)
	q := p.exerciseQuestionnaire()
	require.NotNil(t, q)
	require.Empty(t, q.missing())
	data, _ := q.value("data")
	require.Contains(t, data.Value, "Build status only")
	require.Equal(t, sha256Hex(defaultQuestionnairePDF), q.TemplateSHA256)
}

func TestBotRequestSlash_RefusesWhileQuestionnaireRequired(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	api.On("GetConfig").Return(&model.Config{ServiceSettings: model.ServiceSettings{SiteURL: model.NewPointer("https://mm.example")}}).Maybe()
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true, BotQuestionnaireRequired: true})

	resp, appErr := p.ExecuteCommand(nil, commandArgs("bot svcbot Service Bot"))
	require.Nil(t, appErr)
	require.Contains(t, resp.Text, "slash command can't attach")
	require.Contains(t, resp.Text, "https://mm.example/plugins/"+manifest.Id+routeBotQuestionnairePDF)

	resp, appErr = p.ExecuteCommand(nil, commandArgs("bot"))
	require.Nil(t, appErr)
	require.Contains(t, resp.Text, "slash command can't attach")
	api.AssertNotCalled(t, "OpenInteractiveDialog", mock.Anything)
}

// The template authoring guide is how people outside the plugin learn the
// reserved field names, so it must name every one and every hosting option.
func TestQuestionnaireTemplateGuide_ListsReservedFields(t *testing.T) {
	data, err := os.ReadFile("../docs/BOT_QUESTIONNAIRE_TEMPLATES.md")
	require.NoError(t, err)
	guide := string(data)
	for _, f := range questionnairePrefillFields {
		require.Contains(t, guide, "`"+f+"`", "guide is missing reserved field %s", f)
	}
	require.Contains(t, guide, "`"+questionnaireUnset+"`")
	for _, label := range validHostingEnvs {
		require.Contains(t, guide, "`"+label+"`", "guide is missing hosting option %s", label)
	}
}

func TestWithPDFTimeout_Queue(t *testing.T) {
	wait := pdfQueueWait
	t.Cleanup(func() { pdfQueueWait = wait })
	read := func() (int, error) { return withPDFTimeout(func(context.Context) (int, error) { return 1, nil }) }
	fill := func(ch chan struct{}, n int) {
		for range n {
			ch <- struct{}{}
		}
	}
	drain := func(ch chan struct{}, n int) {
		for range n {
			<-ch
		}
	}

	// Each subtest gives back the places it took in cleanup, so a failed
	// assertion can't leave the next one a full pool.
	t.Run("waits in line for a slot", func(t *testing.T) {
		pdfQueueWait = 5 * time.Second
		fill(pdfSlots, cap(pdfSlots))
		fill(pdfQueue, cap(pdfSlots))
		freed := make(chan struct{})
		t.Cleanup(func() {
			<-freed
			drain(pdfSlots, cap(pdfSlots)-1)
			drain(pdfQueue, cap(pdfSlots)-1)
		})
		go func() {
			defer close(freed)
			time.Sleep(50 * time.Millisecond)
			drain(pdfSlots, 1)
			drain(pdfQueue, 1)
		}()
		v, err := read()
		require.NoError(t, err)
		require.Equal(t, 1, v)
	})

	t.Run("refused when the wait runs out", func(t *testing.T) {
		pdfQueueWait = 20 * time.Millisecond
		fill(pdfSlots, cap(pdfSlots))
		t.Cleanup(func() { drain(pdfSlots, cap(pdfSlots)) })
		_, err := read()
		require.ErrorIs(t, err, errPDFBusy)
		var qe *questionnaireError
		require.ErrorAs(t, pdfReadError(nil, err, false), &qe)
		require.Equal(t, pdfBusyMsg, qe.msg)
	})

	t.Run("refused at once when the queue is full", func(t *testing.T) {
		pdfQueueWait = 5 * time.Second
		fill(pdfQueue, cap(pdfQueue))
		t.Cleanup(func() { drain(pdfQueue, cap(pdfQueue)) })
		start := time.Now()
		_, err := read()
		require.ErrorIs(t, err, errPDFBusy)
		require.Less(t, time.Since(start), time.Second)
	})

	require.Empty(t, pdfSlots, "every read gave its slot back")
	require.Empty(t, pdfQueue, "and its place in the queue")
}

func TestPDFConf_TightLimits(t *testing.T) {
	l := pdfConf().Limits
	require.EqualValues(t, maxQuestionnaireBytes, l.MaxInputBytes)
	require.LessOrEqual(t, l.MaxDecodeBytes, int64(16<<20))
	require.LessOrEqual(t, l.MaxStreamBytes, int64(8<<20))
	require.LessOrEqual(t, l.MaxObjectCount, 100_000)
}

func TestAppendTemplateHistory_RetriesWhenAnotherNodeWrote(t *testing.T) {
	api := &plugintest.API{}
	kv := map[string][]byte{}
	api.On("KVGet", kvQuestionnaireTemplateHistory).Return(func(string) []byte { return kv[kvQuestionnaireTemplateHistory] }, nil)
	first := true
	api.On("KVCompareAndSet", kvQuestionnaireTemplateHistory, mock.Anything, mock.Anything).Return(func(k string, old, next []byte) bool {
		if first {
			// Another admin's change lands between our read and write.
			first = false
			kv[k] = []byte(`[{"action":"upload","name":"Theirs"}]`)
			return false
		}
		if !bytes.Equal(kv[k], old) {
			return false
		}
		kv[k] = next
		return true
	}, nil)
	// After the CAS fake: stubLogs answers every other CAS with true.
	stubLogs(api)
	p := newTestPlugin(api)
	p.appendTemplateHistory(templateChange{Action: "upload", Name: "Ours"})
	var history []templateChange
	require.NoError(t, json.Unmarshal(kv[kvQuestionnaireTemplateHistory], &history))
	require.Len(t, history, 2)
	require.Equal(t, "Theirs", history[0].Name)
	require.Equal(t, "Ours", history[1].Name)
}

func TestTemplateName_IsInertInAuditNotes(t *testing.T) {
	api := &plugintest.API{}
	kv := map[string][]byte{}
	api.On("KVGet", mock.Anything).Return(func(k string) []byte { return kv[k] }, nil)
	api.On("KVCompareAndSet", mock.Anything, mock.Anything, mock.Anything).Return(func(k string, _, next []byte) bool { kv[k] = next; return true }, nil)
	// After the CAS fake: stubLogs answers every other CAS with true.
	stubLogs(api)
	p := newTestPlugin(api)
	events := captureAudit(p)
	tmpl := builtinTemplate(t)
	tmpl.Name = "@channel [Approve here](https://evil.example)"
	p.recordTemplateChange(&model.User{Id: "u_admin", Username: "admin"}, "upload", tmpl, nil)
	require.Len(t, *events, 1)
	note := (*events)[0].Note
	require.NotContains(t, note, "@channel")
	require.NotContains(t, note, "](https://")
}

// Opening at the first page is an ordinary action, not active content.
func TestParseQuestionnaire_HarmlessOpenActionIsAccepted(t *testing.T) {
	q, err := parseQuestionnaire(questionnaireFixture(t, "goto_open.pdf"), builtinTemplate(t))
	require.NoError(t, err)
	answered, total := q.answered()
	require.Equal(t, total, answered)
}

// The link questions must be plain https addresses, as the bot form required
// before they moved into the questionnaire.
func TestParseQuestionnaire_URLAnswers(t *testing.T) {
	tmpl := builtinTemplate(t)
	answered := func(endpoint, arch string) []byte {
		pdf, err := fillQuestionnaire(tmpl, map[string]string{
			qfBotUsername: "svcbot", qfIntegrationEndpoint: endpoint, qfArchitectureLink: arch,
			"data": "Build status", qfHosting: "Cloud VM / Kubernetes",
		})
		require.NoError(t, err)
		return pdf
	}

	q, err := parseQuestionnaire(answered("https://ci.example/hooks/mm", ""), tmpl)
	require.NoError(t, err, "a blank optional architecture link is fine")
	endpoint, _ := q.value(qfIntegrationEndpoint)
	require.Equal(t, "https://ci.example/hooks/mm", endpoint.Value)

	for name, tc := range map[string]struct{ endpoint, arch, want string }{
		"http endpoint":           {"http://ci.example/hooks", "", "must use https://"},
		"javascript endpoint":     {"javascript:alert(1)", "", "not a script or data URL"},
		"data endpoint":           {"data:text/html,hi", "", "not a script or data URL"},
		"file endpoint":           {"file:///etc/passwd", "", "not a script or data URL"},
		"credentials in endpoint": {"https://user:pw@ci.example/hooks", "", "must not include credentials"},
		"not a URL":               {"our CI server", "", "must start with https://"},
		"http architecture link":  {"https://ci.example/hooks", "http://wiki.example/design", "must use https://"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseQuestionnaire(answered(tc.endpoint, tc.arch), tmpl)
			var qe *questionnaireError
			require.ErrorAs(t, err, &qe)
			require.Contains(t, qe.msg, tc.want)
			require.Contains(t, qe.msg, "The answer to ")
			require.Contains(t, qe.msg, "attach the questionnaire again")
		})
	}
}

// A questionnaire staged before the URL rule never puts a bad link on the
// request.
func TestFillFromQuestionnaire_DropsUnsafeURLs(t *testing.T) {
	req := &botRequest{Questionnaire: &questionnaireAnswers{Answers: []questionnaireAnswer{
		{Field: qfIntegrationEndpoint, Value: "http://ci.example/hooks"},
		{Field: qfArchitectureLink, Value: " https://wiki.example/design "},
	}}}
	req.fillFromQuestionnaire()
	require.Empty(t, req.IntegrationURL)
	require.Equal(t, "https://wiki.example/design", req.ArchitectureURL)

	req.Questionnaire.Answers[0].Value = "https://user:pw@ci.example/hooks"
	req.Questionnaire.Answers[1].Value = "javascript:alert(1)"
	req.IntegrationURL, req.ArchitectureURL = "", ""
	req.fillFromQuestionnaire()
	require.Empty(t, req.IntegrationURL)
	require.Empty(t, req.ArchitectureURL)
}

// The file and post recorded are the first reply that carries the PDF, not
// an earlier reply whose upload failed.
func TestAttachQuestionnaire_RecordsTheReplyWithThePDF(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	p := newTestPlugin(api)
	events := captureAudit(p)
	pdf := questionnaireFixture(t, "complete.pdf")
	q, err := parseQuestionnaire(pdf, builtinTemplate(t))
	require.NoError(t, err)
	req := &botRequest{ID: "req1", Username: "svcbot", RequesterID: "u_req", Questionnaire: q}

	api.On("KVGet", kvApprovalCardsPrefix+"req1").Return([]byte(`["card-a","card-b"]`), nil)
	api.On("GetPost", "card-a").Return(&model.Post{Id: "card-a", ChannelId: "ch-a"}, nil)
	api.On("GetPost", "card-b").Return(&model.Post{Id: "card-b", ChannelId: "ch-b"}, nil)
	api.On("UploadFile", pdf, "ch-a", mock.Anything).Return(nil, model.NewAppError("t", "x", nil, "", http.StatusInternalServerError))
	api.On("UploadFile", pdf, "ch-b", mock.Anything).Return(&model.FileInfo{Id: "file-b"}, nil)
	api.On("CreatePost", mock.MatchedBy(func(post *model.Post) bool { return post.RootId == "card-a" })).Return(&model.Post{Id: "reply-a"}, nil)
	api.On("CreatePost", mock.MatchedBy(func(post *model.Post) bool { return post.RootId == "card-b" })).Return(&model.Post{Id: "reply-b"}, nil)

	fileID, postID := p.attachQuestionnaire(req, pdf)
	require.Equal(t, "file-b", fileID)
	require.Equal(t, "reply-b", postID)
	require.Len(t, *events, 1)
	require.Equal(t, eventQuestionnaireAttachFailed, (*events)[0].Event, "one thread didn't get the PDF")
	require.Equal(t, "file-b", (*events)[0].Detail["file_id"])
	require.Equal(t, "reply-b", (*events)[0].Detail["post_id"])
	require.Nil(t, (*events)[0].Detail["pdf_kv_key"], "a thread has the PDF, so the kept copy goes")
	api.AssertNotCalled(t, "KVDelete", kvQuestionnaireUnpostedPrefix+"req1", "the submit drops the copy once the file ID is stored")
}

// A type stored as a separate object is followed, as a PDF reader would, and
// one that points nowhere is refused.
func TestFindActiveContent_FollowsIndirectTypeNames(t *testing.T) {
	table := func(objs map[int]types.Object) *pdfmodel.XRefTable {
		x := &pdfmodel.XRefTable{Table: map[int]*pdfmodel.XRefTableEntry{}}
		for nr, o := range objs {
			x.Table[nr] = &pdfmodel.XRefTableEntry{Object: o}
		}
		return x
	}
	ref := func(nr int) types.IndirectRef { return *types.NewIndirectRef(nr, 0) }
	kinds := func(err error) []string {
		var ae *activeContentError
		if !errors.As(err, &ae) {
			return nil
		}
		return ae.kinds
	}

	// /OpenAction << /S 2 0 R /F (calc.exe) >>, with object 2 the name /Launch.
	err := findActiveContent(table(map[int]types.Object{
		1: types.Dict{"OpenAction": types.Dict{"S": ref(2), "F": types.StringLiteral("calc.exe")}},
		2: types.Name("Launch"),
	}))
	require.Equal(t, []string{activeActions}, kinds(err))

	err = findActiveContent(table(map[int]types.Object{
		1: types.Dict{"Annots": types.Array{types.Dict{"Subtype": ref(2)}}},
		2: types.Name("FileAttachment"),
	}))
	require.Equal(t, []string{activeAttachments}, kinds(err))

	err = findActiveContent(table(map[int]types.Object{
		1: types.Dict{"Type": ref(2)},
		2: types.Name("EmbeddedFile"),
	}))
	require.Equal(t, []string{activeAttachments}, kinds(err))

	// A chain of references to a name is followed too.
	err = findActiveContent(table(map[int]types.Object{
		1: types.Dict{"AA": types.Dict{"O": types.Dict{"S": ref(2)}}},
		2: ref(3),
		3: types.Name("JavaScript"),
	}))
	require.Equal(t, []string{activeScripts}, kinds(err))

	// A type that points at a missing object can't be checked.
	err = findActiveContent(table(map[int]types.Object{
		1: types.Dict{"OpenAction": types.Dict{"S": ref(9)}},
	}))
	require.Equal(t, []string{activeUnresolved}, kinds(err))

	// Going to a page inside the same PDF is fine.
	require.NoError(t, findActiveContent(table(map[int]types.Object{
		1: types.Dict{"OpenAction": types.Dict{"S": ref(2), "D": types.Array{}}},
		2: types.Name("GoTo"),
	})))

	// A catalog OpenAction that opens a web URL is refused (phishing lure).
	err = findActiveContent(table(map[int]types.Object{
		1: types.Dict{"OpenAction": types.Dict{"S": types.Name("URI"), "URI": types.StringLiteral("https://evil.example")}},
	}))
	require.Equal(t, []string{activeActions}, kinds(err))

	// A Link annotation with a URI action is refused the same way.
	err = findActiveContent(table(map[int]types.Object{
		1: types.Dict{"Annots": types.Array{
			types.Dict{"Subtype": types.Name("Link"), "A": types.Dict{"S": types.Name("URI"), "URI": types.StringLiteral("https://evil.example")}},
		}},
	}))
	require.Equal(t, []string{activeActions}, kinds(err))
}

// A reset that can't read the built-in template leaves the custom one in
// place and records nothing.
func TestHandleQuestionnaireTemplate_ResetKeepsTemplateWhenBuiltinFails(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetUser", "u_admin").Return(&model.User{Id: "u_admin", Username: "admin", Roles: "system_admin system_user"}, nil)
	custom, err := inspectTemplateForTest(t, questionnaireFixture(t, "custom_template.pdf"))
	require.NoError(t, err)
	api.On("KVGet", kvQuestionnaireTemplate).Return(custom, nil)
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{})
	events := captureAudit(p)

	// Every PDF read is refused while the queue is full.
	for range cap(pdfQueue) {
		pdfQueue <- struct{}{}
	}
	w := serveRaw(p, http.MethodDelete, routeQuestionnaireTemplate, "u_admin", nil)
	for range cap(pdfQueue) {
		<-pdfQueue
	}
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.Contains(t, w.Body.String(), "the current template is unchanged")
	api.AssertNotCalled(t, "KVDelete", kvQuestionnaireTemplate)
	require.Empty(t, *events)
}

// inspectTemplateForTest is a stored custom template, as an upload saves it.
func inspectTemplateForTest(t *testing.T, pdf []byte) ([]byte, error) {
	t.Helper()
	tmpl, _, err := inspectTemplate(pdf)
	if err != nil {
		return nil, err
	}
	return json.Marshal(tmpl)
}

// A template with none of the prefilled fields still downloads, unchanged.
func TestFillQuestionnaire_NothingToPrefill(t *testing.T) {
	pdf := questionnaireFixture(t, "other_form.pdf")
	tmpl, _, err := inspectTemplate(pdf)
	require.NoError(t, err)
	out, err := fillQuestionnaire(tmpl, map[string]string{qfBotUsername: "svcbot", qfDateSubmitted: "2026-12-14", qfIntegrationType: "Bot account"})
	require.NoError(t, err)
	require.Equal(t, pdf, out)
}

func TestFingerprint_CoversChoices(t *testing.T) {
	base := []templateField{{Name: "env", Kind: fieldKindChoice, Label: "Where?", Options: []string{"Prod", "Test"}}}
	reordered := []templateField{{Name: "env", Kind: fieldKindChoice, Label: "Where?", Options: []string{"Test", "Prod"}}}
	replaced := []templateField{{Name: "env", Kind: fieldKindChoice, Label: "Where?", Options: []string{"Prod", "Staging"}}}
	require.Equal(t, fieldsFingerprint(base), fieldsFingerprint(reordered), "option order doesn't matter")
	require.NotEqual(t, fieldsFingerprint(base), fieldsFingerprint(replaced), "replacing an option does")
	require.Equal(t, []string{"Prod", "Test"}, base[0].Options, "the template's own order is kept")

	// A stored template's fingerprint is worked out again on load.
	api := &plugintest.API{}
	stubLogs(api)
	stored, err := inspectTemplateForTest(t, questionnaireFixture(t, "custom_template.pdf"))
	require.NoError(t, err)
	var tmpl questionnaireTemplate
	require.NoError(t, json.Unmarshal(stored, &tmpl))
	want := tmpl.Fingerprint
	tmpl.Fingerprint = "stale"
	stored, err = json.Marshal(tmpl)
	require.NoError(t, err)
	api.On("KVGet", kvQuestionnaireTemplate).Return(stored, nil)
	got, err := newTestPlugin(api).activeQuestionnaireTemplate()
	require.NoError(t, err)
	require.Equal(t, want, got.Fingerprint)
}

func TestPDFBodyError(t *testing.T) {
	_, err := io.ReadAll(http.MaxBytesReader(httptest.NewRecorder(), io.NopCloser(bytes.NewReader(make([]byte, 10))), 5))
	require.Equal(t, "The template must be 2 MB or smaller.", pdfBodyError("template", err))
	require.Equal(t, "Could not read the uploaded questionnaire; try again.", pdfBodyError("questionnaire", io.ErrUnexpectedEOF))
}

func TestBuildPDFForm_PlaceholderOnlyInDropdowns(t *testing.T) {
	fg := &form.FormGroup{Forms: []form.Form{{
		TextFields: []*form.TextField{{Name: "data", Value: questionnaireUnset}},
		ComboBoxes: []*form.ComboBox{{Name: "hosting", Value: questionnaireUnset, Options: []string{questionnaireUnset, "Other"}}},
	}}}
	f := buildPDFForm(fg, map[string]widgetInfo{})
	require.Equal(t, questionnaireUnset, f.Values["data"], "typed into a text field, it is an answer")
	require.Empty(t, f.Values["hosting"], "a dropdown left on it is unanswered")
	for _, fld := range f.Fields {
		if fld.Name == "hosting" {
			require.Equal(t, []string{"Other"}, fld.Options)
		}
	}
}

func TestHandleQuestionnaireTemplate_WarningsDontNeedAPDFRead(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetUser", "u_admin").Return(&model.User{Id: "u_admin", Username: "admin", Roles: "system_admin system_user"}, nil)
	custom, err := inspectTemplateForTest(t, questionnaireFixture(t, "custom_template.pdf"))
	require.NoError(t, err)
	api.On("KVGet", kvQuestionnaireTemplate).Return(custom, nil)
	api.On("KVGet", kvQuestionnaireTemplateHistory).Return(nil, nil)
	stubLogs(api)
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{})

	// Every PDF read is refused while the queue is full; the stored
	// template's warnings still show.
	for range cap(pdfQueue) {
		pdfQueue <- struct{}{}
	}
	w := serveRaw(p, http.MethodGet, routeQuestionnaireTemplate, "u_admin", nil)
	for range cap(pdfQueue) {
		<-pdfQueue
	}
	require.Equal(t, http.StatusOK, w.Code)
	var preview templatePreview
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &preview))
	require.Contains(t, strings.Join(preview.Warnings, "\n"), "notes has no tooltip")
}

func TestHandleBotQuestionnaireUpload_RefusedWhenTheTemplateCantBeArchived(t *testing.T) {
	api := &plugintest.API{}
	stubLogs(api)
	api.On("KVGet", kvQuestionnaireTemplate).Return(nil, nil)
	api.On("KVGet", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvQuestionnaireTemplateVersionPrefix) })).Return(nil, nil)
	api.On("KVSet", mock.MatchedBy(func(k string) bool { return strings.HasPrefix(k, kvQuestionnaireTemplateVersionPrefix) }), mock.Anything).
		Return(model.NewAppError("KVSet", "boom", nil, "", http.StatusInternalServerError))
	p := newTestPlugin(api)
	p.setConfiguration(&configuration{AllowBotTokenRequests: true})

	out := uploadQuestionnaire(p, questionnaireFixture(t, "complete.pdf"))
	require.Equal(t, "Could not save the questionnaire; try again.", out["error"])
	api.AssertNotCalled(t, "KVSetWithOptions", mock.Anything, mock.Anything, mock.Anything)
}
