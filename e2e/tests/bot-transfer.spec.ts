import {actionIds, createAttribute, setAttribute} from '../helpers/bots';
import {expect, test} from '../helpers/fixtures';
import {ADMIN, REQUEST_CHANNELS, cardRequestId, uid, type RequestHub} from '../helpers/requesthub';
import {
    SYSTEM_ADMIN_MODE,
    createApprovedBot,
    historyEvents,
    pendingBotTransferIds,
    requestHistory,
    storedBotTransfer,
    submitBotTransfer,
    transferableAssets,
} from '../helpers/transfer';

const getPost = async (hub: RequestHub, postId: string) => (await hub.client(ADMIN)).getPost(postId);

const DUPLICATE_BOT_TRANSFER = "there's already a pending transfer/retire ticket for this bot";

test.describe('bot transfer / retire', () => {
    test('owner transfers a bot to a new owner without rotating the token', async ({hub}) => {
        const {requester, username, botId} = await createApprovedBot(hub, {requestToken: true});
        const newOwner = await hub.createUser();
        const admin = await hub.client(ADMIN);
        const tokensBefore = await admin.getUserAccessTokensForUser(botId) as Array<{id: string; is_active?: boolean}>;
        expect(tokensBefore.length).toBeGreaterThan(0);
        const tokenIdsBefore = tokensBefore.map((t) => t.id).sort();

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
            await expect.poll(async () => (await admin.getBot(botId)).owner_id).toBe(newOwner.id);
            await expect.poll(async () => (await getPost(hub, card.id)).message).toContain('transferred');
            expect(actionIds(await getPost(hub, card.id))).toEqual([]);
            expect(await storedBotTransfer(hub, requestId)).toBeUndefined();
            expect(await pendingBotTransferIds(hub, requester.id)).not.toContain(requestId);

            const tokensAfter = await admin.getUserAccessTokensForUser(botId) as Array<{id: string; is_active?: boolean}>;
            expect(tokensAfter.map((t) => t.id).sort()).toEqual(tokenIdsBefore);
            expect(tokensAfter.every((t) => t.is_active !== false)).toBe(true);

            const h = (await requestHistory(hub, requestId))!;
            expect(h.kind).toBe('bot_transfer');
            expect(h.status).toBe('approved');
            expect(await historyEvents(hub, requestId)).toEqual(expect.arrayContaining(['submitted', 'approved']));
            // Audit channel cards use the decision note (no Request ID footer).
            // Match transfer wording so we do not hit the earlier create audit.
            await hub.findAudit(`bot @${username} transferred for @${requester.username}`);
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
            const admin = await hub.client(ADMIN);
            await expect.poll(async () => {
                try {
                    await admin.getBot(botId);
                    return 'active';
                } catch (err) {
                    const status = (err as {status_code?: number}).status_code;
                    if (status === 404) {
                        return 'gone';
                    }
                    throw err;
                }
            }).toBe('gone');
            // Client4.getBot has no include_deleted flag; fetch the bot by id instead of
            // paging getBotsIncludeDeleted() (page 0 can miss the retired bot).
            const deletedRes = await fetch(
                `${hub.mm.url()}/api/v4/bots/${botId}?include_deleted=true`,
                admin.getOptions({method: 'get'}),
            );
            expect(deletedRes.status).toBe(200);
            const deleted = await deletedRes.json() as {delete_at?: number};
            expect(deleted.delete_at).toBeGreaterThan(0);

            const assets = await transferableAssets(hub, requester.username);
            expect(assets.bots.find((b) => b.asset_id === botId)).toBeUndefined();
            expect((await requestHistory(hub, requestId))?.kind).toBe('bot_transfer');
            expect((await requestHistory(hub, requestId))?.status).toBe('approved');
        });
    });

    test('a deactivated owner marks the bot orphaned and SysAdmin can transfer it', async ({hub}) => {
        const {requester, username, botId} = await createApprovedBot(hub);
        const newOwner = await hub.createUser();
        const approver = await hub.createUser({systemAdmin: true});
        const admin = await hub.client(ADMIN);
        await admin.updateUserActive(requester.id, false);

        try {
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
                const card = await hub.findCardIn(REQUEST_CHANNELS.bot, 'bot transfer/retire request');
                const requestId = cardRequestId(card);
                expect(await hub.slash(approver.username, `approve ${requestId}`)).toContain('Fully approved');
                await expect.poll(async () => (await admin.getBot(botId)).owner_id).toBe(newOwner.id);
            });
        } finally {
            await admin.updateUserActive(requester.id, true);
        }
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
                expect((await requestHistory(hub, requestId))?.status).toBe('withdrawn');
                expect(await historyEvents(hub, requestId)).toEqual(expect.arrayContaining(['submitted', 'step_approved', 'withdrawn']));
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
            let requestId = '';
            try {
                const second = await submitBotTransfer(hub, requester.username, {
                    bot_user_id: botId, action: 'retire',
                });
                expect(second.error).toBe(DUPLICATE_BOT_TRANSFER);

                const card = await hub.findCardIn(REQUEST_CHANNELS.bot, `@${username}`);
                requestId = cardRequestId(card);
            } finally {
                if (requestId) {
                    expect(await hub.slash(requester.username, `withdraw ${requestId}`)).toMatch(/withdrawn|Withdrawn/i);
                }
            }
        });
    });
});
