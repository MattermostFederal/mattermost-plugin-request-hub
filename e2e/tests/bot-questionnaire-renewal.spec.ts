// Bot questionnaire renewal, end to end on a real server: a bot approved
// before the questionnaire was required is flagged when it is turned on,
// its owners are told, a template change keeps the deadline, a missed
// deadline deactivates the bot, and an approved renewal stores the new
// answers and reactivates it.
//
// Changing the template flags every bot on the server, so this file runs
// on a server of its own.
import fs from 'node:fs';
import path from 'node:path';

import {QUESTIONNAIRE_FIXTURES, attachmentOf, botName, fieldValue, stageQuestionnaire, submitBot, userNamed} from '../helpers/bots';
import {expect, test} from '../helpers/fixtures';
import {ADMIN, DEFAULT_PLUGIN_CONFIG, PLUGIN_ID, REQUEST_CHANNELS, cardRequestId, type RequestHub} from '../helpers/requesthub';
import {login, openChannel} from '../helpers/ui';

test.use({hubOptions: {name: 'renewal', pluginConfig: DEFAULT_PLUGIN_CONFIG}});

const SYSTEM_ADMIN_MODE = {twostepapprovermode: 'system_admin', allowdirectauditexport: true};
const REQUIRED = {...SYSTEM_ADMIN_MODE, botquestionnairerequired: true, botquestionnairerenewaldays: '1'};

type Renewal = {template_sha256: string; due_since: number; deadline?: number; last_notified_at?: number; deactivated_at?: number; pending_request_id?: string};
type IndexRow = {bot_user_id: string; questionnaire?: {template_sha256: string}; questionnaire_renewal?: Renewal};
type RenewableBot = {bot_user_id: string; username: string; reason: string; deadline?: number; deactivated?: boolean; pending?: boolean};

const click = async (hub: RequestHub, username: string, postId: string, action: 'approve' | 'deny') =>
    (await hub.client(username)).doPostAction(postId, action);

const pluginURL = (hub: RequestHub, route: string) => `${hub.mm.url()}/plugins/${PLUGIN_ID}/api/v1/${route}`;

async function uploadTemplate(hub: RequestHub, fixture: string): Promise<{sha256: string}> {
    const c = await hub.client(ADMIN);
    const res = await fetch(pluginURL(hub, 'bot_questionnaire_template'), c.getOptions({
        method: 'post',
        body: fs.readFileSync(path.join(QUESTIONNAIRE_FIXTURES, fixture)),
        headers: {'Content-Type': 'application/pdf'},
    }));
    expect(res.status).toBe(200);
    return res.json();
}

async function resetTemplate(hub: RequestHub) {
    const c = await hub.client(ADMIN);
    return (await fetch(pluginURL(hub, 'bot_questionnaire_template'), c.getOptions({method: 'delete'}))).status;
}

const indexRow = (hub: RequestHub, botId: string) => hub.kv<IndexRow>(`bot_index_${botId}`);

// Moves a bot's renewal deadline into the past, as if the grace period ran out.
async function expireDeadline(hub: RequestHub, botId: string) {
    const value = 'convert_from(pvalue, \'UTF8\')::jsonb';
    const past = Date.now() - 60_000;
    const out = await hub.mm.psql(
        `UPDATE pluginkeyvaluestore SET pvalue = convert_to(jsonb_set(${value}, '{questionnaire_renewal,deadline}', '${past}')::text, 'UTF8') ` +
        `WHERE pluginid = '${PLUGIN_ID}' AND pkey = 'bot_index_${botId}' RETURNING pkey`,
    );
    expect(out).toBe(`bot_index_${botId}`);
}

const botActive = async (hub: RequestHub, botId: string) => (await (await hub.client(ADMIN)).getUser(botId)).delete_at === 0;

