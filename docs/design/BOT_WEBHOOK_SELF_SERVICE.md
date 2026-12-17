# Design: Bot + webhook self-service

**Status:** decisions locked (P0), revised for review feedback 2026-12-15  
**Stacked on:** #126 (`fix/respect-channel-create-permissions`) → #120 → `main`  
**Goal:** Make Request Hub a self-service path for **bot owners** to create bots, attach one or more webhooks, and later change an existing bot (token, webhooks, channel membership) under the same governance model, reusing the existing **Bot token lifetime** and reminder workflow.

This document is the product and engineering contract for follow-up implementation PRs. It does not ship behavior by itself.

**Implementation note:** #128 lands P1-P3 and P5 together (multi-hook create, **Update a bot I own**, membership/home, retire/disable, webhook icons). **P4** (standalone webhook on the shared builder) is deferred. Keep this RFC aligned with what #128 actually ships.

---

## Decisions locked

| # | Topic | Decision |
|---|--------|----------|
| 1 | Who can **manage** | **Owner only.** A backup owner is recorded on the request and in inventory, but has no manage rights; only the owner can manage. Ownership is the live Mattermost bot owner, cross-checked against the RH bot index (see [Owner source of truth](#owner-source-of-truth)). |
| 2 | Hooks per ticket | **Multi-hook allowed** (0..N incoming and/or outgoing in one ticket). Soft cap **5 total hooks per ticket** (protect approvers/API; raise later if needed). Secret DM lists **each** webhook's **display name** and **channel**. |
| 3 | Webhook channel rule | Each hook's channel must be one the **bot is (or will be) a member of** for that ticket. Membership changes are separate ops; no "hook into a channel the bot is not in." |
| 4 | Token lifetime / rotate | Use existing System Console **Bot token lifetime** (1-12 months, **default 12**). Every RH-issued token (create or rotate) gets that expiry, the expiry DM text, KV tracking, and the **existing reminder workflow**. Manage "rotate/issue token" is how owners renew when reminders fire. **Previous token:** stays valid until a **System Admin** revokes it (regular owners usually cannot revoke bot tokens in Mattermost). New token starts a **new** lifetime clock. Reminder tracking follows the **new** token; the old token is not re-tracked unless RH issued it and it remains in the expiry index until expiry or admin revoke. Optional later: "revoke previous on rotate" as a System Admin-only or explicit manage action. |
| 5 | Bots outside RH index | **Out of scope** for owner manage (including most plugin-created bots). See note after implementation sketch. |
| 6 | Failed hook in a multi-hook ticket | **Simple sequential best-effort:** create hooks in order; on failure **stop**, keep hooks already created, leave card **pending** with "created K of N; failed on \<name\>/\<channel\>: \<reason\>"; retry creates **only the remainder**. Do **not** roll back the bot or earlier hooks. DM secrets only for hooks that succeeded (name + channel each). Before retry: re-validate channel exists, not archived, outgoing still public, bot still member, requester still authorized, ownership still valid. Guard double-submit so a second approve cannot create the same remainder twice. |
| 7 | UI naming / entry | Hub entry: **Bot requests**. Modal modes: **Request a new bot** \| **Update a bot I own**. |
| 8 | Hook identifiers in audit / cards / exports | Never store or display the **raw incoming webhook ID** as an identifier. That ID is the secret path segment in `/hooks/<id>`. Use an opaque **TransferHandle** (same pattern as standalone webhook transfer) for audit trail, approval cards, request records, and exports. Provisioner state and inventory may keep Mattermost IDs only in server-side KV, never in user-visible audit text. |

---

## Owner source of truth

- **Live Mattermost bot owner** is authoritative for "who may manage" and for approval re-checks (`liveBotOwnerID` / equivalent).
- The **RH bot index** must agree at submit **and again at approve** (and on retry): index owner is still the requester for manage tickets, bot is not retired/disabled, bot user is live.
- Picker: RH index where live owner is me; **exclude** retired and disabled bots.
- After transfer, ownership and reminder re-key follow the new live owner (see reminders below).

---

## Problem today

| Gap | Today |
|-----|--------|
| New bot + webhooks | Token + at most one incoming and one outgoing; not a clear multi-channel list. |
| Existing bot | Transfer exists; no owner update for rotate token / add hooks / membership. |
| Token renew | Reminders exist; path is System Admin or "request a new bot," not owner update. |
| Standalone webhooks | Separate path; little shared validation with bot-attached hooks. |

---

## Mattermost constraints

1. **One incoming webhook ≈ one target channel.** Multi-channel means multiple webhook objects in one ticket (under the soft cap).
2. **Outgoing webhooks:** public channels only.
3. **Membership ≠ webhook.** Product rule: hook channel ∈ bot membership for that ticket.
4. Hook API create still uses the **final approver session**; secrets DM to the owner/requester with **name + channel** per hook.
5. Incoming webhook **ID is a secret**. Treat it like a credential in logs, audit, cards, and exports.

---

## Token lifetime and reminders (existing design; do not reinvent)

Already shipped:

- Setting: **Bot token lifetime** (`BotTokenLifetimeMonths`), 1-12, default **12**.
- On issue: token expires after that many months (MM 11.9+); DM includes expiry date.
- Index: bot + **reminder recipient** + expiry (never the token value).
- Reminders: weekly from a month before expiry → daily in the last week → one message when expired. **Today:** reminders go to the **requester**, or to System Admins if the requester is gone (`token_reminders.go`). Stops if bot deleted/disabled.
- Older MM: no server-side expiry; setting/reminders no-op.

**Self-service update** plugs in as the renew path, and **must re-key reminders to the current live owner**:

1. Reminder tells the **current owner** to open **Bot requests → Update a bot I own → issue/rotate token** (copy change in a later PR). After transfer, update the expiry-index recipient so reminders do not keep going to the old requester.
2. If the **owner is deactivated** and no live owner remains: fall back to System Admins and require an admin **transfer** (or retire) before owner-manage renew works again. Do not tell a deactivated user to use "Update a bot I own."
3. Approved rotate creates a **new** token with **current** System Console lifetime (not "extend the old one").
4. New token is tracked for reminders like any RH-issued token.
5. Old token stays valid until a **System Admin** revokes it. Owners generally cannot revoke; document that leaked-token response is admin revoke, not "rotate alone."

Greenfield: no RH bots in customer envs yet; index and reminder registration stay clean.

---

## Product vision

### Entry and modes

- **Bot requests** → modal toggle **Request a new bot** / **Update a bot I own**.

### Request a new bot

Declaration + Terms + questionnaire as today, then:

- Optional access token (lifetime from System Console).
- **Webhook list (shared builder):** add rows up to soft cap; each row type, name, description, channel ∈ planned membership; outgoing ⇒ public only.
- Planned membership: home required; optional extra channels (membership ops), which unlock those channels as hook targets on the same ticket.
- On approve: bot → memberships → optional token → hooks **in order** with failure rule in decision 6.
- Token/hook DMs: token with expiry; each successful hook with **name + channel**.

### Update a bot I own

Picker: RH index ∩ live owner is me; exclude retired/disabled.

| Action | Notes |
|--------|--------|
| Issue / rotate access token | New token + lifetime setting + reminder index keyed to **current owner**; old left valid until System Admin revoke. |
| Add webhook(s) | Up to soft cap per ticket; channel ∈ current membership; re-check at approve. |
| Add / remove channel membership | Enables or retires hook eligibility. Removing membership from a channel that still has live RH-managed hooks: refuse or require retire-hooks first (define in P3; do not leave orphan hooks silently). |
| Change home | Two-step; update inventory. |
| Transfer / disable / delete | Fold or gate carefully (later phases; #128 adds owner disable). |

### Shared webhook composition

```text
WebhookSpec { type, channelID, displayName, description, callbackURL? }
WebhookBuilder UI  → new bot, update bot, standalone webhook (P4 deferred)
WebhookValidator   → membership rule when bot-scoped; outgoing public-only; cap
WebhookProvisioner → sequential create; stop on error; DM name+channel;
                     persist Mattermost hook IDs in KV/index for manage/retire;
                     audit/cards/exports use TransferHandle (never raw incoming ID)
```

**Storage:** the bot index must retain enough to manage/retire hooks later (per-hook Mattermost IDs and TransferHandles), not only booleans that a hook exists.

---

## Why a hook create can fail (and what we do)

Examples: approver lacks webhook permission in that team; channel archived or no longer public (outgoing); name conflict; transient API error.

**Simple rule (decision 6):**

```text
for each hook in order:
  try create
  on success → record id + TransferHandle, queue DM (name + channel)
  on failure → stop; card pending with K of N + error; retry = remaining only
```

Before each approve/retry: re-check ownership, bot live, channels, membership, and requester authorization. Bot and earlier hooks stay. No compensating delete of successful hooks in v1 (simple). Approver retries when the environment is fixed. Idempotent remainder: do not recreate hooks already recorded on the request.

---

## Phased delivery

| Phase | Scope | Status vs #128 |
|-------|--------|----------------|
| **P0** | This RFC | This PR |
| **P1** | Shared builder + **multi-hook** on new bot; membership-gated channels; sequential provision + pending remainder; DMs with name+channel; token still uses lifetime setting; TransferHandle for audit | In #128 |
| **P2** | **Update a bot I own**: picker, multi-hook add, token rotate wired to lifetime + reminder index; reminder copy points here; ownership re-check at approve | In #128 |
| **P3** | Membership add/remove + change home | In #128 |
| **P4** | Standalone webhook uses shared builder | **Deferred** (not in #128) |
| **P5** | Retire hooks, disable bot, Agents, exercise; webhook icons keyed safely (not by secret hook ID); optional adopt / Terms-grace | Partially in #128 |

---

## Non-goals (v1)

- Instant mutate without approval.
- A backup owner manage path. A backup owner is recorded on the request and in inventory, but has no manage rights; only the owner can manage.
- Owner manage of non-RH / plugin-owned bots (see below).
- Auto-revoke previous token on rotate (System Admin revoke remains the leak response).
- Roll back bot or successful hooks when a later hook fails.
- One webhook URL targeting many channels.
- Putting raw incoming webhook IDs in audit, cards, or exports.

---

## Implementation sketch (P1+)

**Server**

- Payload: `webhooks: []WebhookSpec` (cap 5).
- `bot_manage` owner-only against **live owner + index**, at submit and approve.
- Provisioner loop with remainder-on-retry state on the request record; store created hook IDs for manage/retire.
- Audit/cards/exports: **TransferHandle** only for incoming hooks.
- Token issue/rotate: `BotTokenLifetimeMonths`, expiry index recipient = current owner, reminder job updated after transfer.

**Webapp**

- Multi-row `WebhookBuilder`; membership-filtered channel pickers.
- Modes + **Bot requests** labeling.

**Docs**

- Bot / webhook / admin guides; reminder text → update path for **current owner**.
- Em dash / en dash free (including `docs/design/`).

**Audit events (name in implement PRs)**

- Manage submit / approve / deny for token rotate, add hooks, membership, disable.
- Requester must be able to see/post in each private hook target channel (same rule as create).

---

## Success criteria

- Owner creates a bot with **two** hooks in **two** member channels in one ticket; DM lists each name + channel.
- If the second hook fails, first hook and bot remain; card pending; retry creates only the second after re-validation.
- Token issue/rotate respects **Bot token lifetime** and reminders to the **current owner**.
- Owner-only update picker; no backup-owner path; retired/disabled excluded.
- Non-RH bots absent from picker.
- Incoming hook secrets never appear as audit "ids."

---

## Plugin-owned and other non-RH bots (answer after P0 doc work)

Mattermost bots created by **other plugins** (or System Console outside RH) are not in the RH bot index. Same as decision 5 for v1: **they do not appear under "Update a bot I own."**

Why:

- RH does not know declaration, Terms, or which tokens/hooks it issued.
- The **plugin** that created the bot usually owns its lifecycle (create/disable/token). Fighting that with RH manage invites split-brain.

Later options (not v1):

1. **Stay out of scope:** plugin bots stay plugin-managed; RH only manages RH-created bots.
2. **System Admin adopt:** explicit claim into RH index after Terms/questionnaire; then owner manage applies. High trust; audit "adopted from plugin/external."
3. **Never adopt plugin bots:** detect plugin/bot-account metadata and refuse adopt so RH cannot steal another plugin's bot.

Recommendation: **(1) for v1**, design adopt as **(2) System Admin-only** if a customer ever needs RH governance over a pre-existing bot, and **refuse silent adopt of bots still owned by an active plugin** unless that plugin is gone or an admin force-adopts with acknowledgment.
