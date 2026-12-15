# Design: Bot + webhook self-service

**Status:** decisions locked (P0)  
**Stacked on:** #126 (`fix/respect-channel-create-permissions`) → #120 → `main`  
**Goal:** Make Request Hub a self-service path for **bot owners** to create bots, attach webhooks (one per ticket), and later change an existing bot (token, webhooks, channel membership) under the same governance model.

This document is the product and engineering contract for follow-up implementation PRs. It does not ship behavior by itself.

---

## Decisions locked (2026-12-14)

| # | Topic | Decision |
|---|--------|----------|
| 1 | Who can **manage** | **Owner only** (not backup owner). Backup owner stays for continuity / inventory, not manage requests. |
| 2 | Max hooks per ticket | **1** (incoming **or** outgoing). Need hooks in two channels → two tickets (create + manage, or two manage). Secret DM must name the **webhook display name** and **channel**. |
| 3 | Webhook channel rule | Hook target channel must be one the **bot is already a member of** (on create: home / membership list for that ticket; on manage: current membership). No “pick any channel and auto-join for the hook.” |
| 4 | Token rotate | **Leave previous token valid.** Issue/DM the new one; owner revokes the old one in System Console (or a later RH “revoke” op) if they want. Greenfield: no RH bots live in customer envs yet, so no migration of existing tokens. |
| 5 | Bots outside RH index | **Out of scope** for manage. See [Non-RH bots and declaration deadlines](#non-rh-bots-and-declaration-deadlines-later) for a later adopt + Terms/use-case refresh policy. |
| 6 | Partial failure | With max 1 hook, multi-hook partial apply is moot. Still: if bot create succeeds and the single hook create fails, keep today’s pattern (card pending, retry hook; do not roll back the bot). See [Why a hook create can fail](#why-a-hook-create-can-fail). |
| 7 | UI naming / entry | **One Hub entry**, toggle inside the modal. Prefer Hub tile / menu label **Bot requests** (covers create + update). Modal title follows mode: **Request a new bot** vs **Update a bot I own**. Avoid “Bot Management” (sounds like instant admin, not a request). |

---

## Problem today

| Gap | Today |
|-----|--------|
| New bot + webhooks | One bot ticket can ask for token + at most one incoming and one outgoing webhook (home/channel-centric). |
| Another channel’s webhook | No owner “add another hook” path short of a standalone webhook request that is not tied to bot ownership. |
| Existing bot | Transfer exists; no owner-facing update flow for rotate token, add webhook, join/leave channel. |
| Standalone webhooks | Separate form/approval path; little shared UI/validation with bot-attached webhooks. |
| Ownership | Final approver’s session often creates hooks; requester ownership of hooks vs bot is easy to confuse. |

Users expect: “I own this bot → I can request the integrations that hang off it, including later changes.”

---

## Mattermost constraints (important)

1. **One incoming webhook ≈ one target channel.** Multiple channels ⇒ multiple webhook objects ⇒ **multiple tickets** under the max-1 rule.
2. **Outgoing webhooks** are channel-scoped and **public channels only**.
3. **Bot channel membership** is separate from webhooks. Product rule (decision 3): requester may only target a channel the bot is already in; membership changes are their own manage ops.
4. **API creator** of the hook is still the final approver’s session; secrets DM to the **owner/requester**. DM text must include webhook **name** and **channel**.

---

## Product vision

### Entry and mode switch

- Hub / More actions / Integrations override label: **Bot requests** (or keep current short label but modal clarifies).
- Modal top toggle:
  - **Request a new bot**
  - **Update a bot I own**

### Request a new bot

Keep declaration + Terms + questionnaire as today, then:

- Optional access token.
- **At most one** webhook (incoming **or** outgoing) via shared builder.
- Channel for that webhook ⊆ channels the bot will join on this ticket (home required; optional extra membership channels are separate fields, still no hook outside membership).
- On approve: create bot → memberships → optional token → optional single hook; DM secrets with clear **name + channel** for the hook.

To get a second channel’s webhook: after the bot exists, file **Update a bot I own** (or a second new-bot is wrong).

### Update a bot I own

Picker: RH-indexed bots where `owner_id == me` only.

Snapshot (no secrets): username, home, membership, RH-tracked hook metadata (name, channel, type, ids).

One change-set per ticket (still two-step approval), with **at most one new hook** if a hook is part of the change-set:

| Action | Notes |
|--------|--------|
| Rotate / issue access token | New token DM; **previous token left valid** (decision 4). |
| Add one incoming **or** one outgoing webhook | Channel ∈ bot membership; public-only for outgoing. |
| Add bot to channel(s) | Membership only (enables a later hook ticket for that channel). |
| Remove bot from channel(s) | Prefer change-home before removing home. |
| Change home channel / team | Two-step; update inventory. |
| Update display name / description / purpose | Optional. |
| Disable / delete bot | Dangerous; System Admin–heavy. |
| Transfer ownership | Fold existing transfer into this UI over time. |

### Standalone webhook requests (composition)

Shared module (composition, not inheritance theater):

```text
WebhookSpec { type, channelID, displayName, description, callbackURL? }
WebhookBuilder UI  → Bot new, Bot update, Webhook standalone
WebhookValidator   → bot membership rule when bot-scoped; public-only outgoing; name limits
WebhookProvisioner → approver session create; DM with name + channel; audit (never URL in audit)
```

Standalone path stays for companies that want webhooks without a bot. Optional later: “for bot I own” checkbox that applies the membership rule and RH indexing.

---

## Why a hook create can fail

Not “hook #2” anymore (max 1). A **single** hook create can still fail after the bot already exists, for example:

- Final approver lacks permission to manage webhooks in that team.
- Channel was archived or made private (outgoing) between submit and approve.
- Display name collision / Mattermost API error / transient network.

Today’s bot flow already handles “bot created, extras failed → card stays pending for retry.” Keep that. We are **not** deleting a successfully created bot because the hook failed.

---

## Non-RH bots and declaration deadlines (later)

**v1:** manage is RH-index only. Bots created outside Request Hub do not appear in “Update a bot I own.”

**Later (not P1):** a possible **adopt / claim** flow:

1. Owner (or System Admin) points at an existing Mattermost bot.
2. Files an adopt request: purpose, backup owner, Terms, questionnaire as required by policy.
3. On approval, RH writes the bot into the index and treats it like an RH bot afterward.

**Declaration / Terms freshness (separate policy epic):**

- Track whether purpose / Terms / questionnaire meet current policy.
- If incomplete or Terms version changed: notify owner; start a **grace window** (default 7 days, admin-configurable).
- If not re-approved in time: **disable RH-issued token and RH-tracked webhooks** (and optionally deactivate the bot), with audit + owner DM.
- This is independent of adopt; it can also apply to RH-native bots when policy tightens.

No customer RH bots exist yet, so we can design index + token tracking cleanly without migration.

---

## Additional use cases

1. **Second channel webhook** — membership manage ticket (if needed) → hook manage ticket (max 1).
2. **Replace leaked incoming URL** — new hook ticket + later retire-old op (P5).
3. **Orphan hook** — bot left channel, hook remains; UI offers re-add bot or retire hook.
4. **Agents/MCP** — after UI: manage + single-hook tools.
5. **Exercise mode** — seed update tickets.
6. **Audit / inventory** — N hooks over time per bot; each secret DM names channel + webhook name.
7. **Terms on secret ops** — short re-assert on update tickets that issue token/webhook.
8. **Pending quota** — one bot-request ticket (new or update) = one pending slot.

Backup owner **cannot** file manage tickets (decision 1). They remain visible on inventory/cards for human continuity only.

---

## Approval model

Every new-bot and update ticket that creates secrets or changes membership uses **existing two-step** approval (security then system).

- New bot / update → `mattermost-bot-requests`.
- Pure standalone webhook → `mattermost-webhook-requests`.

Card lists the change-set (token yes/no, one hook name+channel, membership deltas).

---

## Phased delivery

| Phase | Scope | Outcome |
|-------|--------|---------|
| **P0** | This RFC + decisions locked | Done (this revision) |
| **P1** | Shared `WebhookSpec` + single-hook UI on **new bot**; membership-gated channel; DM includes name+channel; docs | Create path aligned |
| **P2** | **Update a bot I own**: owner picker, add one hook, token rotate (leave old valid) | Core self-service |
| **P3** | Channel add/remove + change home on update | Membership self-service |
| **P4** | Standalone webhook uses shared builder | DRY |
| **P5** | Retire/rotate hooks, disable bot, Agents, exercise; optional adopt + Terms grace epic | Hardening / policy |

Each phase is its own PR stacked toward `main` after #120/#126.

---

## Non-goals (v1)

- Instant mutate without approval.
- More than one webhook per ticket.
- Backup owner manage.
- One webhook URL targeting many channels.
- Manage for bots not in the RH index.
- Auto-revoke on token rotate.
- Full Integrations-page replacement for System Admins.

---

## Implementation sketch (P1+)

**Server**

- Bot create payload: optional single `WebhookSpec` (not a list).
- `bot_manage` (or bot subtype) with `bot_user_id` + ops; owner-only authorization against index.
- Index list for picker: `owner_id == requester`.
- Provisioner: create at most one hook; DM body includes display name + channel display/name; audit ids only.
- Token rotate: create new token, DM it, **do not** revoke previous.

**Webapp**

- Shared `WebhookBuilder` (single row).
- Modal modes + copy: **Bot requests** entry; **Request a new bot** / **Update a bot I own**.
- Channel picker filtered to bot membership (planned membership on create).

**Docs**

- `BOT_REQUEST_GUIDE.md`, `WEBHOOK_REQUEST_GUIDE.md`, admin guide.

---

## Success criteria

- Owner requests a new bot with **one** webhook; DM states webhook **name** and **channel**.
- Owner updates that bot to add a webhook in a **second** channel only after the bot is a member there (separate membership update if needed), one hook per ticket.
- Owner rotates token; old token still works until manually revoked.
- Backup owner does not see bots in the update picker as manageable.
- Non-RH bots do not appear in update picker.
- Approvers see the change-set; secrets only in auto-delete DMs.
