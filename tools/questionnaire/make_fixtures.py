"""Builds the questionnaire test fixtures in server/testdata/questionnaire.

Usage: python3 make_fixtures.py <template.pdf> <out_dir>

Each fixture is the built-in template filled the way a requester might fill
it, or broken the way an upload might be broken, plus a custom template of
the kind an admin might upload. The Go tests and the e2e tests read them.
"""
import os
import sys

from pypdf import PdfWriter
from pypdf.generic import ArrayObject, DecodedStreamObject, DictionaryObject, NameObject, NumberObject, TextStringObject
from reportlab.pdfgen import canvas

TEMPLATE, OUT = sys.argv[1], sys.argv[2]
os.makedirs(OUT, exist_ok=True)


def complete():
    return {
        "data": "Build status only.\nSecond line.\n@channel never; see [docs](https://evil.example) **bold**",
        "bot_username": "svcbot",
        "hosting": "Cloud VM / Kubernetes",
        "integration_endpoint": "https://ci.example/hooks/mm",
        "architecture_link": "https://docs.example/arch",
    }


def write(name, values, mutate=None, src=TEMPLATE):
    w = PdfWriter(clone_from=src)
    for page in w.pages:
        w.update_page_form_field_values(page, values, auto_regenerate=False)
    if mutate:
        mutate(w)
    with open(os.path.join(OUT, name), "wb") as f:
        w.write(f)


write("complete.pdf", complete())

optional = complete()
optional["architecture_link"] = ""
write("optional_blank.pdf", optional)

missing = complete()
missing.update({"integration_endpoint": "", "data": ""})
write("missing.pdf", missing)

long_answer = complete()
long_answer["data"] = "x" * 4001
write("long_answer.pdf", long_answer)

# For end-to-end tests, which pick a fresh bot username each run.
any_bot = complete()
any_bot["bot_username"] = ""
write("any_bot.pdf", any_bot)

other_user = complete()
other_user["bot_username"] = "otherbot"
write("other_username.pdf", other_user)


def flatten(w):
    # What printing to PDF does: the fields are gone, only the page remains.
    del w._root_object["/AcroForm"]
    for page in w.pages:
        if "/Annots" in page:
            del page[NameObject("/Annots")]


write("flattened.pdf", complete(), flatten)


def reword(w):
    # A copy of the template from before an admin reworded a question.
    for page in w.pages:
        for a in page.get("/Annots", []):
            a = a.get_object()
            if a.get("/T") == "data":
                a[NameObject("/TU")] = TextStringObject("What data does it touch?")


write("reworded.pdf", complete(), reword)

# Encrypted the way forms from Acrobat often are: opens without a password,
# with an owner password on editing. Read like any other.
w = PdfWriter(clone_from=os.path.join(OUT, "complete.pdf"))
w.encrypt(user_password="", owner_password="owner-secret", algorithm="AES-256")
w.write(os.path.join(OUT, "encrypted.pdf"))

# Needs a password to open: unreadable without it.
w = PdfWriter(clone_from=os.path.join(OUT, "complete.pdf"))
w.encrypt(user_password="open-me", owner_password="owner-secret", algorithm="AES-128")
w.write(os.path.join(OUT, "password.pdf"))


def xfa(w):
    # An XFA form (LiveCycle Designer): the fields live in XML, and the
    # AcroForm's field list is empty.
    stream = DecodedStreamObject()
    stream.set_data(b"<xdp:xdp xmlns:xdp='http://ns.adobe.com/xdp/'/>")
    form = w._root_object["/AcroForm"]
    form[NameObject("/Fields")] = ArrayObject()
    form[NameObject("/XFA")] = w._add_object(stream)
    for page in w.pages:
        if "/Annots" in page:
            del page[NameObject("/Annots")]


write("xfa.pdf", {}, xfa)


def xfa_hybrid(w):
    # An AcroForm with an XFA form beside it: a viewer that shows the XFA
    # form may show something other than the fields the plugin reads.
    stream = DecodedStreamObject()
    stream.set_data(b"<xdp:xdp xmlns:xdp='http://ns.adobe.com/xdp/'/>")
    w._root_object["/AcroForm"][NameObject("/XFA")] = w._add_object(stream)


write("xfa_hybrid.pdf", complete(), xfa_hybrid)

# Some other fillable PDF: one field, nothing in common with the template.
c = canvas.Canvas(os.path.join(OUT, "other_form.pdf"))
c.acroForm.textfield(name="favorite_color", value="blue", x=72, y=700, width=200, height=20)
c.showPage()
c.save()

