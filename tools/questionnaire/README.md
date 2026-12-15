# Bot questionnaire

`make_questionnaire.py` builds the Bot Request Questionnaire, the fillable PDF
the plugin ships as its built-in template. It is embedded in the plugin as
`server/questionnaire/bot_request_questionnaire.pdf`. `layout.py` holds the
page layout it draws with.

The PDF is its own schema: each field's name is the answer key, its tooltip
the question and its Required flag whether it must be answered. Admins can
replace it with their own PDF in the System Console (see "Bot questionnaire"
in `docs/admin-guide.md`), so nothing in the server lists the questions. To build a template for a
customer, follow `docs/BOT_QUESTIONNAIRE_TEMPLATES.md`.

`make_fixtures.py` fills the template the ways the tests need (complete,
missing answers, an optional answer left blank, an answer too long, a copy
from before a question was reworded, flattened, encrypted, password
protected, an XFA form (alone and beside the AcroForm), another form, and with active content: a script when
opened, a script on a field, an attached file, a launch action, plus a
harmless open-at-page-1 action) and builds a
custom template with checkbox and radio fields (and a copy with a script), into
`server/testdata/questionnaire/`.

## Requirements

Python 3 with `reportlab`, `pypdf` and `cryptography` (for the encrypted
fixtures):

```sh
python3 -m venv .venv && .venv/bin/pip install reportlab pypdf cryptography
```

## Rebuild

From the repository root:

```sh
.venv/bin/python tools/questionnaire/make_questionnaire.py server/questionnaire/bot_request_questionnaire.pdf
.venv/bin/python tools/questionnaire/make_fixtures.py server/questionnaire/bot_request_questionnaire.pdf server/testdata/questionnaire
```

Then run `make test`. `TestBuiltinTemplate_ReadsItsOwnSchema` lists the
built-in template's questions, so update it when they change. Changing a
question's name, wording or Required flag changes the template's fingerprint:
copies requesters downloaded before the change are refused and must be
downloaded again.
