# Bot Account Requests: User Guide

Mattermost Request Hub lets members **request a bot account** (optionally
with an access token and incoming/outgoing webhooks in the same ticket) instead
of creating bots directly. Bot requests use **two-step approval** (security +
system). On final approval the bot is created and secrets are delivered by DM
(the DM auto-deletes after 72 hours).

> If you only need a webhook and already have a bot (or don't need one), use the
> [standalone webhook guide](WEBHOOK_REQUEST_GUIDE.md) instead.
>
> Companion guides: [new channels](CHANNEL_CREATION_GUIDE.md) ·
> [Channel Admin](CHANNEL_ADMIN_GUIDE.md) · [teams](TEAM_REQUEST_GUIDE.md) ·
> [webhooks](WEBHOOK_REQUEST_GUIDE.md).
>
> In Mattermost: **`/mattermost-request-hub docs`** opens the full HTML guide.

This guide covers:

- [Requesting a bot](#requesting-a-bot): any member
- [Messaging while a request is pending](#messaging-while-a-request-is-pending): two-way threads
- [Approving requests](#approving-requests): a security approver, then a System Admin
- [Admin setup](#admin-setup): system admins

---

## Requesting a bot

Same **Request a Bot Account** form from every entry point.

### How to open

- **Native:** Main Menu → Integrations → **Bot Accounts** (non–System Admins; System Admins still get native bot management)
- **Dropdown:** channel More actions → **Request a Bot**
- **Hub:** right App Bar **plug** → Requests → **Request a Bot**
- **Slash:** `/mattermost-request-hub bot` (or skip the form with
  `/mattermost-request-hub bot <username> <Display name> --purpose <text> [--backup-owner @user] [--owner @user] [--accept-compliance]`,
  run in the channel that will be the bot's home; access tokens and webhooks
  for the bot are only in the form)
- **Agent:** when **Offer tools to Agents** is on, ask an agent from the
  Mattermost Agents plugin to file it for you (the `request_bot` tool, which like the
  slash command covers the account only; see the
  [admin guide](admin-guide.md#agents-tools))

<p>
<img src="images/bot-request/mattermost-bot-integrations.png" alt="Integrations" width="720">
<img src="images/bot-request/mattermost-bot-more-actions.png" alt="More actions" width="240">
<img src="images/shared/mattermost-requests-plug-appbar.png" alt="Right App Bar (plug)" width="56">
<img src="images/bot-request/mattermost-bot-hub.png" alt="Request Hub" width="440">
</p>

### Form

<img src="images/bot-request/mattermost-bot-modal.png" alt="Request a Bot Account form" width="480">

#### Required fields

| Field | What it does |
|-------|--------------|
| **Bot username** | Username the bot posts as. Lowercase letters, numbers, periods, underscores, and hyphens. 3–22 characters. Example: `deploy_bot` or `deploy-notifier`. |
| **Display name** | Friendly name shown in messages. Example: `Deploy Notifier`. |
| **Purpose** | Why the bot is needed and what it will do. Up to 500 characters. It also becomes the bot's profile description. |
| **Home team** / **Home channel** | Picked from the teams and channels you belong to. The form starts on the team and channel you're in. |

#### Optional fields

| Field | What it does |
|-------|--------------|
| **Backup owner** | Optional. Someone on the home team, other than the bot's owner, who can look after the bot when the owner can't. Leave blank if you do not need one. Pick from the list; bots can't be backup owners. |

The bot is always a regular Mattermost user, never a Team Admin or System
Admin, with member permissions in the channels it is added to. The form shows
this as its **Mattermost role**, and it is recorded with the request: there is
no privilege level to pick.

Where the integration runs, its endpoint and an architecture link are asked
in the bot questionnaire, not on the form. Everything at the top of the form
(username, display name, purpose, home team and channel, backup owner and
role), plus the token and webhooks you ask for, is filled in and locked in the
questionnaire you download. Change any of them after downloading and the form
asks you to download it again.

#### Home team and channel

When the request is approved, the bot is added to its home team and home
channel, even if you asked for no webhook. The home says where the bot belongs
and who answers for it. It is not a sandbox: an access token can still reach
anything the bot account can, in any channel the bot is added to. Before either
approval step, Approve checks that the home team and channel still exist and
that you are still in them; if not, the request can only be denied.

Security can later list the bots Request Hub created by their user ID, with
what was declared for each. Bots approved before these fields existed have no
declaration. Bots requested before the current form keep the privilege level,
data ingestion and hosting environment declared for them then.

#### Compliance statement

When a System Admin has turned **Require bot Terms acceptance** on, **Submit
request** opens the Terms and Conditions. Tick each required section checkbox
and click **Agree and submit**. The built-in pack covers authorized use,
responsibility, credentials, least privilege, audit, and accuracy; your
organization may have replaced it with its own sections. The request keeps the
exact text you accepted and when, and both are in its audit history. If the
Terms change while the form is open, submitting asks you to read them again.

#### Optional: Access token

**Request an access token** is checked by default. External systems use this
token to authenticate to Mattermost as the bot.

> The token is sent in a DM when the request is fully approved. That DM
> **auto-deletes after 72 hours**. Save the token in a secrets manager or CI
> vault before it disappears. The token expires after one year by default (an
> admin can set 1 to 12 months); the DM gives the date. From a month before, you
> get a weekly reminder, then a daily one in the last week.

Uncheck this if the bot only receives messages via an incoming webhook and never
calls the API.

#### Optional: Incoming webhook

Check **Request an incoming webhook** to also create a webhook that posts
*into* Mattermost on behalf of this bot.

| Field | What it does |
|-------|--------------|
| **Webhook display name** | Pre-filled with `{username} incoming`. Edit if needed. |
| **Target channel** | The bot's home channel (read-only). Pick another home channel to change it. |

#### Optional: Outgoing webhook

Check **Request an outgoing webhook** to forward messages from a channel to an
external URL (for example, to trigger a pipeline on a keyword).

| Field | What it does |
|-------|--------------|
| **Webhook display name** | Pre-filled with `{username} outgoing`. |
| **Source channel** | The bot's home channel (read-only). |
| **Callback URL** | Required. The `https://` endpoint that receives the payload. |

### Bot questionnaire

When a System Admin has turned on **Require bot questionnaire**, the
request needs the completed bot questionnaire, a fillable PDF; otherwise
attaching it is optional. Its questions
are your organization's: the built-in questionnaire covers what the bot does,
where it runs, its endpoint, its data, connections and upkeep, and a System
Admin may have replaced it with your organization's own form.

1. Fill in the bot username, purpose, home team and channel (and backup owner
   if you use one), then click **Download questionnaire**. The PDF comes with
   what the form already knows (the username, display name, purpose, you as
   requester and owner, the backup owner when set, the home team and channel,
   the bot's role, the token and webhooks you asked for, and today's date)
   filled in and locked.
2. Answer the remaining questions in a PDF reader and save the file.
3. Attach the saved PDF under **Completed questionnaire (PDF)**. The form reads
   it straight away and names any required question still unanswered.

A printed, scanned or flattened PDF has no answers to read, and a copy
downloaded before the questionnaire was changed is refused. If you change the
username or purpose after downloading, download the questionnaire again.
Approvers see a summary on the card and every answer in the approval thread,
with the PDF attached.

### Submitting

Click **Submit request**. One approval ticket covers the bot, token, and any
webhooks you checked. The approval card shows that you accepted the compliance
statement. You'll get a DM when both approvers have acted.

---

**Limits.** A System Admin sets how many bot requests you can have waiting for review
at once (each request type is counted separately). At the limit you'll see *you
have N pending requests waiting for review; you can submit more once some are
approved, denied or expire*. Asking again for a bot username you're already waiting on shows *you already
have a pending request for bot @username*. Requests that aren't reviewed within the configured number of days of being
submitted expire, even if one approval step is done, and you'll get a direct
message saying so.

## Renewing a bot's questionnaire

While **Require bot questionnaire** is on, every bot Request Hub created must
answer the current questionnaire. When a System Admin changes the questionnaire,
or your bot was approved before it had one, the owner and backup owner get a
direct message such as *Bot **@username** needs its bot questionnaire renewed,
because ...*, and a reminder each day until it is renewed. The message gives
the deadline: *If it isn't renewed by (date), @username will be deactivated
until a renewal is approved.*

1. Open **Request Hub** and choose **Renew Bot Questionnaire**. The tile shows
   only when one of your bots needs renewing.
2. Pick the bot, click **Download questionnaire**, answer it in a PDF reader
   and save it. What Request Hub already knows about the bot is filled in.
3. Attach the saved PDF under **Attach the completed questionnaire**, then
   click **Submit renewal**.

The owner, the backup owner or a System Admin can renew a bot. A renewal is
approved like a new bot request (security approval, then system approval).
While it is under review the bot is not deactivated. If it is denied or
expires, the original deadline still applies, so submit a new one. A bot that
was deactivated for missing the deadline is reactivated when its renewal is
approved. Renewals can be submitted even while new bot requests are turned off,
and they don't count toward your limit of pending requests.

## Messaging while a request is pending

Bot tickets use the same **two-way thread relay** as other request types.
Open the **Thread** RHS from the card (Reply / reply count), not a new root post.

- **Approver:** ask in the approval Thread (e.g. *What systems will this bot call?*)
- **Requester:** see `Message from @admin:` in your DM Thread with the bot
- **Reply:** answer in that DM Thread; the approval Thread shows `Reply from @you:`
- **Edit:** edits sync for messages relayed after this feature; older mirrored messages without a mapping need a new reply to correct

<p>
<img src="images/shared/mattermost-thread-approver-ask.png" alt="Approval Thread" width="300">
<img src="images/shared/mattermost-thread-requester-dm.png" alt="Requester DM" width="720">
<img src="images/shared/mattermost-thread-relay-back.png" alt="Relay back" width="300">
</p>

Reply inside the ticket Thread only. A brand-new DM to the bot gets a nudge to
use the specific request thread. Threads remain open after approve/deny (useful
if a token DM needs follow-up).

---

## Approving requests

Bot requests post to **`mattermost-bot-requests`**. They need **two different
people**: a security approver first, then a System Admin for the system step.
The card shows both status lines.

<img src="images/bot-request/mattermost-bot-approval-card.png" alt="Bot approval card" width="720">

Each eligible approver clicks **Approve** once for their step. When both steps
are complete, the plugin:

1. Creates the bot account.
2. Generates an access token if requested.
3. Creates any requested incoming/outgoing webhooks.
4. DMs the requester with results (tokens/URLs auto-delete after 72 hours).

Before either step, Approve checks that the requester and any chosen owner are
still active (the owner can't be a bot), and that any webhook channels still
exist and aren't archived, the requester is still in them (System Admins
excepted), and an outgoing webhook's channel is still public. If not, you'll
get a private message saying so (for example *The bot owner is no longer an
active user. Deny this request instead.*) and the request and its steps stay as
they were, so deny it.

Any eligible approver may **Deny** at any time. That closes the ticket and
notifies the requester.

A **Bot questionnaire renewal** card is for an existing bot: it shows why the
bot must renew and whether it is active or already deactivated, with the
questionnaire answers in the thread. Approving both steps stores the new
answers and reactivates the bot if Request Hub deactivated it. Approve refuses
if the bot was retired or deleted, the requester is no longer its owner or
backup owner (or a System Admin), or the questionnaire's questions changed after
the renewal was submitted. Deny it then; the bot's deadline doesn't move.

### DM to the requester

<img src="images/bot-request/mattermost-bot-token-dm.png" alt="Bot token DM" width="720">

The DM includes:

- Bot account confirmation
- Access token (if requested): **message auto-deletes in 72 hours**
- Incoming webhook URL (if requested)
- Outgoing webhook confirmation (if requested)

If something failed, the DM says what couldn't be created and what to do next.

Every bot request goes through both approval steps, including requests from
System Admins. Nobody can approve either step of their own request, so a System
Admin's request needs a security approver and a different System Admin (or
one other System Admin when the approver mode is System Admins only).

---

## Admin setup

| Setting | Purpose |
|---------|---------|
| **Approval team** | Owns `mattermost-bot-requests`. Required. |
| **Allow bot account requests** | Enables bot entry points. Default **on**. |
| **Bot/webhook two-step approver mode** | Who does the security step: members of a user group (default on new installs) or holders of a User Attribute (what upgrades keep). The system step is always a System Admin. Turning two-step review off makes one System Admin complete both steps. |
| **Security approver attribute** / **Security approver user group** | The security pool for the chosen mode (defaults `security_approver` and `security-approvers`). System Admins do **not** cover the security step. |
| **Allow custom approver groups** | Off by default. Lets a custom group be the security approver group. |

Create and assign attributes in **System Console → User Management → Attributes**.
See the [Admin Guide](admin-guide.md).

### Token security

Tokens are delivered by DM and not stored by the plugin. If a token is
compromised, rotate it under **System Console → User Management → Bot Accounts**
and revoke the old one.
