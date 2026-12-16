import type {Page} from '@playwright/test';
import React from 'react';

import {BotTransferModal, TransferModal, WebhookTransferModal} from './RequestTransferModal';
import {StoreHarness} from './StoreHarness';

import {expect, test} from '../playwright/ct-coverage';
import {API, configLoaded, routeConfig} from '../playwright/ct-helpers';

const BOT_TITLE = 'Transfer or retire a bot';
const WEBHOOK_TITLE = 'Transfer or retire a webhook';

const botOpen = {botTransferModalOpen: true};
const webhookOpen = {webhookTransferModalOpen: true};

const botsPayload = {
    bots: [{asset_id: 'b1', display_name: '@svcbot', orphaned: false}],
    webhooks: [],
};
const webhooksPayload = {
    bots: [],
    webhooks: [{asset_id: 'h1', display_name: 'Alerts (incoming)', orphaned: true}],
};

async function routeAssets(page: Page, body: unknown) {
    await page.route(`${API}/transferable_assets`, (route) => route.fulfill({
        contentType: 'application/json',
        body: JSON.stringify(body),
    }));
}

async function routeUsers(page: Page) {
    await page.route(`${API}/user_autocomplete**`, (route) => route.fulfill({
        contentType: 'application/json',
        body: JSON.stringify([{id: 'u1', username: 'alice'}]),
    }));
}

async function pickAlice(page: Page) {
    await page.getByPlaceholder('Type a name…').fill('ali');
    await page.getByText('@alice').click();
}

test.describe('BotTransferModal', () => {
    test.beforeEach(async ({page}) => {
        // Bot-only so these tests stay on the bot form without kind radios.
        await routeConfig(page, {webhook: false, webhook_transfer: false});
    });

    test('renders nothing while closed', async ({mount, page}) => {
        await mount(<StoreHarness><BotTransferModal/></StoreHarness>);
        await expect(page.getByText(BOT_TITLE)).toBeHidden();
    });

    test('requires a bot and a new owner for transfer', async ({mount, page}) => {
        await routeAssets(page, botsPayload);
        await mount(<StoreHarness pluginState={botOpen}><BotTransferModal/></StoreHarness>);
        await expect(page.getByText(BOT_TITLE)).toBeVisible();
        await page.getByRole('button', {name: 'Submit request'}).click();

        // Auto-selects the only bot; still needs a new owner.
        await expect(page.getByRole('alert')).toHaveText('Pick the new owner.');
    });

    test('hides the new-owner field for retire', async ({mount, page}) => {
        await routeAssets(page, botsPayload);
        await mount(<StoreHarness pluginState={botOpen}><BotTransferModal/></StoreHarness>);
        await page.getByLabel('Action').selectOption('retire');
        await expect(page.getByPlaceholder('Type a name…')).toBeHidden();
        await expect(page.getByText('Rotate the access token', {exact: false})).toBeHidden();
    });

    test('sends a transfer with rotate and shows the server message', async ({mount, page}) => {
        await routeAssets(page, botsPayload);
        await routeUsers(page);
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_bot_transfer_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Queued for approval.'})});
        });
        await mount(<StoreHarness pluginState={botOpen}><BotTransferModal/></StoreHarness>);
        await pickAlice(page);
        await page.getByText('Rotate the access token', {exact: false}).click();
        await page.getByLabel('Note').fill(' Jane left ');
        await page.getByRole('button', {name: 'Submit request'}).click();

        await expect(page.getByText('Queued for approval.')).toBeVisible();
        expect(sent).toEqual({
            bot_user_id: 'b1',
            action: 'transfer',
            new_owner_username: 'alice',
            rotate_token: true,
            note: 'Jane left',
        });
        await page.getByRole('button', {name: 'Done'}).click();
        await expect(page.getByText(BOT_TITLE)).toBeHidden();
    });

    test('an orphaned bot sends the pre-checked rotate box as rotate_token true', async ({mount, page}) => {
        await routeAssets(page, {
            bots: [{asset_id: 'b1', display_name: '@svcbot', orphaned: true}],
            webhooks: [],
        });
        await routeUsers(page);
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_bot_transfer_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Queued.'})});
        });
        await mount(<StoreHarness pluginState={botOpen}><BotTransferModal/></StoreHarness>);
        const rotate = page.getByRole('checkbox', {name: /Rotate the access token/i});
        await expect(rotate).toBeChecked();
        await pickAlice(page);
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByText('Queued.')).toBeVisible();
        expect(sent).toEqual({
            bot_user_id: 'b1',
            action: 'transfer',
            new_owner_username: 'alice',
            rotate_token: true,
            note: '',
        });
    });

    test('an unticked rotate box sends rotate_token false', async ({mount, page}) => {
        await routeAssets(page, {
            bots: [{asset_id: 'b1', display_name: '@svcbot', orphaned: true}],
            webhooks: [],
        });
        await routeUsers(page);
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_bot_transfer_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Queued.'})});
        });
        await mount(<StoreHarness pluginState={botOpen}><BotTransferModal/></StoreHarness>);
        const rotate = page.getByRole('checkbox', {name: /Rotate the access token/i});
        await expect(rotate).toBeChecked();
        await rotate.uncheck();
        await pickAlice(page);
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByText('Queued.')).toBeVisible();
        expect(sent).toMatchObject({action: 'transfer', rotate_token: false});
    });

    test('shows the server error and allows a retry', async ({mount, page}) => {
        await routeAssets(page, botsPayload);
        await routeUsers(page);
        await page.route(`${API}/submit_bot_transfer_request`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({error: 'only the current owner can transfer'}),
        }));
        await mount(<StoreHarness pluginState={botOpen}><BotTransferModal/></StoreHarness>);
        await pickAlice(page);
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByRole('alert')).toHaveText('only the current owner can transfer');
        await expect(page.getByRole('button', {name: 'Submit request'})).toBeEnabled();
    });

    test('shows a load error when the asset list fails', async ({mount, page}) => {
        await page.route(`${API}/transferable_assets`, (route) => route.fulfill({status: 500, body: ''}));
        await mount(<StoreHarness pluginState={botOpen}><BotTransferModal/></StoreHarness>);
        await expect(page.getByRole('alert')).toHaveText('Could not load the assets you can transfer. Try again.');
    });
});

