"""Builds the Bot Request Questionnaire PDF, the plugin's built-in template.

Usage: python3 make_questionnaire.py <out.pdf>

The output is embedded in the plugin as
server/questionnaire/bot_request_questionnaire.pdf. Admins can use it as is,
or open it in Acrobat, add, remove or reword questions, and upload their own
in the System Console.

It follows the template conventions the plugin reads:
- Reserved field names (bot_username, bot_display_name, purpose, requester,
  owner, backup_owner, home_team, home_channel, mattermost_role,
  date_submitted, integration_type) are filled in from the bot form and
  locked.
- integration_endpoint, hosting and architecture_link are questions whose
  answers also fill the request's endpoint, hosting and architecture link.
- Every other field is a question. Its tooltip is the question text, and its
  Required flag says whether it must be answered.

There is no reviewer section: approvers review the request in Mattermost,
on the approval card and in its thread.
"""
import io
import sys

from reportlab.lib.pagesizes import letter
from reportlab.pdfgen import canvas

from layout import Layout

ONE_WAY = ("One-way", "Interactive")
# The hosting labels the plugin knows (validHostingEnvs in
# server/bot_declaration.go): an answer that matches one keeps its code.
HOSTING = ("CI/CD pipeline", "On-prem server / VM", "Cloud VM / Kubernetes",
           "Developer workstation", "External SaaS / vendor", "Other")

DOC = dict(
    title="Bot Request Questionnaire",
    subtitle="For bots, webhooks and slash commands that connect to Mattermost.",
    intro=("Answer these questions so the people approving your request know what the bot "
           "does, what it can reach and who looks after it. Details you entered in the Request "
           "a Bot form are already filled in. Save the completed PDF and attach it to your request."),
    footer="Bot Request Questionnaire  |  Attach the completed form to your bot request",
)

# (name, label, kind, half-width, required). Every one is filled in from
# the bot form.
DETAILS = [
    ("bot_username", "Bot username", "text", True),
    ("bot_display_name", "Display name", "text", True),
    ("requester", "Requester", "text", True),
    ("date_submitted", "Date submitted", "text", True),
    ("owner", "Bot owner", "text", True),
    ("backup_owner", "Backup owner", "text", True),
    ("home_team", "Home team", "text", True),
    ("home_channel", "Home channel", "text", True),
    ("mattermost_role", "Mattermost role", "text", False),
    ("integration_type", "Requested", "text", False),
    ("purpose", "Purpose", "multi", False),
]

# (number, title, [(number, question, kind, field name, required)])
SECTIONS = [
    ("1", "What the bot does", [
        ("1.1", "Does the bot only post messages (one-way), or does it also respond to people (interactive)?",
         ONE_WAY, "interaction", True),
        ("1.2", "Besides its home channel, which teams, channels or direct messages will it post in, "
         "and roughly how often?", "multi", "channels", True),
        ("1.3", "If it is interactive, what can people ask it to do? Mention anything that changes or deletes data.",
         "multi", "actions", False),
    ]),
    ("2", "Where it runs and what it connects to", [
        ("2.1", "Where does the script or service that drives the bot run?", HOSTING, "hosting", True),
        ("2.2", "What is the URL of the integration that drives the bot (https)?",
         "text", "integration_endpoint", True),
        ("2.3", "Link to an architecture or design review, if there is one.",
         "text", "architecture_link", False),
        ("2.4", "Which other systems outside Mattermost does it connect to, and does data flow in, out or both?",
         "multi", "external_systems", True),
        ("2.5", "What information will the bot post or read? Note anything sensitive, such as personal, "
         "confidential or regulated data.", "multi", "data", True),
    ]),
    ("3", "Looking after it", [
        ("3.1", "Where is the bot's token or webhook URL stored, and who can see it?",
         "multi", "credentials", True),
        ("3.2", "If the bot misbehaves, who should people contact, and how is it switched off?",
         "multi", "support", True),
        ("3.3", "When should it be reviewed again or retired? Give a date or an event.",
         "text", "review_or_end", True),
    ]),
]

def build(c, total):
    L = Layout(c, total, DOC)
    L.section_header("", "Request details")
    L.grid(DETAILS)
    for num, title, qs in SECTIONS:
        L.section_header(num, title)
        for qnum, text, kind, name, required in qs:
            L.question(qnum, text, kind, name=name, required=required, tooltip=text)
    L.footer()
    return L.page


def make(path_or_buf, total):
    c = canvas.Canvas(path_or_buf, pagesize=letter)
    c.setTitle(DOC["title"])
    c.setAuthor("Mattermost Request Hub")
    c.setSubject("Bot, webhook and slash command request questionnaire")
    pages = build(c, total)
    c.save()
    return pages


if __name__ == "__main__":
    out = sys.argv[1]
    pages = make(io.BytesIO(), 0)
    make(out, pages)
    print("pages:", pages)
