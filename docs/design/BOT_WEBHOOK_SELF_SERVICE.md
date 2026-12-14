# Design: Bot + webhook self-service

**Status:** draft (RFC)  
**Stacked on:** #126 (`fix/respect-channel-create-permissions`) → #120 → `main`  
**Goal:** Make Request Hub a fully self-service path for bot owners to create bots, attach webhooks (one or many channels), and later change an existing bot (token, webhooks, channel membership) without leaving the governance/approval model.

This document is the product and engineering contract for follow-up implementation PRs. It does not ship behavior by itself.

---

## Problem today

| Gap | Today |
|-----|--------|
| New bot + webhooks | One bot ticket can ask for token + at most one incoming and one outgoing webhook (home/channel-centric). |
| Multi-channel webhooks | No first-class “this bot posts to channels A and B via separate hooks” on create. |
| Existing bot | Transfer exists; there is no owner-facing “manage my bot” flow for rotate token, add webhook, join/leave channel. |
| Standalone webhooks | Separate form/approval path; little shared UI/validation with bot-attached webhooks. |
| Ownership | Final approver’s session often creates hooks; requester ownership of hooks vs bot is easy to confuse. |

Users expect: “I own this bot → I can request the integrations that hang off it, including later changes.”

---

## Mattermost constraints (important)

Request Hub cannot invent webhook semantics Mattermost does not have:

1. **One incoming webhook ≈ one target channel** (channel lock / default channel). “Webhook in multiple channels” means **multiple webhook objects**, not one URL that fans out.
2. **Outgoing webhooks** are channel-scoped and **public channels only**.
3. **Bot channel membership** is separate from webhooks. Adding a bot to a channel does not create a webhook; creating a webhook does not always require the bot to be a member (incoming posts as the creating user / hook config; product should still add the bot where the UX implies “bot lives here”).
4. **Who “creates” the hook in the API** is whoever’s session runs `CreateIncomingWebhook` / `CreateOutgoingWebhook` (today: final approver). Secrets still DM to the requester. Self-service must keep two-step approval unless an admin setting later allows owner auto-approve for narrow ops (out of v1).

---

## Product vision

### Mode switch on the bot request UI

At the top of the bot modal:

- **New bot** (current flow, extended)
- **Existing bot I manage** (new)

“Manage” = requester is **owner** or **backup owner** on the Request Hub bot index (not “any bot I can see”). System Admins may need a separate admin path later; v1 is owner/backup only.

### New bot (extended)

Keep declaration + Terms + questionnaire as today, then:

- Optional access token (unchanged).
- **Webhooks section (shared builder):**
  - Add 0..N incoming and 0..N outgoing rows.
  - Each row: type, display name, description, **channel** (required).
  - Channel picker: channels the requester is in (and, for outgoing, public only).
  - If the bot will be a member of multiple channels (home + extras), the UI lists those as **suggested** targets; user can still pick any allowed channel.
  - Explicit choice: single webhook vs multiple (just “add another” is enough; no special mode required).
- **Channel membership on create:** home channel required; optional additional channels to add the bot to on approval (separate from webhook rows).

### Existing bot (manage)

After picking a managed bot, show current snapshot (username, home, membership summary, known RH-tracked hooks/token metadata — never secret values). Actions as **one change-set request** (two-step unless noted):

| Action | Notes |
|--------|--------|
| Rotate / issue access token | New token DM; optional revoke previous RH-issued token if we still track it. |
| Add incoming webhook(s) | Shared webhook builder; channels constrained as above. |
| Add outgoing webhook(s) | Same; public channel only. |
| Add bot to channel(s) | Membership only. |
| Remove bot from channel(s) | Block removing last home? Prefer “change home” then remove. |
| Change home channel / team | Higher trust; keep two-step; update inventory. |
| Update display name / description / purpose | Optional; may be local-only vs MM bot profile fields. |
| Disable / delete bot | Explicit dangerous action; System Admin–heavy approval. |
| Transfer ownership | Already partially exists; fold into manage UI. |

UI should make it obvious this is still a **request**, not instant mutate (unless a future admin toggle allows low-risk ops).

### Standalone webhook requests (composition)

Companies that only want webhooks reuse the **same webhook builder** and validation:

- Standalone: “create hook in channel X” (today).
- Optional later: “create hook **as** / **for** bot Y I manage” (ties inventory + membership checks).

Shared module (conceptual “OOP” / composition):

```text
WebhookSpec { type, channelID, displayName, description, callbackURL? }
WebhookBuilder UI  → used by BotNew, BotManage, WebhookStandalone
WebhookValidator   → channel type, membership, name length, outgoing public-only
WebhookProvisioner → create via approver session, DM secret, audit, index
```

Bot flows own **lists of WebhookSpec** plus bot identity. Webhook standalone owns **one** WebhookSpec (v1) or a short list (v1.1).

---

## Additional use cases to cover

Beyond what you listed:

