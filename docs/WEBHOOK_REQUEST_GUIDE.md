# Webhook Requests: User Guide

Use this guide when you need an **incoming** or **outgoing webhook** but don't
need a new bot account. Standalone webhook requests use **two-step approval**
(security + system). Secrets are delivered by DM.

> Setting up a full integration (bot + token + webhooks) in one ticket? Use the
> [bot account guide](BOT_REQUEST_GUIDE.md) instead.
>
> Companion guides: [new channels](CHANNEL_CREATION_GUIDE.md) ·
> [Channel Admin](CHANNEL_ADMIN_GUIDE.md) · [teams](TEAM_REQUEST_GUIDE.md) ·
> [bots](BOT_REQUEST_GUIDE.md).
>
> In Mattermost: **`/mattermost-request-hub docs`** opens the full HTML guide.

**Incoming webhook**: an external system POSTs messages into a Mattermost
channel. You get a URL to call.

**Outgoing webhook**: Mattermost forwards messages from a channel to your
external URL (useful for keyword-triggered pipelines).

This guide covers:

- [Requesting a webhook](#requesting-a-webhook): any member
- [Messaging while a request is pending](#messaging-while-a-request-is-pending): two-way threads
- [Approving requests](#approving-requests): a security approver, then a System Admin
- [Admin setup](#admin-setup): system admins

---

## Requesting a webhook

Webhook menu items appear only in **public and private channels**, not in DMs
or group messages (those can't be webhook targets).

### How to open

- **Native:** Main Menu → Integrations → **Incoming** or **Outgoing Webhooks** (non–System Admins)
- **Dropdown:** channel More actions → **Request Incoming/Outgoing Webhook**
- **Hub:** right App Bar **plug** → Requests → the webhook tile
- **Slash:** `/mattermost-request-hub webhook-incoming` or `webhook-outgoing` (or skip the form with
  `webhook-incoming ~channel <Display name> [--description <text>]` or
  `webhook-outgoing ~channel <Display name> --callback <url> [--description <text>]`)
- **Agent:** when **Offer tools to Agents** is on, ask an agent from the
  Mattermost Agents plugin to file it for you (the `request_webhook` tool; see the
  [admin guide](admin-guide.md#agents-tools))

<p>
<img src="images/webhook-request/mattermost-webhook-integrations-incoming.png" alt="Integrations (incoming)" width="720">
<img src="images/webhook-request/mattermost-webhook-more-actions-incoming.png" alt="More actions" width="240">
<img src="images/shared/mattermost-requests-plug-appbar.png" alt="Right App Bar (plug)" width="56">
<img src="images/webhook-request/mattermost-webhook-hub.png" alt="Request Hub" width="440">
</p>

### Incoming webhook: form

<img src="images/webhook-request/mattermost-webhook-incoming-modal.png" alt="Incoming webhook form" width="480">

| Field | What it does |
|-------|--------------|
| **Target channel** | Pre-filled with your current channel (read-only). Navigate to the intended channel before opening the form. |
| **Display name** | Label shown on the Integrations page. |
| **Description** | Optional. What system posts here and why. |

### Outgoing webhook: form

<img src="images/webhook-request/mattermost-webhook-integrations-outgoing.png" alt="Integrations (outgoing)" width="720">

<img src="images/webhook-request/mattermost-webhook-more-actions-outgoing.png" alt="More actions (outgoing)" width="240">

<img src="images/webhook-request/mattermost-webhook-outgoing-modal.png" alt="Outgoing webhook form" width="480">

| Field | What it does |
|-------|--------------|
| **Source channel** | Pre-filled with your current channel (read-only). Must be a public channel: Mattermost runs outgoing webhooks only on public channels. |
| **Display name** | Label shown on the Integrations page. |
| **Callback URL** | Required. The `https://` (or `http://`) endpoint Mattermost will POST to. |
| **Description** | Optional. |

### After submitting

Click **Submit request**. You'll get a DM confirming the request was received,
then another when both approvers have acted.

---

**Limits.** A System Admin sets how many webhook requests you can have waiting for review
at once (each request type is counted separately). At the limit you'll see *you
have N pending requests waiting for review; you can submit more once some are
approved, denied or expire*. Asking again for a webhook of the same type with the same name in the same
channel shows *you already have a pending incoming webhook request with this name
in this channel* (or *outgoing*). Requests that aren't reviewed within the configured number of days of being
submitted expire, even if one approval step is done, and you'll get a direct
message saying so.

## Messaging while a request is pending

Webhook tickets use the same **two-way thread relay**. Open the **Thread** RHS
from the card, not a new top-level channel or DM message.

- **Approver:** ask in the approval Thread
- **Requester:** see `Message from @admin:` in your DM Thread with the bot
- **Reply:** answer in that DM Thread; the approval Thread shows `Reply from @you:`
- **Edit:** edits sync for messages relayed after this feature; older mirrored messages without a mapping need a new reply to correct

<p>
<img src="images/shared/mattermost-thread-approver-ask.png" alt="Approval Thread" width="300">
<img src="images/shared/mattermost-thread-requester-dm.png" alt="Requester DM" width="720">
<img src="images/shared/mattermost-thread-relay-back.png" alt="Relay back" width="300">
</p>

Always reply inside the ticket DM Thread, not a new root message to the bot.
Threads stay open after approve/deny for follow-ups.

---

## Approving requests

All standalone webhook requests post to
**`mattermost-webhook-requests`**. They use **two-step approval** (security +
system, two different people). The card shows both status lines.

<img src="images/webhook-request/mattermost-webhook-approval-card.png" alt="Webhook approval card" width="720">

Before either step, Approve checks that the requester is still active, the
channel still exists and isn't archived, the requester is still in it (System
Admins excepted), and an outgoing webhook's channel is still public. If not, you'll get a private message saying so (for
example *~town has been archived. Deny this request instead.*) and the request
and its steps stay as they were, so deny it.

When both steps are filled, the final approval creates the webhook. On success
the requester gets a DM with:

- The **webhook URL** (incoming)
- Confirmation that the outgoing webhook is live (outgoing)

<img src="images/webhook-request/mattermost-webhook-dm.png" alt="Webhook URL DM" width="720">

If an incoming webhook URL can't be delivered to the requester, the hook is
**deleted automatically** so no unowned secret endpoint is left live.

**Deny** closes the ticket and notifies the requester by DM.

### System Admin note

Requests from System Admins are queued like any other. Nobody can approve
either step of their own request, so a System Admin's request needs a security
approver and a different System Admin (or one other System Admin when the
approver mode is System Admins only).

If webhook creation fails after both steps, the card stays pending with an error
so the final approver can retry.

---

## Admin setup

| Setting | Purpose |
|---------|---------|
| **Approval team** | Owns `mattermost-webhook-requests`. Required. |
| **Allow webhook requests** | Enables incoming/outgoing entry points. Default **on**. |
| **Two-step approver settings** | Same security pool as bot requests; the system step is always a System Admin. |

See the [Admin Guide](admin-guide.md) for attribute setup and the full settings
reference.
