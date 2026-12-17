// Helpers for bot/webhook transfer and retire e2e: create an approved asset,
// submit a transfer ticket, list transferable assets, and read KV state.
import {botName, submitBot, userNamed} from './bots';
import {expect} from './fixtures';
import {ADMIN, REQUEST_CHANNELS, cardRequestId, type RequestHub, type TestUser} from './requesthub';
import {createChannel, submitIncoming, submitOutgoing} from './webhooks';

export type SubmitReply = {message?: string; error?: string};

export type TransferableAsset = {
    asset_type: 'bot' | 'webhook';
    asset_id: string;
    webhook_type?: string;
    display_name: string;
    owner_id: string;
    owner_active: boolean;
    orphaned: boolean;
    allowed_actions?: string[];
};

export type TransferableAssets = {
    bots: TransferableAsset[];
    webhooks: TransferableAsset[];
};

export type BotTransferBody = {
    bot_user_id: string;
    action: 'transfer' | 'retire';
    new_owner_user_id?: string;
    new_owner_username?: string;
    reason?: string;
    note?: string;
    rotate_token?: boolean;
};

export type WebhookTransferBody = {
    hook_id: string;
    action: 'reassign' | 'retire_recreate' | 'retire_only';
    new_owner_user_id?: string;
    new_owner_username?: string;
    reason?: string;
    note?: string;
};

export type StoredBotTransfer = {
    id: string;
    requester_id: string;
    bot_user_id: string;
    bot_username: string;
    action: string;
    new_owner_user_id?: string;
    rotate_token?: boolean;
};

export type StoredWebhookTransfer = {
    id: string;
    requester_id: string;
    hook_id: string;
    action: string;
    webhook_type?: string;
    new_owner_user_id?: string;
};

export const SYSTEM_ADMIN_MODE = {twostepapprovermode: 'system_admin'};

export const submitBotTransfer = (hub: RequestHub, username: string, body: BotTransferBody) =>
    hub.pluginFetch<SubmitReply>(username, '/api/v1/submit_bot_transfer_request', body);

export const submitWebhookTransfer = (hub: RequestHub, username: string, body: WebhookTransferBody) =>
    hub.pluginFetch<SubmitReply>(username, '/api/v1/submit_webhook_transfer_request', body);

export const transferableAssets = (hub: RequestHub, username: string) =>
    hub.pluginFetch<TransferableAssets>(username, '/api/v1/transferable_assets');

export const storedBotTransfer = (hub: RequestHub, requestId: string) =>
    hub.kv<StoredBotTransfer>(`bot_transfer_request_${requestId}`);

export const storedWebhookTransfer = (hub: RequestHub, requestId: string) =>
    hub.kv<StoredWebhookTransfer>(`webhook_transfer_request_${requestId}`);

export async function pendingBotTransferIds(hub: RequestHub, userId: string): Promise<string[]> {
    return ((await hub.kv<Array<{id: string}>>(`pending_bot_transfer_${userId}`)) ?? []).map((e) => e.id);
}

export async function pendingWebhookTransferIds(hub: RequestHub, userId: string): Promise<string[]> {
    return ((await hub.kv<Array<{id: string}>>(`pending_webhook_transfer_${userId}`)) ?? []).map((e) => e.id);
}

export async function joinWebhookChannel(hub: RequestHub, ...users: TestUser[]) {
    const admin = await hub.client(ADMIN);
    const channelId = await hub.channelId(REQUEST_CHANNELS.webhook);
    for (const u of users) {
        await admin.addToChannel(u.id, channelId).catch(async (error) => {
            await admin.getChannelMember(channelId, u.id).catch(() => {
                throw error;
            });
        });
    }
}

export type ApprovedBot = {
    requester: TestUser;
    username: string;
    botId: string;
    createRequestId: string;
};

