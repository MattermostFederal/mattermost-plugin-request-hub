# Design: Bot + webhook self-service

**Status:** decisions locked (P0), revised 2026-12-14 evening  
**Stacked on:** #126 (`fix/respect-channel-create-permissions`) → #120 → `main`  
**Goal:** Make Request Hub a self-service path for **bot owners** to create bots, attach one or more webhooks, and later change an existing bot (token, webhooks, channel membership) under the same governance model, reusing the existing **Bot token lifetime** + reminder workflow.

This document is the product and engineering contract for follow-up implementation PRs. It does not ship behavior by itself.

---

## Decisions locked

| # | Topic | Decision |
|---|--------|----------|
| 1 | Who can **manage** | **Owner only** (not backup owner). |
| 2 | Hooks per ticket | **Multi-hook allowed** (0..N incoming and/or outgoing in one ticket). Soft cap **5 total hooks per ticket** (protect approvers/API; raise later if needed). Secret DM lists **each** webhook’s **display name** and **channel**. |
| 3 | Webhook channel rule | Each hook’s channel must be one the **bot is (or will be) a member of** for that ticket. Membership changes are separate ops; no “hook into a channel the bot is not in.” |
| 4 | Token lifetime / rotate | Use existing System Console **Bot token lifetime** (1–12 months, **default 12**). Every RH-issued token (create or rotate) gets that expiry, the expiry DM text, KV tracking, and the **existing reminder workflow** (weekly from ~1 month out, daily in the last week, final on expiry). Manage “rotate/issue token” is how owners renew when reminders fire (replacing “ask a System Admin / request a new bot” in the reminder copy over time). **Previous token:** leave valid unless/until owner revokes it (Mattermost allows multiple tokens); new token starts a **new** lifetime clock from issue time. |
| 5 | Bots outside RH index | **Out of scope** for owner manage (including most plugin-created bots). See note after implementation sketch. |
| 6 | Failed hook in a multi-hook ticket | **Simple sequential best-effort:** create hooks in order; on failure **stop**, keep hooks already created, leave card **pending** with “created K of N; failed on \<name\>/\<channel\>: \<reason\>”; retry creates **only the remainder**. Do **not** roll back the bot or earlier hooks. DM secrets only for hooks that succeeded (name + channel each). |
| 7 | UI naming / entry | Hub entry: **Bot requests**. Modal modes: **Request a new bot** \| **Update a bot I own**. |

---

## Problem today

| Gap | Today |
|-----|--------|
| New bot + webhooks | Token + at most one incoming and one outgoing; not a clear multi-channel list. |
| Existing bot | Transfer exists; no owner update for rotate token / add hooks / membership. |
| Token renew | Reminders exist; path is System Admin or “request a new bot,” not owner update. |
| Standalone webhooks | Separate path; little shared validation with bot-attached hooks. |

---

## Mattermost constraints

1. **One incoming webhook ≈ one target channel.** Multi-channel ⇒ multiple webhook objects in one ticket (under the soft cap).
2. **Outgoing webhooks:** public channels only.
3. **Membership ≠ webhook.** Product rule: hook channel ∈ bot membership for that ticket.
4. Hook API create still uses the **final approver session**; secrets DM to the owner/requester with **name + channel** per hook.

---

## Token lifetime and reminders (existing design — do not reinvent)

Already shipped:

- Setting: **Bot token lifetime** (`BotTokenLifetimeMonths`), 1–12, default **12**.
- On issue: token expires after that many months (MM 11.9+); DM includes expiry date.
- Index: bot + requester + expiry (never the token value).
- Reminders: weekly from a month before expiry → daily in the last week → one message when expired. If requester is gone, System Admins get reminders. Stops if bot deleted/disabled.
- Older MM: no server-side expiry; setting/reminders no-op.

**Self-service update** plugs in as the renew path:

1. Reminder tells the owner to open **Bot requests → Update a bot I own → issue/rotate token** (copy change in a later PR).
2. Approved rotate creates a **new** token with **current** System Console lifetime (not “extend the old one”).
3. New token is tracked for reminders like any RH-issued token.
4. Old token stays valid until revoked (owner/System Console). Owner can hold two tokens briefly during cutover.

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