test('a bot approved before the questionnaire renews it, is deactivated when late, and reactivated on approval', async ({hub, page}) => {
    test.setTimeout(180_000);
    const owner = await hub.createUser();
    const username = botName();

    // 1. A bot approved while the questionnaire wasn't required: none on file.
    const botId = await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
        const res = await submitBot(hub, owner.username, {username});
        expect(res.error, JSON.stringify(res)).toBeUndefined();
        const card = await hub.findCardIn(REQUEST_CHANNELS.bot, `@${username}`);
        await click(hub, ADMIN, card.id, 'approve');
        let id = '';
        await expect.poll(async () => {
            id = (await userNamed(hub, username))?.id ?? '';
            return id;
        }).not.toBe('');
        return id;
    });
    expect((await indexRow(hub, botId))?.questionnaire).toBeUndefined();

    let customSHA = '';
    try {
        await hub.withPluginConfig(REQUIRED, async () => {
            // 2. Turning the requirement on flags it and tells both owners.
            const notice = await hub.findDM(owner.username, `Bot **@${username}** needs its bot questionnaire renewed`);
            expect(notice.message).toContain('it has no bot questionnaire on file');
            expect(notice.message).toContain('**Renew Bot Questionnaire**');
            expect(notice.message).toContain(`If it isn't renewed by`);
            await hub.findDM(ADMIN, `Bot **@${username}** needs its bot questionnaire renewed`);

            const flagged = (await indexRow(hub, botId))?.questionnaire_renewal;
            expect(flagged?.deadline).toBeGreaterThan(Date.now());
            const deadline = flagged!.deadline!;

            const listed = await hub.pluginFetch<{bots: RenewableBot[]}>(owner.username, '/api/v1/bot_renewals');
            expect(listed.bots).toEqual([expect.objectContaining({bot_user_id: botId, username, deadline})]);

            const inventory = await hub.pluginFetch<Array<{username?: string; bot_username?: string; questionnaire_status: string}>>(ADMIN, '/api/v1/audit/export?type=bot_inventory');
            const row = inventory.find((r) => (r.username ?? r.bot_username) === username);
            expect(row?.questionnaire_status).toMatch(/^renewal due by \d{4}-\d{2}-\d{2}$/);

            // The hub offers the renewal.
            await login(page, hub, owner.username);
            await openChannel(page, hub, 'town-square');
            await page.locator('i.fa-plug').first().click();
            const hubDialog = page.getByRole('dialog').filter({hasText: 'Mattermost Request Hub'});
            const tile = hubDialog.getByRole('button', {name: /Renew Bot Questionnaire/});
            await expect(tile).toBeEnabled();
            await expect(tile).toContainText('One of your bots must answer the current bot questionnaire');
            await page.screenshot({path: test.info().outputPath('hub-tile.png')});
            await tile.click();
            const modal = page.getByRole('dialog').filter({hasText: 'Renew bot questionnaire'});
            await expect(modal.getByLabel('Bot', {exact: true})).toContainText(`@${username}`);
            await expect(modal.getByRole('link', {name: 'Download questionnaire'})).toHaveAttribute('href', new RegExp(`renew_bot_id=${botId}`));
            await page.screenshot({path: test.info().outputPath('renew-modal.png')});
            await page.keyboard.press('Escape');

            // 3. The deadline runs out, then the template changes: the sweep
            // that change starts deactivates the bot.
            await expireDeadline(hub, botId);
            customSHA = (await uploadTemplate(hub, 'custom_template.pdf')).sha256;
            const off = await hub.findDM(owner.username, `Bot **@${username}** has been deactivated`);
            expect(off.message).toContain('Approving the renewal reactivates the bot.');
            await expect.poll(() => botActive(hub, botId)).toBe(false);
            const late = (await indexRow(hub, botId))?.questionnaire_renewal;
            expect(late?.template_sha256).toBe(customSHA);
            expect(late?.deactivated_at).toBeGreaterThan(0);
            await hub.findAudit(`Deactivated bot @${username}`);

            // 4. The owner renews against the new template.
            const staged = await stageQuestionnaire(hub, owner.username, 'custom_any_bot.pdf');
            const submitted = await hub.pluginFetch<{message: string}>(owner.username, '/api/v1/submit_bot_renewal', {bot_user_id: botId, questionnaire_id: staged});
            expect(submitted.message).toBe(`Your questionnaire renewal for bot @${username} has been submitted for approval. It needs a security approval and a system approval. You'll be notified as each step completes. The bot is reactivated once the renewal is approved.`);
            const card = await hub.findCardIn(REQUEST_CHANNELS.bot, 'questionnaire renewal');
            expect(attachmentOf(card)?.title).toBe('Bot questionnaire renewal');
            expect(fieldValue(card, 'Bot status')).toContain('Deactivated on');
            const requestId = cardRequestId(card);
            expect((await indexRow(hub, botId))?.questionnaire_renewal?.pending_request_id).toBe(requestId);

            // A second one is refused while it waits.
            const again = await stageQuestionnaire(hub, owner.username, 'custom_any_bot.pdf');
            expect(await hub.pluginFetch(owner.username, '/api/v1/submit_bot_renewal', {bot_user_id: botId, questionnaire_id: again}))
                .toEqual({error: `@${username} already has a questionnaire renewal waiting for review.`});

            // 5. Approval stores the answers and reactivates the bot.
            await click(hub, ADMIN, card.id, 'approve');
            await expect.poll(() => botActive(hub, botId)).toBe(true);
            const renewed = await indexRow(hub, botId);
            expect(renewed?.questionnaire?.template_sha256).toBe(customSHA);
            expect(renewed?.questionnaire_renewal).toBeUndefined();
            const done = await (await hub.client(ADMIN)).getPost(card.id);
            expect(done.message).toBe(`✅ Fully approved (security + system) for @${owner.username}. Bot **@${username}** questionnaire renewed and the bot reactivated.`);
            await hub.findDM(owner.username, 'Bot Questionnaire Renewal Approved');
            await hub.findAudit(`Reactivated bot @${username}`);

            const after = await hub.pluginFetch<Array<{username?: string; bot_username?: string; questionnaire_status: string}>>(ADMIN, '/api/v1/audit/export?type=bot_inventory');
            expect(after.find((r) => (r.username ?? r.bot_username) === username)?.questionnaire_status).toBe('current');
            expect((await hub.pluginFetch<{bots: RenewableBot[]}>(owner.username, '/api/v1/bot_renewals')).bots).toEqual([]);
        });
    } finally {
        // The template lives in KV, not the config.
        expect(await resetTemplate(hub)).toBe(200);
    }
});