1. **Backup owner acts while owner is OOO** — same manage list for backup owner; audit who filed.
2. **Replace a leaked incoming URL** — “rotate webhook” = create new + disable/delete old (two-step; confirm).
3. **Move hook to another channel** — Mattermost often means create new + delete old; model as that.
4. **Bot left channel but hook remains** — manage UI shows orphan hooks; offer re-add bot or retire hook.
5. **Multi-team bot** — home team vs webhooks in another team; require requester membership on each target.
6. **Agent/MCP** — `request_bot_manage` / extend `request_webhook` with bot_id + multi-spec (after UI solid).
7. **Exercise mode** — seed manage tickets and multi-hook create.
8. **Audit / inventory** — export must show N hooks per bot; forensic already scans webhook channels.
9. **Denial / partial apply** — if 3 hooks requested and 2nd create fails, card stays pending with retry (same as today for bot extras).
10. **Compliance / Terms** — manage ops that issue secrets (token/webhook) should re-assert acceptance or a short “I still own this bot” checkbox.
11. **Name collision** — same display name in same channel refused (today’s pending-duplicate rules extended per channel).
12. **Quota** — pending-per-user counts: one manage ticket = one pending slot, or count each hook? Prefer **one ticket = one slot** with N ops inside.

---

## Approval model

**v1 recommendation:** every create/manage change-set that creates secrets or changes membership still uses **existing two-step bot/webhook approval** (security then system). Route:

- New bot / manage-with-hooks → `mattermost-bot-requests` (or keep manage on bot channel even if only hooks).
- Pure standalone webhook → `mattermost-webhook-requests`.

Card body lists the full change-set (hooks, channels, token yes/no) so approvers see blast radius.

**Later (optional admin setting):** “Owner self-serve low-risk ops” (e.g. add bot to a channel they already admin) without two-step — not in v1.

---

## Phased delivery

| Phase | Scope | Outcome |
|-------|--------|---------|
| **P0** | This RFC + open questions locked | Agreed contract |
| **P1** | Shared `WebhookSpec` + multi-row webhook UI on **new bot** only; provision N hooks on approve; docs | Multi-channel via N hooks on first pass |
| **P2** | **Existing bot** mode: picker (owned/backup), add hooks + token rotate | Core self-service |
| **P3** | Channel add/remove + change home on manage | Membership self-service |
| **P4** | Standalone webhook form uses shared builder; optional “for bot I manage” | DRY + company webhook-only policy |
| **P5** | Rotate/retire hooks, disable bot, Agents tools, exercise | Hardening |

Each phase is its own PR stacked toward `main` after #120/#126.

---

## Open questions (need decisions before P1 code)

1. **Who is “manage”?** Owner only, or owner **or** backup owner? (Recommend both.)
2. **Max hooks per request?** Soft cap (e.g. 5 incoming + 5 outgoing) to protect approvers and API.
3. **On new bot, must webhook channels ⊆ bot membership list?** (Recommend: if webhook channel chosen, auto-include bot membership for that channel on approve.)
4. **Outgoing hooks in manage:** only channels the bot is already in, or any public channel the requester is in (and we add the bot)?
5. **Token rotate:** revoke old RH token automatically, or leave old valid until owner revokes in System Console?
6. **Bots not in RH index** (created outside Request Hub): out of scope for manage, or adopt/claim flow?
7. **Partial failure:** fail entire change-set vs apply successful ops and leave remainder pending?
8. **UI entry points:** Hub tile “Manage a bot” vs only toggle inside Request a Bot?

---

## Non-goals (v1)

- Instant mutate without approval.
- One Mattermost webhook URL targeting many channels.
- Letting arbitrary users manage bots they do not own/backup.
- Full Integrations-page replacement for System Admins.
- Editing arbitrary third-party webhooks not created through Request Hub.

---

## Implementation sketch (for P1+)

**Server**

- Extend bot request payload: `webhooks: []WebhookSpec`, optional `extra_channel_ids`.
- New request kind or bot subtype: `bot_manage` with `bot_user_id` + `ops: []ManageOp`.
- Index: list bots for user where `owner_id|backup_owner_id == me`.
- Provisioner loop: create each hook; on failure leave card pending with structured error; audit each hook id (never URL).

**Webapp**

- Extract `WebhookBuilder` from `RequestBotModal` / webhook modals.
- Bot modal top: `mode: 'new' | 'manage'`.
- Manage: async bot picker → op checkboxes → shared builder.

**Docs**

- Update `BOT_REQUEST_GUIDE.md`, `WEBHOOK_REQUEST_GUIDE.md`, admin guide approval tables.

---

## Success criteria

- Owner can request a new bot with webhooks in **two different channels** in one ticket.
- Owner can open manage, pick their bot, request an additional webhook without creating a second bot.
- Standalone webhook path shares validation with bot-attached hooks (no divergent rules).
- Approvers always see the full change-set; secrets still only in auto-delete DMs.
- Inventory/audit remain truthful for N hooks per bot.