Picker: RH index where `owner_id == me` only.

| Action | Notes |
|--------|--------|
| Issue / rotate access token | New token + lifetime setting + reminder index; old left valid. |
| Add webhook(s) | Up to soft cap per ticket; channel ∈ current membership. |
| Add / remove channel membership | Enables or retires hook eligibility. |
| Change home | Two-step; update inventory. |
| Transfer / disable / delete | Fold or gate carefully (later phases). |

### Shared webhook composition

```text
WebhookSpec { type, channelID, displayName, description, callbackURL? }
WebhookBuilder UI  → new bot, update bot, standalone webhook
WebhookValidator   → membership rule when bot-scoped; outgoing public-only; cap
WebhookProvisioner → sequential create; stop on error; DM name+channel; audit ids only
```

---

## Why a hook create can fail (and what we do)

Examples: approver lacks webhook permission in that team; channel archived or no longer public (outgoing); name conflict; transient API error.

**Simple rule (decision 6):**

```text
for each hook in order:
  try create
  on success → record id, queue DM (name + channel)
  on failure → stop; card pending with K of N + error; retry = remaining only
```

Bot and earlier hooks stay. No compensating delete of successful hooks in v1 (simple). Approver retries when the environment is fixed.

---

## Phased delivery

| Phase | Scope |
|-------|--------|
| **P0** | This RFC |
| **P1** | Shared builder + **multi-hook** on new bot; membership-gated channels; sequential provision + pending remainder; DMs with name+channel; token still uses lifetime setting |
| **P2** | **Update a bot I own**: picker, multi-hook add, token rotate wired to lifetime + reminder index; reminder copy points here |
| **P3** | Membership add/remove + change home |
| **P4** | Standalone webhook uses shared builder |
| **P5** | Retire hooks, disable bot, Agents, exercise; optional adopt / Terms-grace |

---

## Non-goals (v1)

- Instant mutate without approval.
- Backup owner manage.
- Owner manage of non-RH / plugin-owned bots (see below).
- Auto-revoke previous token on rotate.
- Roll back bot or successful hooks when a later hook fails.
- One webhook URL targeting many channels.

---

## Implementation sketch (P1+)

**Server**

- Payload: `webhooks: []WebhookSpec` (cap 5).
- `bot_manage` owner-only against index.
- Provisioner loop with remainder-on-retry state on the request record.
- Token issue/rotate: `BotTokenLifetimeMonths`, expiry index, reminder job unchanged.

**Webapp**

- Multi-row `WebhookBuilder`; membership-filtered channel pickers.
- Modes + **Bot requests** labeling.

**Docs**

- Bot / webhook / admin guides; reminder text → update path.

---

## Success criteria

- Owner creates a bot with **two** hooks in **two** member channels in one ticket; DM lists each name + channel.
- If the second hook fails, first hook and bot remain; card pending; retry creates only the second.
- Token issue/rotate respects **Bot token lifetime** and existing reminders.
- Owner-only update picker; backup owner cannot manage.
- Non-RH bots absent from picker.

---

## Plugin-owned and other non-RH bots (answer after P0 doc work)

Mattermost bots created by **other plugins** (or System Console outside RH) are not in the RH bot index. Same as decision 5 for v1: **they do not appear under “Update a bot I own.”**

Why:

- RH does not know owner/backup, declaration, Terms, or which tokens/hooks it issued.
- The **plugin** that created the bot usually owns its lifecycle (create/disable/token). Fighting that with RH manage invites split-brain.

Later options (not v1):

1. **Stay out of scope** — plugin bots stay plugin-managed; RH only manages RH-created bots.
2. **System Admin adopt** — explicit claim into RH index after Terms/questionnaire; then owner manage applies. High trust; audit “adopted from plugin/external.”
3. **Never adopt plugin bots** — detect plugin/bot-account metadata and refuse adopt so RH cannot steal another plugin’s bot.

Recommendation: **(1) for v1**, design adopt as **(2) System Admin–only** if a customer ever needs RH governance over a pre-existing bot, and **refuse silent adopt of bots still owned by an active plugin** unless that plugin is gone or an admin force-adopts with acknowledgment.
