# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.9.0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.8.0...v0.9.0) (2026-12-22)


### Features

* add custom user-group create and manage requests. ([391c44d](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/391c44d6e16246719c02bf47076ec4f9a4141f9a))
* bot questionnaire renewal when the template changes ([895df51](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/895df517da025007ac9bb8c016229f5485862b27))
* bot questionnaire renewal when the template changes ([dd0e652](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/dd0e6521f1c15a9f7ac414c2959459f1745b78ac))
* custom user-group create and manage requests ([07f7236](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/07f723605707c2bc4785abf4bfc5a74c1698e238))
* seed security approvers into the audit channel by default. ([3c1411a](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/3c1411abed726af400510c35fae91cab95e2ccbc))


### Bug Fixes

* address CodeRabbit follow-ups on user-group manage flow. ([fa43473](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/fa43473586b4e62de3103ce4978b96760f167e84))
* address Jack [#135](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/135) blockers on audit notes and TA eviction. ([bdbdb72](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/bdbdb729d5979b6cc54b7985ca0f6d137fbbe133))
* address Jack follow-ups on bot transfer re-enable gating. ([8a69aaf](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8a69aaf0d0a3d43941c97f097d2e856ac6ebfec2))
* align new-install defaults claim constant after [#132](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/132) rebase. ([9b10383](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/9b10383519fc480e7910242c99a695fab8033c1b))
* assert approve-failed audit via the side-note reply. ([c7f6e99](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c7f6e993b2252b92a3e5d20de6c4a211bdaa7dc8))
* close [#134](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/134) user-group review findings after rebase onto [#132](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/132). ([73e2d76](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/73e2d7687de4cfcbcbf7bd52b806cde2ed26a996))
* close Jack [#135](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/135) round-2 audit mapping and eviction gaps. ([a7437c6](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/a7437c6ac4c93eb0e2aa5c194cfdaa44bfa1fa69))
* close remaining [#132](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/132) CodeRabbit findings on defaults and TwoStep UI. ([79cdc5d](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/79cdc5d8ee9bbd799e19cf39d31f5d7507567925))
* fail closed on prior-install KV read errors; stop migrations after preserve rollback. ([08aa2bf](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/08aa2bfb6093a46235a7a89f1c926fcdca9c3ec3))
* green [#134](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/134) CI after rebase onto main. ([83d3c7a](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/83d3c7aaf88d155deb60a0a3670506196bfc552e))
* green user-group CI and drop whole-group remove. ([c7b3259](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c7b3259c275aa0c486cc7c4f3af7d1886a765b5c))
* harden HA Terms preserve and transfer audit wording. ([0822fb9](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0822fb96633f6870b3d6b8b73753a30597489241))
* harden one-card audit updates and close [#135](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/135) review findings. ([f9708a0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/f9708a06296255a0909b32926b3b49df7e9c8378))
* harden two-step audit seeding after security rescan. ([19629b2](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/19629b20f44b7279d3bfcf0a6fa60c756dbf1653))
* harden user-group authz and manage exclusivity. ([622cdd3](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/622cdd3acae636404e5141df55004761a0c9e2b3))
* lease the user-group manage slot through fulfill and restore. ([93285d9](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/93285d9f8adbfe9fd9656395766e014fa3fdeb14))
* match transfer audit note text in e2e. ([7c905fa](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/7c905fa301cc6902c363f2ce875f9d5a4f3c09a6))
* one audit-channel card per request (no reply spam) ([a8d5957](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/a8d5957d4f7d1c192989636321af7fce54dbc1eb))
* one audit-channel card per request, updated in place. ([3b97bde](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/3b97bdefdbb48c38d849a5294da1939a00b27a98))
* only block delayed Submitted from overwriting later audit cards. ([9c774c8](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/9c774c81b1b8e01d95916c3650e1fef0040cca04))
* only re-enable transferred bots after owner deactivation. ([76c2301](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/76c2301217469d0b047c18dd7daca8d0a6ad72f7))
* questionnaire renewal review findings ([17ddf57](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/17ddf57607278b008362d6640b5a4603daaf8789))
* questionnaire renewal review round 2 ([ed63f43](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ed63f43df0c35c6302f09ca5a8a9b095c91336ac))
* questionnaire renewal review round 3 ([b6afaa8](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/b6afaa8f593a1648678f60a601b04b0271fd5446))
* questionnaire renewal review round 4 ([21dbfb1](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/21dbfb1da287a2b4c749d307be17a001b5b2790b))
* re-enable bots disabled by owner deactivation on transfer. ([d08bd58](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/d08bd586b47f31a3331a567cc6ac340b80d1fc4b))
* refuse expired-holder takeover over a live fulfill lease. ([6be1a0d](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/6be1a0d5edcfef342d8850892a0c5d9291e6f88c))
* revoke tokens before re-enabling transferred bots. ([44d00ed](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/44d00ed0d90b2e56a46312b7ccf919115336e459))
* reword transferActionPast comment to clear misspell lint. ([9130aee](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/9130aeec1570a1225a01cbd48fc9fbbf59c1772d))
* run SA-mode bot/webhook eviction through sync. ([1c314fb](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/1c314fb26e3bf78e46297b7ba6ecb964628b12a5))
* serialize audit cards and let step progress clear refusals. ([2b75511](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/2b7551116efe13afd767015ba7fcf9743b6b40e1))
* stop posting ticket-thread replies to the audit channel. ([86a1edb](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/86a1edbc1e7a8c1557262aae60d57fd7c49c6b37))
* Terms preserve before defaults re-entry; DocsBanner-only top settings. ([dab0c72](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/dab0c720f910f6ade0ce03b894a94635b436bc6e))
* use getBotsIncludeDeleted for retired-bot assert. ([eb57eef](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/eb57eef3519db4513f6b337419a625696d6529c5))
* user-group UX polish, create members, and console docs order. ([e5cf25a](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/e5cf25a830dff28c11a6508e21bb442fd5aa36bd))


### Dependencies

* **actions:** bump the actions-minor-patch group with 7 updates ([7da282d](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/7da282d1dd8b228b457278905e5c37171ab22ce9))
* **e2e:** bump the e2e-minor-patch group in /e2e with 3 updates ([ca8485a](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ca8485ad104c0a612e8580bc0c5bcdddb5d3c2af))
* **go:** bump the go-minor-patch group with 2 updates ([f9618d6](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/f9618d66b90c2edc511916d7d5dfb6b3170a66b4))
* **npm:** Bump sass from 1.109.0 to 2.1.0 in /webapp ([db0e0f5](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/db0e0f546fc9190867ef4f127aa40a8ee989e160))
* **npm:** bump the npm-minor-patch group in /webapp with 7 updates ([da31622](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/da31622209e5174c725d08dca2acb13b2890712a))

## [0.8.0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.7.1...v0.8.0) (2026-12-17)


### Features

* bot questionnaire PDF, custom templates and backup owner ([#115](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/115)) ([4f9d546](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/4f9d546028c29a3e0ea4852d4da0d033bb6d9a53))


### Bug Fixes

* 120 CI: gofmt case-keys test; e2e pin Terms off. ([494636c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/494636cf4dc950669291e6ee7b1dd31cdf1c89e5))
* 120 CI: gofmt case-keys test; e2e pin Terms off. ([b789310](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/b789310f73213a577ee8ae53e967aedc71abca71))
* 120 CI: stub Terms preserve KV and admin settings count. ([351fa39](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/351fa392134931a435563ae38ed5d73178db9dfe))
* 120 CI: stub Terms preserve KV and admin settings count. ([2cc93aa](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/2cc93aa06061878eb4e2850b6ae56f8ba1f2ba31))
* 120: run Terms preserve before other SavePluginConfig migrations. ([cda65b5](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/cda65b597a93882c4f97a5b1003ed2c8848e2bcf))
* 128 CI and manage authz: require live bot owner. ([c3793eb](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c3793eb8ec87169e0ec865e3a98b4555274e72be))
* 128 CI and manage authz: require live bot owner. ([d3a16e1](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/d3a16e1c1cbdf857c135b2d8ffff58cadaa265d2))
* 128 review: manage approve rechecks, opaque webhook icons. ([1f0e7e8](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/1f0e7e80c51c21bc33f351aaa22884ecc127dbec))
* 128 review: manage approve rechecks, opaque webhook icons. ([2a1a751](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/2a1a751bc030684fd0c6f37c75687db43c839c5f))
* 129 eslint: blank line before Transfer tile comment. ([56b8d7c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/56b8d7cd0024eb3e32551df9b0aa4197a9ace646))
* 129 review: transfer tile gates, bug DM fallback, docs. ([fef2298](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/fef22988ca6dcdf630a872c627846b9bf2b02b37))


### Dependencies

* **actions:** bump the actions-minor-patch group with 3 updates ([#118](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/118)) ([ea9fcbe](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ea9fcbe7c8842accbea24ececc83dff73862f59c))
* **actions:** bump the actions-minor-patch group with 5 updates ([#123](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/123)) ([8611a86](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8611a86378382ea03445bb4a330403079a620d71))
* **e2e:** bump @playwright/test in /e2e in the e2e-minor-patch group ([#119](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/119)) ([10264f9](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/10264f9e7b5bf517840f2f344f2d614346956b9b))
* **e2e:** bump the e2e-minor-patch group in /e2e with 2 updates ([#125](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/125)) ([89b4941](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/89b4941223b331666f6106e69210105ed851efac))
* **go:** bump github.com/mattermost/mattermost-plugin-agents/v2 ([#116](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/116)) ([8127c4b](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8127c4bb5b93140fbf575084ddeb4feefa653473))
* **go:** bump the go-minor-patch group across 1 directory with 3 updates ([#131](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/131)) ([d8d1bda](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/d8d1bdadc5381be95b3deac3c04d1c110bbe4a21))
* **npm:** bump the npm-minor-patch group in /webapp with 4 updates ([#117](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/117)) ([24f9df4](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/24f9df4c46e75ed65535cfd135458591e5bc37d8))
* **npm:** bump the npm-minor-patch group in /webapp with 6 updates ([#124](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/124)) ([09f8c99](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/09f8c99817818d60727c4e90206065701c3d6d26))

## [Unreleased]

### Changed

* **Require bot Terms acceptance** defaults to **off** (opt-in) for fresh installs. Upgrades that already had Request Hub settings but never persisted this toggle keep Terms **on** (one-shot migration). Explicitly saved `true`/`false` values are unchanged. Terms can now be a multi-section pack (built-in or custom); invalid custom JSON blocks new bot submissions until fixed instead of silently using the built-in pack. API/form bot submits must send `compliance_section_hashes` (section id → SHA-256) in addition to `compliance_text_hash`; pack-hash-only clients are refused.
* **+ menu channel override** only replaces native **Create new channel** when the user lacks create-public and create-private permission on the current team. Default installs that still grant those permissions to members no longer see an unconditional **Request new channel** takeover.

## [0.7.1](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.7.0...v0.7.1) (2026-12-01)


### Bug Fixes

* don't treat a failed /config load as "channel requests on" in the sidebar readiness check ([4d08930](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/4d08930b6255247711667dbee81c0f50823cff24))
* only take over the sidebar "Create new channel" when a channel request can be submitted ([83a3f23](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/83a3f23cac3bac4029be624472ed0ba365d0f85d))
* only take over the sidebar "Create new channel" when a channel request can be submitted ([9779acd](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/9779acd9d3778b8e6d65be6083179da73806fbfd))
* Security spreadsheet bot inventory export (0.7.1) ([#106](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/106)) ([0741964](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/074196477de1dfbb8dde7d26af54ab84b0093710))


### Dependencies

* **actions:** bump the actions-minor-patch group with 6 updates ([#110](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/110)) ([7802df0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/7802df0d41374f25616bba7b123d23ede6c3caa7))
* **e2e:** bump @types/node in /e2e in the e2e-minor-patch group ([#111](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/111)) ([ed2e52e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ed2e52ec1c3cac13b17f43ef1cd3e5e3d020b6c0))
* **go:** bump github.com/mattermost/mattermost/server/public ([#108](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/108)) ([ac125ec](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ac125ecc5bfa771c828034c1d851f87e2d515cda))
* **go:** bump github.com/modelcontextprotocol/go-sdk ([#107](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/107)) ([97363c8](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/97363c849880c0e10d80dbd14bb00166c03d139c))
* **npm:** bump the npm-minor-patch group in /webapp with 4 updates ([#109](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/109)) ([6ccaa88](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/6ccaa88a89aca71b2e4f72e1ca070bae0a5f7b6c))

## [0.7.0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.6.2...v0.7.0) (2026-11-23)


### Features

* argument forms, prefixes and help for /mattermost-request-hub ([6b066ea](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/6b066ea7bc3a8c41030d46a39648c503a291f9fb))
* audit exports are requests by default, with export types and a required reason ([60b2407](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/60b24074503056a1455e114e73ff69dab93db3fe))
* audit history window and security approver export requests ([313d20e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/313d20e6ea62ad67a3b98c3303de8026478806ca))
* bookmark the docs in every request channel ([2d90bba](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/2d90bbaa4b2eff41a0fbd1202d6f6b56779ce6ea))
* bot access tokens expire after a year by default ([ae0a362](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ae0a362873f9a02266031b56b5e0e018effd72d3))
* bot forensic export traces one bot's channels and posts over a date range ([968a97e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/968a97e7f03f40652329132f273f515bfdbf480f))
* bot inventory export as PDF, CSV or JSON ([46e707c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/46e707c973122675b94261e4fb25b31473f9df26))
* bot requesters accept a compliance statement before submitting ([d8ab5ef](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/d8ab5efb60b323472194a4e62e7297793122861c))
* bot requests declare purpose, privilege, ingestion and environment, and name a home channel ([7f586e8](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/7f586e898c15b8729f0c6a0b60cd3651f2bf796c))
* channel defaults per prefix, team names on per-team channels, setup on Approval team change ([#101](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/101)) ([a51730c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/a51730cfa5d5905a064801643c7d5f60909f3505))
* full audit trail for every request ([cad31ba](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/cad31ba69fdcce69dcfa02d6de4f55d3fac6577d))
* full audit trail for every request ([09f9d17](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/09f9d170e126e8c73bf2aa6a6af57eea82b2b981))
* remind requesters before bot tokens expire; lifetime in months ([273758e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/273758e9135f3eadb8a83dfdc2abbb082af31b1f))
* request limits, slash-command decisions, exercise mode, token expiry and e2e suite ([a1da723](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/a1da7237f1fe17b73077cda7a00ff2afdc3485d3))
* simplify two-step pools, rewrite bot form, fix inventory owners ([1176533](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/11765330aa20616e6b6e752e9b0768aeab3bb370))
* team's own Team Admins approve Team Admin requests; opt-in approval-team Team Admins for team creation ([5d05c0f](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/5d05c0f0e6aaa0df3235c1802dfe9c91a1100976))


### Bug Fixes

* add the approval team's Team Admins to the shared approval channel ([fa0351e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/fa0351ea4c26b95c392894ca997c5f9d8c15bf07))
* address review on coverage tooling, injected-item matching and outgoing webhook gating ([b212ce2](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/b212ce200cffb07cb50578270cbb6516d84d2154))
* adopt approval channels a System Admin or bot made; opt-in custom approver groups ([a2ff303](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/a2ff303d16b0e49416f2ff0a36a797ea00aacd7c))
* adopt approval channels only from this plugin's bot, require the compliance hash ([bac2842](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/bac2842286a20cc48bfa7134337503b22bb68053))
* approval, input and settings rules for every request type ([#61](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/61)) ([ac726a3](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ac726a3105e467cbd40a61d0c27abc4d9fa18b88))
* block nominees from approving their own promotion; detect archived approval channels; update approval copy ([0cb7bff](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0cb7bff1a2e0a47fc38f6339650135ff70a15cdb))
* bugs found by the e2e suite; docs: bot token expiry needs Mattermost 11.9 ([23d2a13](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/23d2a13623309b529e6f58307e4d88ae4d53dd78))
* create bot tokens through the plugin API; check webhook permission before the final approval ([256a2ad](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/256a2ad68b1a43b1e7637fafe9c6be786773d440))
* **deps:** bump golang.org/x/net to v0.62.0 for GO-2026-6860 ([0411216](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/04112164878a598e176b873eaa0111819fa94e2f))
* don't shadow appErr in submitRequest's name check ([3431f73](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/3431f73d809d5368dcbf4c992e79b3cb5e2802a6))
* escape slash-command replies, clearer quote and empty-list errors, forgive missing prefix hyphen ([b54b561](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/b54b5613f341ad83276ad053431ca863d9443614))
* find approver attributes in the pre-rename property group ([aa96d14](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/aa96d1485c7e41cfabd8ec6558913710006d77fb))
* gate custom security groups, serve hosting codes, fix CI ([d99810e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/d99810ea836237986d2630af5483d847e8c43171))
* hold just-reserved pending entries, prune long-expired ones, renew the migration claim ([b3df7f3](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/b3df7f3fa2196196777d8956020d89102067ff27))
* limit Team Admin approvals to System Admins and opt-in approval-team Team Admins ([7f2f474](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/7f2f4741e76312cbe9e1cc875d371164a7c543e8))
* pin CodeQL 2.27.2 checksums; leave the migration claim alone when renewal errors ([8ac75e1](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8ac75e16b76c972f73f5bc94e3761396a597c10b))
* re-check already-Team-Admin and already-on-team nominees at approval ([d54ebd6](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/d54ebd6e8345207dcff4e82cf9789a3161d4729b))
* read dialog user pickers as lists, refuse taken names at submit, cap callback URLs at 1020 bytes ([795f1f6](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/795f1f61ca71e1f9e5297aac506399d3976e1b09))
* refuse nominees who are already Team Admins or already on the team ([ac40bd0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ac40bd0fc5a8d866f34391c1b09d9cb319f00913))
* show unknown users and prefixes as inline code in replies ([00c081f](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/00c081f8fbb738238c199a56c45bb3549b3ff1c3))
* trap focus in the bot form's nested dialogs, reset Audit history on close, update audit help ([88f8505](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/88f8505b821123db43cafe82738cc6d20f9c9f2c))
* **webapp:** close the team and channel menus from inside the menu ([36da4bd](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/36da4bd55abefe20fed328fe197215ff1a2c5eae))


### Dependencies

* **actions:** bump the actions-minor-patch group across 1 directory with 5 updates ([20bd1b8](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/20bd1b881d37a6ad042cf8d68f1924953f9eef96))
* **actions:** bump the actions-minor-patch group across 1 directory with 7 updates ([#105](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/105)) ([cbc7aab](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/cbc7aab5bcc7cd012f7a459c7827cfa7ef62e22a))
* **e2e:** bump @types/node from 24.19.2 to 26.6.6 in /e2e ([#91](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/91)) ([e4f19cf](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/e4f19cf36b1ad42c1d45fdc6bd252de3c433db2b))
* **e2e:** bump the e2e-minor-patch group across 1 directory with 3 updates ([#90](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/90)) ([e91bb88](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/e91bb883844048d93f5c1cf8415558c1dd3dd840))
* **go:** bump github.com/mattermost/mattermost/server/public ([8d39a17](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8d39a17d16d706eb5f13c2ffb88228aca24c9aeb))
* **go:** bump the go-minor-patch group across 1 directory with 3 updates ([#89](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/89)) ([2081208](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/2081208d83e57cdc4b8f9c410b820060a4dfea67))
* **npm:** bump the npm-minor-patch group across 1 directory with 10 updates ([#102](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/102)) ([d2a42fe](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/d2a42fe0fa3548a5907b345d7caef60c49ee8289))
* **npm:** bump the npm-minor-patch group across 1 directory with 8 updates ([d98bfd3](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/d98bfd3cb4739dc45c72462fab277736158e434e))
* **npm:** bump the npm-minor-patch group in /webapp with 4 updates ([#104](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/104)) ([3bde8a2](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/3bde8a222f1b16768eeae0993877fd0ba6dfd9a1))

## [0.6.2](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.6.1...v0.6.2) (2026-10-23)


### Bug Fixes

* **ci:** bump Node to 20.18 and run Playwright on PRs ([692c85c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/692c85c53ef54afded01c902aac7365da2a8a953))
* **ci:** bump Node to 20.18 and run Playwright on PRs ([58ac949](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/58ac9496bfa915d8d18c4df3c3699eec0da3d6ca))
* **ci:** bump Node to 20.19 for rolldown native bindings ([145dca7](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/145dca791695033ce4f873e98b57c159b9ea8b7a))

## [0.6.1](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.6.0...v0.6.1) (2026-10-23)


### Bug Fixes

* **webapp:** clear eslint and tsc so release check-style passes ([5ea2c2b](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/5ea2c2b32005fd8c05582d465c90d2cb5eac9a4b))
* **webapp:** clear eslint/tsc and gate PRs on webapp lint ([1154d55](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/1154d55e6854580709c7f471b07b1c44924f6117))

## [0.6.0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.5.2...v0.6.0) (2026-10-21)


### Features

* add sidebar category placement and compact resolved approval cards ([ee6774d](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ee6774da98777b51febaaea1bd50df4634f34227))
* add two-step bot/webhook approvals, per-type toggles, and PR45 hardening ([039c06f](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/039c06fa84a824e34caf805c5ac3987b34a2447e))
* channel-admin request + tab-complete pickers + config cleanup ([8c0bb82](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8c0bb827cc7ea888714efadabe43057eef996a12))
* channel-admin requests (menu + Members-panel button) and orphaned-channel guard ([#15](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/15)) ([fc6e85e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/fc6e85e2370c0547d561225ed5586d18f0a40e49))
* click-ops system console + prefix editor + member picker ([672f0e3](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/672f0e312cbe9a0d6f030a57ebf4952a159bd27b))
* color-code audit channel posts like approval outcomes ([1c48df9](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/1c48df92fc429e8b2fecd47991ff78ddb3b7a6aa))
* complete Request Hub with membership/guest flows and security hardening ([2154f60](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/2154f600b1cf47e02d882426d3ae5c8cb09bef18))
* expand plugin to full request hub with team, bot, and webhook request types ([8dc1b80](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8dc1b8092277994402381f6142efc014ce41c234))
* link audit log entries back to the approval ticket thread ([0131464](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0131464a6300297430e2b16a8cc2af99c4010bfc))
* Mattermost Request Hub — membership/guest, docs, and security hardening ([429fe20](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/429fe20cbc2c3207d8ff6a88d7e1c9796254c172))
* sync two-step channel access and restructure request docs ([797b224](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/797b224ed854f63bb4c00bc569830125827dd06f))
* **webapp:** MemberPicker with avatars, badges, and MM-native sections ([f1c4b90](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/f1c4b90d79714051b7869ec2e00c101e82d72cfe))


### Bug Fixes

* address CodeRabbit and Copilot review findings on PR [#71](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/71) ([157038c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/157038ce95326f3a93e048548e19bc067160b25d))
* address lint failures and Copilot review findings ([8397ab6](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8397ab6502eb2fa6d59bf25678d86badc5d542d8))
* address second-pass CodeRabbit and Copilot findings ([211554b](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/211554b2bddf637e9c1e327d6206c47d37090783))
* avoid double @ when formatting requester in audit lines ([8284a65](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8284a6571de622961bbb1fa7ce1141ad1751867c))
* block two-step self-approval and dead team-rail + ([becdf59](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/becdf59f7bf1e6d5e094bd795c3af59de3568075))
* **build:** build Go tools with the module's toolchain ([#51](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/51)) ([0849591](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/08495910158c08779f53102de550f8c348e79a60))
* **ci:** bump Go to 1.26.10 for GO-2026-6809 ([c4da99c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c4da99ceaefc4cc54e631d64658e5251a28a0b93))
* **ci:** least-privilege secrets + correct SARIF ref on release call ([82c7f3a](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/82c7f3a3d9bb83cfeb54c816b54d2190ef29ac18))
* **ci:** publish release assets via reusable workflow ([56dc238](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/56dc238e407cea57d4e6c8fee4e7a527e70f430e))
* **ci:** publish release assets via reusable workflow ([0cc42d6](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0cc42d6e5c1b3ba5ef82d658087ba63d25614080))
* correct stale fork references (alertmanager/template leftovers) ([c302569](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c3025691b71e42b68bb1d49cd246355c131bf71b))
* correct stale fork references (alertmanager/template leftovers) ([15cbe50](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/15cbe5017889485a80fd05ced2d72cc6b066595a))
* **dependabot:** drop include:scope on go/npm so bumps land in changelogs ([4f1cf8d](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/4f1cf8d72ee99c6f33a2161d9b6ac93f440b3e6b))
* **dependabot:** drop include:scope on go/npm to keep changelogs working ([818fda4](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/818fda40cc0148a652c08da7fa9dadcff0647d0b))
* **deps:** bump Go deps to clear HIGH CVEs blocking the Grype gate ([c2ca69e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c2ca69e11e40ff59844baf545d63026e1e2c368a))
* **deps:** match the template's Go deps and Grype ignore ([c39aea7](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c39aea728597f24aa3546f8d5785b689542efe19))
* drop duplicate Approved/Denied line above audit cards ([2a04ac6](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/2a04ac61ec877c9bc8ab485dadbdf684a3abd44f))
* gofmt server/http.go for golangci-lint ([13d1f45](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/13d1f4531bb63b159fcd15ae3db09ba6f667d667))
* harden channel-request auth/validation and unbreak the webapp toolchain ([#20](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/20)) ([923647b](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/923647bae8a873a13dc00d8db2755d0d9febeb4b))
* keep claim cards pending when reload fails ([3cc33f9](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/3cc33f9431d063d62a2ebb40f99bb263192c4494))
* **lint:** resolve golangci-lint findings so the lint gate passes ([22c6a7b](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/22c6a7bd6d65281838b2aa71a38ca13844524284))
* loud two-step Approve blocks without breaking later clicks ([8c9142c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8c9142cd680b3e09982347dcc3f4ab421139058c))
* preserve requester and ticket details when squashing approvals ([3e94481](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/3e94481ce606f65f859bc583b649fe63c06c18f9))
* remove unused userIsTwoStepChannelApprover for golangci-lint ([ee629ab](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ee629ab2c8ecadfef46f1c2eb9a2fa2195587eaa))
* SearchUsers Limit=0 returns nothing, use explicit Limit=50 ([fc01236](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/fc012361c0c98a8b6a71d24b0991def0e4265cca))
* **webapp:** MemberPicker autocomplete now handles @-prefix + escapes modal clip ([0dd4367](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0dd4367a7a6a80fe616cc64e9b0aabba8211f61d))
* **webapp:** pin @playwright/test to 1.62.1 to match experimental-ct-react ([#53](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/53)) ([9611c99](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/9611c99b7445748ecb74f422e2a2e64e280e554f))


### Dependencies

* **actions:** bump actions/download-artifact ([#56](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/56)) ([90ad88a](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/90ad88a4c7e7ca4de976c8a15b78294e51fed07a))
* **actions:** Bump actions/setup-go from 5.5.0 to 6.5.0 ([c38c197](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c38c19739a80ee323d8e9c20ea2d02d334bc8f4d))
* **actions:** bump actions/setup-go from 6.5.0 to 7.0.0 ([1f7b265](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/1f7b265bb59901d5cadb0b6523ddce5b94177523))
* **actions:** Bump actions/upload-artifact from 4.4.3 to 7.0.1 ([9edbc92](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/9edbc92a847dbf20ff282176a9aef43c446369f4))
* **actions:** Bump anchore/scan-action from 5.2.0 to 7.4.0 ([ff3c366](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ff3c366a08570493c236530f99b63870e1345038))
* **actions:** Bump googleapis/release-please-action from 4.2.0 to 5.0.0 ([09304a2](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/09304a2ac0451209596466a5df85ab06c8363e45))
* **actions:** bump the actions-minor-patch group across 1 directory with 5 updates ([4031d52](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/4031d5216d87061e61269a59c4498631d5ac93e2))
* **actions:** bump the actions-minor-patch group across 1 directory with 7 updates ([#46](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/46)) ([ceb2f47](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ceb2f476e57c884829044e074722221b90b7961a))
* **actions:** bump the actions-minor-patch group with 4 updates ([60a63e3](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/60a63e3e40b06f09cf13d8aaf90a8d21d329d8bb))
* **actions:** Bump the actions-minor-patch group with 5 updates ([0e28b27](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0e28b278cea1f433970e63cec86ed8b8202919c8))
* **actions:** Bump the actions-minor-patch group with 5 updates ([8146156](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8146156e2a773ebeb5399f6f1454453d0c98563d))
* **go:** bump indirect Go modules to clear high-severity Grype findings ([#50](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/50)) ([bc04c64](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/bc04c64c6e49294f6ec0e50b6a66db8653bf6079))
* **go:** bump the go-minor-patch group across 1 directory with 2 updates ([#38](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/38)) ([59f2efc](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/59f2efcc6d33570f857d373455baa72c4698d490))
* **npm:** bump the npm-minor-patch group across 1 directory with 13 updates ([711f9ff](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/711f9ff949eb536774783d8b89c06b98674ae575))
* **npm:** bump the npm-minor-patch group across 1 directory with 13 updates ([#44](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/44)) ([0bd72be](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0bd72be03d90d256b554f28388a4e0a22a20d21b))
* **npm:** Bump the npm-minor-patch group in /webapp with 2 updates ([cb41d0c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/cb41d0ca964ea206bb8c0e784864cab70b60d9da))
* **npm:** bump the npm-minor-patch group in /webapp with 3 updates ([c32c27d](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c32c27dc655a593fc9095ccb8b4b407fe7d0dc02))
* **npm:** bump the npm-minor-patch group in /webapp with 5 updates ([#54](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/54)) ([f13f411](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/f13f411f9a3498f68acabb808da198b8d1e513aa))
* **npm:** Bump typescript from 6.0.3 to 7.0.2 in /webapp ([c132307](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c13230720b64a614afc1d04b8a5f43e0d4a14e5e))

## [0.3.0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.2.1...v0.3.0) (2026-08-04)


### Features

* channel-admin requests (menu + Members-panel button) and orphaned-channel guard ([#15](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/15)) ([fc6e85e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/fc6e85e2370c0547d561225ed5586d18f0a40e49))


### Bug Fixes

* **deps:** bump Go deps to clear HIGH CVEs blocking the Grype gate ([c2ca69e](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c2ca69e11e40ff59844baf545d63026e1e2c368a))
* harden channel-request auth/validation and unbreak the webapp toolchain ([#20](https://github.com/MattermostFederal/mattermost-plugin-request-hub/issues/20)) ([923647b](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/923647bae8a873a13dc00d8db2755d0d9febeb4b))


### Dependencies

* **actions:** bump actions/setup-go from 6.5.0 to 7.0.0 ([1f7b265](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/1f7b265bb59901d5cadb0b6523ddce5b94177523))
* **actions:** bump the actions-minor-patch group across 1 directory with 5 updates ([4031d52](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/4031d5216d87061e61269a59c4498631d5ac93e2))
* **actions:** Bump the actions-minor-patch group with 5 updates ([0e28b27](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0e28b278cea1f433970e63cec86ed8b8202919c8))
* **npm:** bump the npm-minor-patch group across 1 directory with 13 updates ([711f9ff](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/711f9ff949eb536774783d8b89c06b98674ae575))
* **npm:** Bump the npm-minor-patch group in /webapp with 2 updates ([cb41d0c](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/cb41d0ca964ea206bb8c0e784864cab70b60d9da))
* **npm:** Bump typescript from 6.0.3 to 7.0.2 in /webapp ([c132307](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c13230720b64a614afc1d04b8a5f43e0d4a14e5e))

## [0.2.1](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.2.0...v0.2.1) (2026-07-06)


### Bug Fixes

* **dependabot:** drop include:scope on go/npm so bumps land in changelogs ([4f1cf8d](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/4f1cf8d72ee99c6f33a2161d9b6ac93f440b3e6b))

## [0.2.0](https://github.com/MattermostFederal/mattermost-plugin-request-hub/compare/v0.1.0...v0.2.0) (2026-07-06)


### Features

* channel-admin request + tab-complete pickers + config cleanup ([8c0bb82](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8c0bb827cc7ea888714efadabe43057eef996a12))
* click-ops system console + prefix editor + member picker ([672f0e3](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/672f0e312cbe9a0d6f030a57ebf4952a159bd27b))
* **webapp:** MemberPicker with avatars, badges, and MM-native sections ([f1c4b90](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/f1c4b90d79714051b7869ec2e00c101e82d72cfe))


### Bug Fixes

* **lint:** resolve golangci-lint findings so the lint gate passes ([22c6a7b](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/22c6a7bd6d65281838b2aa71a38ca13844524284))
* SearchUsers Limit=0 returns nothing, use explicit Limit=50 ([fc01236](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/fc012361c0c98a8b6a71d24b0991def0e4265cca))
* **webapp:** MemberPicker autocomplete now handles @-prefix + escapes modal clip ([0dd4367](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/0dd4367a7a6a80fe616cc64e9b0aabba8211f61d))


### Dependencies

* **actions:** Bump actions/setup-go from 5.5.0 to 6.5.0 ([c38c197](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/c38c19739a80ee323d8e9c20ea2d02d334bc8f4d))
* **actions:** Bump actions/upload-artifact from 4.4.3 to 7.0.1 ([9edbc92](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/9edbc92a847dbf20ff282176a9aef43c446369f4))
* **actions:** Bump anchore/scan-action from 5.2.0 to 7.4.0 ([ff3c366](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/ff3c366a08570493c236530f99b63870e1345038))
* **actions:** Bump googleapis/release-please-action from 4.2.0 to 5.0.0 ([09304a2](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/09304a2ac0451209596466a5df85ab06c8363e45))
* **actions:** Bump the actions-minor-patch group with 5 updates ([8146156](https://github.com/MattermostFederal/mattermost-plugin-request-hub/commit/8146156e2a773ebeb5399f6f1454453d0c98563d))

## [Unreleased]

### Added
- Initial plugin template.
