import {actionIds, createAttribute, setAttribute} from '../helpers/bots';
import {expect, test} from '../helpers/fixtures';
import {ADMIN, REQUEST_CHANNELS, cardRequestId, uid, type RequestHub} from '../helpers/requesthub';
import {
    SYSTEM_ADMIN_MODE,
    createApprovedBot,
    pendingBotTransferIds,
    storedBotTransfer,
    submitBotTransfer,
    transferableAssets,
} from '../helpers/transfer';

type History = {kind: string; status: string; events: Array<{event: string}>};

const history = (hub: RequestHub, requestId: string) => hub.kv<History>(`history_${requestId}`);
const eventsOf = async (hub: RequestHub, requestId: string) => ((await history(hub, requestId))?.events ?? []).map((e) => e.event);

const getPost = async (hub: RequestHub, postId: string) => (await hub.client(ADMIN)).getPost(postId);

test.describe('bot transfer / retire', () => {
    test('owner transfers a bot to a new owner without rotating the token', async ({hub}) => {
        const {requester, username, botId} = await createApprovedBot(hub);
        const newOwner = await hub.createUser();

        await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
            const res = await submitBotTransfer(hub, requester.username, {
                bot_user_id: botId,
                action: 'transfer',
                new_owner_user_id: newOwner.id,
                rotate_token: false,
                reason: 'voluntary',
                note: 'e2e handoff',
            });
            expect(res.error, JSON.stringify(res)).toBeUndefined();
            expect(res.message).toContain(`Your request to transfer bot @${username} was submitted`);

            const card = await hub.findCardIn(REQUEST_CHANNELS.bot, `bot transfer/retire request`);
            const requestId = cardRequestId(card);
            expect(await storedBotTransfer(hub, requestId)).toMatchObject({
                requester_id: requester.id, bot_user_id: botId, action: 'transfer', new_owner_user_id: newOwner.id,
            });
            expect(await pendingBotTransferIds(hub, requester.id)).toContain(requestId);

            expect(await hub.slash(ADMIN, `approve ${requestId}`)).toContain('Fully approved');
            await expect.poll(async () => (await (await hub.client(ADMIN)).getBot(botId)).owner_id).toBe(newOwner.id);
            await expect.poll(async () => (await getPost(hub, card.id)).message).toContain('transferred');
            expect(actionIds(await getPost(hub, card.id))).toEqual([]);
            expect(await storedBotTransfer(hub, requestId)).toBeUndefined();
            expect(await pendingBotTransferIds(hub, requester.id)).not.toContain(requestId);

            const h = (await history(hub, requestId))!;
            expect(h.kind).toBe('bot_transfer');
            expect(h.status).toBe('approved');
            expect(await eventsOf(hub, requestId)).toEqual(expect.arrayContaining(['submitted', 'approved']));
            await hub.findAudit(`@${username}`);
        });
    });

    test('owner retires a bot', async ({hub}) => {
        const {requester, username, botId} = await createApprovedBot(hub, {requestToken: true});

        await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
            const res = await submitBotTransfer(hub, requester.username, {
                bot_user_id: botId, action: 'retire', reason: 'voluntary', note: 'e2e retire',
            });
            expect(res.error, JSON.stringify(res)).toBeUndefined();
            expect(res.message).toContain(`Your request to retire bot @${username} was submitted`);

            const card = await hub.findCardIn(REQUEST_CHANNELS.bot, `@${username}`);
            const requestId = cardRequestId(card);
            expect(await hub.slash(ADMIN, `approve ${requestId}`)).toContain('Fully approved');

            await expect.poll(async () => (await getPost(hub, card.id)).message).toContain('retired');
            await expect.poll(async () => {
                const bot = await (await hub.client(ADMIN)).getBot(botId).catch(() => null);
                return bot?.delete_at && bot.delete_at > 0 ? true : bot === null;
            }).toBe(true);

            const assets = await transferableAssets(hub, requester.username);
            expect(assets.bots.find((b) => b.asset_id === botId)).toBeUndefined();
            expect((await history(hub, requestId))?.kind).toBe('bot_transfer');
            expect((await history(hub, requestId))?.status).toBe('approved');
        });
    });

    test('a deactivated owner marks the bot orphaned and SysAdmin can transfer it', async ({hub}) => {
        const {requester, username, botId} = await createApprovedBot(hub);
        const newOwner = await hub.createUser();
        // Orphaned transfer must be submitted by a SysAdmin; a second SysAdmin
        // approves because the submitter cannot approve their own ticket.
        const approver = await hub.createUser({systemAdmin: true});
        await (await hub.client(ADMIN)).updateUserActive(requester.id, false);

        await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
            await expect.poll(async () => {
                const assets = await transferableAssets(hub, ADMIN);
                return assets.bots.find((b) => b.asset_id === botId);
            }).toMatchObject({orphaned: true, owner_active: false, display_name: expect.stringContaining(username)});

            const res = await submitBotTransfer(hub, ADMIN, {
                bot_user_id: botId,
                action: 'transfer',
                new_owner_user_id: newOwner.id,
                rotate_token: true,
                reason: 'owner_deactivated',
            });
            expect(res.error, JSON.stringify(res)).toBeUndefined();
            // Prefer the transfer card title over @username — the create card
            // also mentions the bot and would hand us the wrong request id.
            const card = await hub.findCardIn(REQUEST_CHANNELS.bot, 'bot transfer/retire request');
            const requestId = cardRequestId(card);
            expect(await hub.slash(approver.username, `approve ${requestId}`)).toContain('Fully approved');
            // Owner deactivation disables the bot; transfer must re-enable it
            // so getBot (without include_deleted) sees the new owner.
            await expect.poll(async () => (await (await hub.client(ADMIN)).getBot(botId)).owner_id).toBe(newOwner.id);
        });
    });

    test('requester can withdraw after the security step', async ({hub}) => {
        const {requester, username, botId} = await createApprovedBot(hub);
        const newOwner = await hub.createUser();
        const security = await hub.createUser();
        const securityAttr = uid('sec');
        const securityField = await createAttribute(hub, securityAttr);
        const admin = await hub.client(ADMIN);
        try {
            await hub.withPluginConfig({twostepapprovermode: 'attribute', securityapproverattribute: securityAttr}, async () => {
                await setAttribute(hub, security.id, securityField, 'yes');
                const res = await submitBotTransfer(hub, requester.username, {
                    bot_user_id: botId, action: 'transfer', new_owner_user_id: newOwner.id, rotate_token: false,
                });
                expect(res.error, JSON.stringify(res)).toBeUndefined();
                const card = await hub.findCardIn(REQUEST_CHANNELS.bot, `@${username}`);
                const requestId = cardRequestId(card);

                expect(await hub.slash(security.username, `approve ${requestId}`)).toContain('Approved the security step');
                expect(await hub.slash(requester.username, `withdraw ${requestId}`)).toMatch(/withdrawn|Withdrawn/i);

                expect(await storedBotTransfer(hub, requestId)).toBeUndefined();
                expect(await pendingBotTransferIds(hub, requester.id)).not.toContain(requestId);
                expect((await history(hub, requestId))?.status).toBe('withdrawn');
                expect(await eventsOf(hub, requestId)).toEqual(expect.arrayContaining(['submitted', 'step_approved', 'withdrawn']));
                expect((await admin.getBot(botId)).owner_id).toBe(requester.id);
            });
        } finally {
            await admin.deleteCustomProfileAttributeField(securityField);
        }
    });

    test('disabled toggle refuses a bot transfer submit', async ({hub}) => {
        const {requester, botId} = await createApprovedBot(hub);
        const newOwner = await hub.createUser();
        await hub.withPluginConfig({allowbottransferrequests: false}, async () => {
            const res = await submitBotTransfer(hub, requester.username, {
                bot_user_id: botId, action: 'transfer', new_owner_user_id: newOwner.id,
            });
            expect(res).toEqual({error: 'Bot transfer/retire requests are currently disabled by an administrator.'});
        });
    });

    test('a second pending transfer for the same bot is refused', async ({hub}) => {
        const {requester, username, botId} = await createApprovedBot(hub);
        const newOwner = await hub.createUser();
        await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
            const first = await submitBotTransfer(hub, requester.username, {
                bot_user_id: botId, action: 'transfer', new_owner_user_id: newOwner.id,
            });
            expect(first.error).toBeUndefined();
            const second = await submitBotTransfer(hub, requester.username, {
                bot_user_id: botId, action: 'retire',
            });
            expect(second.error).toMatch(/pending transfer|already/i);

            // Clean up so the shared server does not keep a stuck ticket.
            const card = await hub.findCardIn(REQUEST_CHANNELS.bot, `@${username}`);
            await hub.slash(requester.username, `withdraw ${cardRequestId(card)}`);
        });
    });
});