# A custom template an admin might upload: two prefilled fields, a text
# question, a checkbox, a radio group and an untitled field, over two
# pages.
custom = os.path.join(OUT, "custom_template.pdf")
c = canvas.Canvas(custom)
c.setTitle("Acme Bot Intake")
f = c.acroForm
f.textfield(name="bot_username", tooltip="Bot username", x=72, y=740, width=200, height=20)
f.textfield(name="purpose", tooltip="Purpose", x=72, y=700, width=400, height=20)
f.textfield(name="reason", tooltip="Why does Acme need this bot?", fieldFlags="required multiline",
            x=72, y=600, width=400, height=60)
f.checkbox(name="agree_policy", tooltip="I have read the Acme bot policy", fieldFlags="required",
           x=72, y=560, size=14, buttonStyle="check")
for i, env in enumerate(["dev", "prod"]):
    f.radio(name="env", value=env, tooltip="Which environment?", selected=False, fieldFlags="required",
            x=72 + i * 60, y=520, size=14, buttonStyle="circle")
c.showPage()
f.textfield(name="notes", x=72, y=700, width=400, height=20)
c.showPage()
c.save()


def radio_flag(w):
    # reportlab leaves the radio flag off the group; Acrobat sets it.
    for page in w.pages:
        for a in page.get("/Annots", []):
            parent = a.get_object().get("/Parent")
            if parent is not None and parent.get_object().get("/T") == "env":
                parent = parent.get_object()
                parent[NameObject("/Ff")] = NumberObject(int(parent.get("/Ff", 0)) | (1 << 15) | (1 << 14))


write("custom_template.pdf", {}, radio_flag, src=custom)


def tick(w):
    # Check the box and pick "prod" the way a PDF reader does: /V and /AS
    # are names, not strings.
    for page in w.pages:
        for a in page.get("/Annots", []):
            a = a.get_object()
            field = a.get("/Parent", a).get_object()
            name = field.get("/T")
            if name == "agree_policy":
                field[NameObject("/V")] = NameObject("/Yes")
                a[NameObject("/AS")] = NameObject("/Yes")
            elif name == "env":
                field[NameObject("/V")] = NameObject("/prod")
                on = "/prod" if "/prod" in a["/AP"]["/N"] else "/Off"
                a[NameObject("/AS")] = NameObject(on)


write("custom_complete.pdf", {"bot_username": "svcbot", "reason": "Deploy alerts."}, tick, src=custom)
# For end-to-end tests, which pick a fresh bot username each run.
write("custom_any_bot.pdf", {"reason": "Deploy alerts."}, tick, src=custom)

print("fixtures written to", OUT)

# Active content, which the plugin refuses: a PDF that runs a script when
# opened, one with a script on a field (as Acrobat's format scripts are),
# one with a file attached, one that launches a program, and a template
# with a script. A harmless "open at page 1" action is not active content.
def open_script(w):
    w._root_object[NameObject("/OpenAction")] = DictionaryObject({
        NameObject("/S"): NameObject("/JavaScript"),
        NameObject("/JS"): TextStringObject("app.alert('hello');"),
    })


def field_script(w):
    for page in w.pages:
        for a in page.get("/Annots", []):
            a = a.get_object()
            if a.get("/T") == "backup_owner":
                a[NameObject("/AA")] = DictionaryObject({
                    NameObject("/K"): DictionaryObject({
                        NameObject("/S"): NameObject("/JavaScript"),
                        NameObject("/JS"): TextStringObject("event.value = event.value;"),
                    }),
                })


def attachment(w):
    w.add_attachment("notes.txt", b"hello")


def launch(w):
    w._root_object[NameObject("/OpenAction")] = DictionaryObject({
        NameObject("/S"): NameObject("/Launch"),
        NameObject("/F"): TextStringObject("calc.exe"),
    })


def goto_first_page(w):
    w._root_object[NameObject("/OpenAction")] = ArrayObject([w.pages[0].indirect_reference, NameObject("/Fit")])


write("script_open.pdf", complete(), open_script)
write("script_field.pdf", complete(), field_script)
write("attachment.pdf", complete(), attachment)
write("launch.pdf", complete(), launch)
write("goto_open.pdf", complete(), goto_first_page)
write("custom_template_script.pdf", {}, lambda w: (radio_flag(w), open_script(w)), src=custom)
