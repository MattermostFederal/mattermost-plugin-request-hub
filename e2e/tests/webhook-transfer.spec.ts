import {createAttribute, setAttribute} from '../helpers/bots';
import {expect, test} from '../helpers/fixtures';
import {ADMIN, PLUGIN_ID, REQUEST_CHANNELS, cardRequestId, uid, type RequestHub} from '../helpers/requesthub';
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
        // recreate requires the new owner to already be in the webhook's channel
        await (await hub.client(ADMIN)).addToChannel(newOwner.id, channelId);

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
                const assets = await transferableAssets(hub, newOwner.username);
                return assets.webhooks.some((w) => w.display_name === displayName && w.owner_id === newOwner.id);
            }).toBe(true);
            expect((await hooksNamed(hub, displayName)).incoming.length).toBeGreaterThanOrEqual(1);
            expect((await history(hub, requestId))?.kind).toBe('webhook_transfer');
        });
    });

    test('owner retires and recreates an outgoing webhook under a new owner', async ({hub}) => {
        const {requester, channelId, displayName, transferHandle, callbackURL} = await createApprovedOutgoingWebhook(hub);
        const newOwner = await hub.createUser();
        await (await hub.client(ADMIN)).addToChannel(newOwner.id, channelId);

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

            await expect.poll(async () => (await hooksNamed(hub, displayName)).outgoing.length).toBeGreaterThanOrEqual(1);
            const ow = (await hooksNamed(hub, displayName)).outgoing[0] as {callback_urls?: string[]; callback_url?: string};
            expect([...(ow.callback_urls ?? []), ow.callback_url ?? ''].join(',')).toContain('example.com');
            void callbackURL;
            expect((await history(hub, requestId))?.status).toBe('approved');
        });
    });

    test('reassign is refused on Mattermost 11.x and allowed_actions omit it', async ({hub}) => {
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
                expect((await history(hub, requestId))?.status).toBe('withdrawn');
                expect(await eventsOf(hub, requestId)).toEqual(expect.arrayContaining(['submitted', 'step_approved', 'withdrawn']));
                expect((await hooksNamed(hub, displayName)).incoming.length).toBeGreaterThanOrEqual(1);
            });
        } finally {
            await admin.deleteCustomProfileAttributeField(securityField);
        }
    });

    test('audit export can filter webhook_transfer rows', async ({hub}) => {
        const {requester, displayName, transferHandle} = await createApprovedIncomingWebhook(hub);
        await hub.withPluginConfig({...SYSTEM_ADMIN_MODE, allowdirectauditexport: true}, async () => {
            const res = await submitWebhookTransfer(hub, requester.username, {
                hook_id: transferHandle, action: 'retire_only',
            });
            expect(res.error).toBeUndefined();
            const card = await hub.findCardIn(REQUEST_CHANNELS.webhook, displayName);
            const requestId = cardRequestId(card);
            expect(await hub.slash(ADMIN, `approve ${requestId}`)).toContain('Fully approved');

            const c = await hub.client(ADMIN);
            const exportRes = await fetch(
                `${hub.mm.url()}/plugins/${PLUGIN_ID}/api/v1/audit/export?kind=webhook_transfer`,
                c.getOptions({method: 'get'}),
            );
            expect(exportRes.status).toBe(200);
            const rows = JSON.parse(await exportRes.text()) as Array<{request_id: string; kind: string}>;
            expect(rows.find((r) => r.request_id === requestId)?.kind).toBe('webhook_transfer');
            expect(rows.every((r) => r.kind === 'webhook_transfer')).toBe(true);
        });
    });
});
