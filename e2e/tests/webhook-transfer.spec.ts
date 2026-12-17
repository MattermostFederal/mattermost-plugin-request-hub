import {createAttribute, setAttribute} from '../helpers/bots';
import {expect, test} from '../helpers/fixtures';
import {ADMIN, REQUEST_CHANNELS, cardRequestId, uid, type RequestHub} from '../helpers/requesthub';
import {
    SYSTEM_ADMIN_MODE,
    createApprovedIncomingWebhook,
    createApprovedOutgoingWebhook,
    pendingWebhookTransferIds,
    storedWebhookTransfer,
    submitWebhookTransfer,
    transferableAssets,
} from '../helpers/transfer';
import {hooksNamed} from '../helpers/webhooks';

type History = {kind: string; status: string; events: Array<{event: string}>};

const history = (hub: RequestHub, requestId: string) => hub.kv<History>(`history_${requestId}`);
const eventsOf = async (hub: RequestHub, requestId: string) => ((await history(hub, requestId))?.events ?? []).map((e) => e.event);

const REASSIGN_UNSUPPORTED = "This Mattermost version keeps the original creator on a webhook, so Reassign can't move ownership — use Retire & recreate instead.";

test.describe('webhook transfer / retire', () => {
    test('owner retires an incoming webhook only', async ({hub}) => {
        const {requester, displayName, transferHandle} = await createApprovedIncomingWebhook(hub);

        await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
            const res = await submitWebhookTransfer(hub, requester.username, {
                hook_id: transferHandle, action: 'retire_only', reason: 'voluntary',
            });
            expect(res.error, JSON.stringify(res)).toBeUndefined();
            expect(res.message).toMatch(/submitted for approval/i);

            const card = await hub.findCardIn(REQUEST_CHANNELS.webhook, displayName);
            const requestId = cardRequestId(card);
            expect(await storedWebhookTransfer(hub, requestId)).toMatchObject({
                requester_id: requester.id, action: 'retire_only',
            });

            expect(await hub.slash(ADMIN, `approve ${requestId}`)).toContain('Fully approved');
            await expect.poll(async () => (await hooksNamed(hub, displayName)).incoming).toEqual([]);
            expect((await transferableAssets(hub, requester.username)).webhooks.find((w) => w.display_name === displayName)).toBeUndefined();
            expect((await history(hub, requestId))?.kind).toBe('webhook_transfer');
            expect((await history(hub, requestId))?.status).toBe('approved');
        });
    });

    test('owner retires and recreates an incoming webhook under a new owner', async ({hub}) => {
        const {requester, channelId, displayName, transferHandle} = await createApprovedIncomingWebhook(hub);
        const newOwner = await hub.createUser();
        await (await hub.client(ADMIN)).addToChannel(newOwner.id, channelId);

        const original = (await hooksNamed(hub, displayName)).incoming;
        expect(original).toHaveLength(1);
        const originalId = original[0].id;

        await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
            const res = await submitWebhookTransfer(hub, requester.username, {
                hook_id: transferHandle,
                action: 'retire_recreate',
                new_owner_user_id: newOwner.id,
                reason: 'voluntary',
            });
            expect(res.error, JSON.stringify(res)).toBeUndefined();

            const card = await hub.findCardIn(REQUEST_CHANNELS.webhook, displayName);
            const requestId = cardRequestId(card);
            expect(await hub.slash(ADMIN, `approve ${requestId}`)).toContain('Fully approved');

            await expect.poll(async () => {
                const hooks = (await hooksNamed(hub, displayName)).incoming;
                if (hooks.length !== 1) {
                    return null;
                }
                const hook = hooks[0] as {id: string; user_id?: string};
                if (hook.id === originalId || hook.user_id !== newOwner.id) {
                    return null;
                }
                return hook;
            }).toBeTruthy();

            expect((await transferableAssets(hub, requester.username)).webhooks.find((w) => w.display_name === displayName)).toBeUndefined();
            expect((await transferableAssets(hub, newOwner.username)).webhooks.some(
                (w) => w.display_name === displayName && w.owner_id === newOwner.id,
            )).toBe(true);
            expect((await history(hub, requestId))?.kind).toBe('webhook_transfer');
        });
    });

    test('owner retires and recreates an outgoing webhook under a new owner', async ({hub}) => {
        const {requester, channelId, displayName, transferHandle, callbackURL} = await createApprovedOutgoingWebhook(hub);
        const newOwner = await hub.createUser();
        await (await hub.client(ADMIN)).addToChannel(newOwner.id, channelId);

        const original = (await hooksNamed(hub, displayName)).outgoing;
        expect(original).toHaveLength(1);
        const originalId = original[0].id;

        await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
            const res = await submitWebhookTransfer(hub, requester.username, {
                hook_id: transferHandle,
                action: 'retire_recreate',
                new_owner_user_id: newOwner.id,
            });
            expect(res.error, JSON.stringify(res)).toBeUndefined();
            const card = await hub.findCardIn(REQUEST_CHANNELS.webhook, displayName);
            const requestId = cardRequestId(card);
            expect(await hub.slash(ADMIN, `approve ${requestId}`)).toContain('Fully approved');

            await expect.poll(async () => {
                const hooks = (await hooksNamed(hub, displayName)).outgoing;
                if (hooks.length !== 1) {
                    return null;
                }
                const hook = hooks[0] as {id: string; creator_id?: string; callback_urls?: string[]; callback_url?: string};
                if (hook.id === originalId || hook.creator_id !== newOwner.id) {
                    return null;
                }
                const urls = hook.callback_urls ?? (hook.callback_url ? [hook.callback_url] : []);
                if (urls.length !== 1 || urls[0] !== callbackURL) {
                    return null;
                }
                return hook;
            }).toBeTruthy();
            expect((await history(hub, requestId))?.status).toBe('approved');
        });
    });

    test('reassign is refused on Mattermost 9+ and allowed_actions omit it', async ({hub}) => {
        const {requester, displayName, transferHandle} = await createApprovedIncomingWebhook(hub);
        const newOwner = await hub.createUser();

        const assets = await transferableAssets(hub, requester.username);
        const listed = assets.webhooks.find((w) => w.display_name === displayName);
        expect(listed?.allowed_actions).toEqual(expect.arrayContaining(['retire_recreate', 'retire_only']));
        expect(listed?.allowed_actions ?? []).not.toContain('reassign');

        const res = await submitWebhookTransfer(hub, requester.username, {
            hook_id: transferHandle, action: 'reassign', new_owner_user_id: newOwner.id,
        });
        expect(res).toEqual({error: REASSIGN_UNSUPPORTED});
    });

    test('requester can withdraw a webhook transfer after the security step', async ({hub}) => {
        const {requester, displayName, transferHandle} = await createApprovedIncomingWebhook(hub);
        const security = await hub.createUser();
        const securityAttr = uid('sec');
        const securityField = await createAttribute(hub, securityAttr);
        const admin = await hub.client(ADMIN);
        try {
            await hub.withPluginConfig({twostepapprovermode: 'attribute', securityapproverattribute: securityAttr}, async () => {
                await setAttribute(hub, security.id, securityField, 'yes');
                const res = await submitWebhookTransfer(hub, requester.username, {
                    hook_id: transferHandle, action: 'retire_only',
                });
                expect(res.error, JSON.stringify(res)).toBeUndefined();
                const card = await hub.findCardIn(REQUEST_CHANNELS.webhook, displayName);
                const requestId = cardRequestId(card);

                expect(await hub.slash(security.username, `approve ${requestId}`)).toContain('Approved the security step');
                expect(await hub.slash(requester.username, `withdraw ${requestId}`)).toMatch(/withdrawn|Withdrawn/i);

                expect(await storedWebhookTransfer(hub, requestId)).toBeUndefined();
                expect(await pendingWebhookTransferIds(hub, requester.id)).not.toContain(requestId);
                expect(await eventsOf(hub, requestId)).toEqual(expect.arrayContaining(['submitted', 'step_approved', 'withdrawn']));
            });
        } finally {
            await admin.deleteCustomProfileAttributeField(securityField);
        }
    });
});