test.describe('WebhookTransferModal', () => {
    test.beforeEach(async ({page}) => {
        await routeConfig(page, {bot: false, bot_transfer: false});
    });

    test('renders nothing while closed', async ({mount, page}) => {
        await mount(<StoreHarness><WebhookTransferModal/></StoreHarness>);
        await expect(page.getByText(WEBHOOK_TITLE)).toBeHidden();
    });

    test('lists orphaned webhooks and submits retire & recreate', async ({mount, page}) => {
        await routeAssets(page, webhooksPayload);
        await routeUsers(page);
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_webhook_transfer_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Webhook transfer submitted.'})});
        });
        await mount(<StoreHarness pluginState={webhookOpen}><WebhookTransferModal/></StoreHarness>);
        await expect(page.getByRole('option', {name: 'Alerts (incoming) (owner deactivated)'})).toBeAttached();
        await page.getByLabel('Action').selectOption('retire_recreate');
        await pickAlice(page);
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByText('Webhook transfer submitted.')).toBeVisible();
        expect(sent).toEqual({
            hook_id: 'h1',
            action: 'retire_recreate',
            new_owner_username: 'alice',
            note: '',
        });
    });

    test('retire-only does not ask for a new owner', async ({mount, page}) => {
        await routeAssets(page, webhooksPayload);
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_webhook_transfer_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: '{}'});
        });
        await mount(<StoreHarness pluginState={webhookOpen}><WebhookTransferModal/></StoreHarness>);
        await page.getByLabel('Action').selectOption('retire_only');
        await expect(page.getByPlaceholder('Type a name…')).toBeHidden();
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByText('Your request was submitted for approval.')).toBeVisible();
        expect(sent).toEqual({
            hook_id: 'h1',
            action: 'retire_only',
            new_owner_username: '',
            note: '',
        });
    });
});

test.describe('TransferModal kind picker', () => {
    test('shows bot/webhook radios when both areas are on, defaults to bot', async ({mount, page}) => {
        await routeConfig(page);
        await routeAssets(page, {...botsPayload, ...webhooksPayload, bots: botsPayload.bots, webhooks: webhooksPayload.webhooks});
        await mount(<StoreHarness pluginState={botOpen}><TransferModal/></StoreHarness>);
        await configLoaded(page);
        await expect(page.getByRole('heading', {name: BOT_TITLE})).toBeVisible();
        await expect(page.getByRole('radio', {name: 'Transfer or Retire a Bot'})).toBeChecked();
        await page.getByRole('radio', {name: 'Transfer or Retire a Webhook'}).check();
        await expect(page.getByRole('heading', {name: WEBHOOK_TITLE})).toBeVisible();
        await expect(page.getByLabel('Webhook', {exact: true})).toBeVisible();
    });

    test('hides radios when only one area is on', async ({mount, page}) => {
        await routeConfig(page, {webhook: false, webhook_transfer: false});
        await routeAssets(page, botsPayload);
        await mount(<StoreHarness pluginState={botOpen}><TransferModal/></StoreHarness>);
        await configLoaded(page);
        await expect(page.getByRole('radio', {name: /Transfer or Retire/})).toHaveCount(0);
    });
});