// createApprovedBot submits a bot create request and approves it as Admin in
// system_admin two-step mode. Returns the live bot user id.
export async function createApprovedBot(hub: RequestHub, opts: {requestToken?: boolean} = {}): Promise<ApprovedBot> {
    const requester = await hub.createUser();
    const username = botName();
    let createRequestId = '';
    let botId = '';
    await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
        const res = await submitBot(hub, requester.username, {username, request_token: opts.requestToken});
        expect(res.error, JSON.stringify(res)).toBeUndefined();
        const card = await hub.findCardIn(REQUEST_CHANNELS.bot, `@${username}`);
        createRequestId = cardRequestId(card);
        expect(await hub.slash(ADMIN, `approve ${createRequestId}`)).toContain('Fully approved');
        await expect.poll(async () => (await userNamed(hub, username))?.is_bot).toBe(true);
        botId = (await userNamed(hub, username))!.id;
    });
    return {requester, username, botId, createRequestId};
}

export type ApprovedIncomingWebhook = {
    requester: TestUser;
    channelId: string;
    displayName: string;
    createRequestId: string;
    transferHandle: string;
};

// createApprovedIncomingWebhook creates a public channel, submits an incoming
// webhook request, approves it, and returns the transferable_assets handle
// (not the secret hook id).
export async function createApprovedIncomingWebhook(hub: RequestHub): Promise<ApprovedIncomingWebhook> {
    const requester = await hub.createUser();
    const channel = await createChannel(hub, 'O', [requester]);
    const displayName = `xfer-in-${channel.name}`;
    let createRequestId = '';
    let transferHandle = '';
    await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
        const res = await submitIncoming(hub, requester, {channel_id: channel.id, display_name: displayName, description: 'e2e transfer'});
        expect(res.error, JSON.stringify(res)).toBeUndefined();
        const card = await hub.findCardIn(REQUEST_CHANNELS.webhook, displayName);
        createRequestId = cardRequestId(card);
        expect(await hub.slash(ADMIN, `approve ${createRequestId}`)).toContain('Fully approved');
        await expect.poll(async () => {
            const assets = await transferableAssets(hub, requester.username);
            return assets.webhooks.find((w) => w.display_name === displayName)?.asset_id;
        }).toBeTruthy();
        transferHandle = (await transferableAssets(hub, requester.username)).webhooks.find((w) => w.display_name === displayName)!.asset_id;
    });
    return {requester, channelId: channel.id, displayName, createRequestId, transferHandle};
}

export type ApprovedOutgoingWebhook = {
    requester: TestUser;
    channelId: string;
    displayName: string;
    createRequestId: string;
    transferHandle: string;
    callbackURL: string;
};

export async function createApprovedOutgoingWebhook(hub: RequestHub): Promise<ApprovedOutgoingWebhook> {
    const requester = await hub.createUser();
    const channel = await createChannel(hub, 'O', [requester]);
    const displayName = `xfer-out-${channel.name}`;
    const callbackURL = 'https://example.com/hooks/e2e-transfer';
    let createRequestId = '';
    let transferHandle = '';
    await hub.withPluginConfig(SYSTEM_ADMIN_MODE, async () => {
        const res = await submitOutgoing(hub, requester, {
            channel_id: channel.id, display_name: displayName, description: 'e2e transfer ow', callback_url: callbackURL,
        });
        expect(res.error, JSON.stringify(res)).toBeUndefined();
        const card = await hub.findCardIn(REQUEST_CHANNELS.webhook, displayName);
        createRequestId = cardRequestId(card);
        expect(await hub.slash(ADMIN, `approve ${createRequestId}`)).toContain('Fully approved');
        await expect.poll(async () => {
            const assets = await transferableAssets(hub, requester.username);
            return assets.webhooks.find((w) => w.display_name === displayName)?.asset_id;
        }).toBeTruthy();
        transferHandle = (await transferableAssets(hub, requester.username)).webhooks.find((w) => w.display_name === displayName)!.asset_id;
    });
    return {requester, channelId: channel.id, displayName, createRequestId, transferHandle, callbackURL};
}
