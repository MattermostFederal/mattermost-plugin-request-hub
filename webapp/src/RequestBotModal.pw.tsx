import React from 'react';

import {RequestBotModal} from './RequestBotModal';
import {StoreHarness} from './StoreHarness';

import {expect, test} from '../playwright/ct-coverage';
import {API} from '../playwright/ct-helpers';

const TITLE = 'Request a Bot Account';

const open = {botRequestModalOpen: true};

const TEAMS = [{id: 'team1', name: 'team-one', display_name: 'Team One'}, {id: 'team2', name: 'crimson', display_name: 'Crimson'}];
const CHANNELS_T1 = [
    {id: 'chan1', name: 'town-square', display_name: 'Town Square', type: 'O', team_id: 'team1'},
    {id: 'chan2', name: 'ops', display_name: 'Ops', type: 'P', team_id: 'team1'},
];
const CHANNELS_T2 = [
    {id: 'chan9', name: 'alerts', display_name: 'Alerts', type: 'O', team_id: 'team2'},
];

async function stubBotForm(page: import('@playwright/test').Page, compliance: {enabled: boolean; text?: string; sha256?: string} = {enabled: false}) {
    await page.route(`${API}/bot_form`, (route) => route.fulfill({
        contentType: 'application/json',
        body: JSON.stringify({compliance}),
    }));
}

async function mockHomeLists(page: import('@playwright/test').Page) {
    await page.route(`${API}/teams`, (route) => route.fulfill({contentType: 'application/json', body: JSON.stringify(TEAMS)}));
    await page.route((url) => url.pathname.endsWith('/api/v1/channels') && url.searchParams.has('team_id'), async (route) => {
        const url = new URL(route.request().url());
        const teamId = url.searchParams.get('team_id');
        const list = teamId === 'team2' ? CHANNELS_T2 : CHANNELS_T1;
        await route.fulfill({contentType: 'application/json', body: JSON.stringify(list)});
    });
}

async function mockUsers(page: import('@playwright/test').Page) {
    await page.route(`${API}/user_autocomplete**`, (route) => route.fulfill({
        contentType: 'application/json',
        body: JSON.stringify([{id: 'u-pat', username: 'pat'}]),
    }));
}

async function pickBackupOwner(page: import('@playwright/test').Page) {
    const field = page.getByLabel(/Backup owner/);
    await field.scrollIntoViewIfNeeded();
    await field.fill('pa');

    // Wait for the suggestion, then accept with Enter — avoids clicking a
    // fixed dropdown that can sit outside the Playwright viewport.
    await expect(page.getByText('@pat')).toBeVisible();
    await field.press('Enter');
}

async function selectChipOption(page: import('@playwright/test').Page, label: string, value: string) {
    await page.getByLabel(label).selectOption(value);
}

async function pickTeamAndChannel(page: import('@playwright/test').Page, teamId = 'team1', channelId = 'chan1') {
    await selectChipOption(page, 'Teams', teamId);
    await expect(page.getByLabel('Channels')).toBeEnabled();
    await selectChipOption(page, 'Channels', channelId);
}

async function fillRequired(page: import('@playwright/test').Page, username = 'helper-bot', display = 'Helper Bot', purpose = 'CI notifier for builds') {
    await page.getByLabel('Bot username').fill(username);
    await page.getByLabel('Display name').fill(display);
    await page.getByLabel('Purpose').fill(purpose);
    await pickTeamAndChannel(page);
    await pickBackupOwner(page);
}

const ONE_BOT = [{bot_user_id: 'bot1', username: 'helper', display_name: 'Helper', has_token: true}];
const TWO_BOTS = [...ONE_BOT, {bot_user_id: 'bot2', username: 'relay', display_name: 'Relay', has_token: false}];
const MEMBERSHIP = [
    {id: 'chan1', name: 'town-square', display_name: 'Town Square', type: 'O', team_id: 'team1'},
    {id: 'chan2', name: 'ops', display_name: 'Ops', type: 'P', team_id: 'team1'},
];

async function stubOwnedBots(page: import('@playwright/test').Page, bots: unknown[] = ONE_BOT) {
    await page.route(`${API}/owned_bots`, (route) => route.fulfill({contentType: 'application/json', body: JSON.stringify(bots)}));
}

async function stubMembership(page: import('@playwright/test').Page, channels: unknown[] = MEMBERSHIP) {
    await page.route(
        (url) => url.pathname.endsWith('/api/v1/bot_membership_channels'),
        (route) => route.fulfill({contentType: 'application/json', body: JSON.stringify(channels)}),
    );
}

// captureManageSubmit stubs the manage endpoint and returns a holder whose
// .body is set to the posted JSON once a request lands.
async function captureManageSubmit(page: import('@playwright/test').Page, response: unknown = {message: 'Update sent.'}) {
    const holder: {body?: Record<string, unknown>} = {};
    await page.route(`${API}/submit_bot_manage_request`, async (route) => {
        holder.body = route.request().postDataJSON();
        await route.fulfill({contentType: 'application/json', body: JSON.stringify(response)});
    });
    return holder;
}

async function enterManageMode(page: import('@playwright/test').Page) {
    await page.getByLabel('Update a bot I own', {exact: true}).check();
}

test.describe('RequestBotModal', () => {
    test.beforeEach(async ({page}) => {
        await stubBotForm(page);
        await mockHomeLists(page);
        await mockUsers(page);
    });

    test('renders nothing while closed', async ({mount, page}) => {
        await mount(<StoreHarness><RequestBotModal/></StoreHarness>);
        await expect(page.getByText(TITLE)).toBeHidden();
    });

    test('requires a username', async ({mount, page}) => {
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByRole('alert')).toHaveText('A bot username is required.');
    });

    test('shows optional profile image upload', async ({mount, page}) => {
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        const fileInput = page.locator('#bot-profile-image');
        await expect(fileInput).toBeVisible();
        await expect(page.getByText('PNG or JPEG, resized to fit under 512 KB')).toBeVisible();

        const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==', 'base64');
        await fileInput.setInputFiles({name: 'bot.png', mimeType: 'image/png', buffer: png});
        await expect(page.getByAltText('Webhook icon preview')).toBeVisible();
        await page.getByRole('button', {name: 'Remove image'}).click();
        await expect(page.getByAltText('Webhook icon preview')).toHaveCount(0);
        await expect(fileInput).toBeVisible();
    });

    test('submits without a backup owner', async ({mount, page}) => {
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_bot_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: '{}'});
        });
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await expect(page.getByLabel('Backup owner (optional)')).toBeVisible();
        await page.getByLabel('Bot username').fill('helper-bot');
        await page.getByLabel('Display name').fill('Helper Bot');
        await page.getByLabel('Purpose').fill('CI notifier');
        await pickTeamAndChannel(page);
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByText('Your bot account request has been submitted.')).toBeVisible();
        expect(sent.backup_owner === '' || sent.backup_owner === undefined).toBeTruthy();
    });

    test('backup owner autocomplete is scoped to the home team', async ({mount, page}) => {
        let search = '';
        await page.unroute(`${API}/user_autocomplete**`);
        await page.route(`${API}/user_autocomplete**`, async (route) => {
            search = route.request().url();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify([{id: 'u-pat', username: 'pat'}])});
        });
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await pickTeamAndChannel(page);
        await pickBackupOwner(page);
        const params = new URL(search).searchParams;
        expect(params.get('team_id')).toBe('team1');
        expect(params.get('no_bots')).toBe('true');
    });

    test('the Terms can be accepted and submitted with the keyboard', async ({mount, page}) => {
        await page.unroute(`${API}/bot_form`);
        await stubBotForm(page, {enabled: true, text: 'Be nice.', sha256: 'abc'});
        let body: Record<string, unknown> | undefined;
        await page.route(`${API}/submit_bot_request`, async (route) => {
            body = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Sent for approval.'})});
        });
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await fillRequired(page);
        const submit = page.getByRole('button', {name: 'Submit request'});
        await submit.click();
        await expect(page.getByTestId('bot-terms-popup')).toBeVisible();

        // Escape closes only the Terms, and focus goes back to Submit.
        const checkbox = page.getByTestId('bot-terms-checkbox');
        await expect(checkbox).toBeFocused();
        await page.keyboard.press('Escape');
        await expect(page.getByTestId('bot-terms-popup')).toHaveCount(0);
        await expect(submit).toBeFocused();

        await page.keyboard.press('Enter');
        await expect(checkbox).toBeFocused();
        await page.keyboard.press('Space');
        await page.keyboard.press('Tab');
        await expect(page.getByRole('button', {name: 'Cancel'}).last()).toBeFocused();
        await page.keyboard.press('Tab');
        await expect(page.getByRole('button', {name: 'Agree and submit'})).toBeFocused();
        await page.keyboard.press('Enter');
        await expect(page.getByText('Sent for approval.')).toBeVisible();
        expect(body).toMatchObject({compliance_accepted: true, compliance_text_hash: 'abc'});
    });

    test('several channels can be picked, and arrow keys on the closed picker add none', async ({mount, page}) => {
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_bot_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Sent for approval.'})});
        });
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await fillRequired(page);
        await selectChipOption(page, 'Channels', 'chan2');
        await expect(page.getByRole('button', {name: /^Remove ~town-square/})).toBeVisible();
        await expect(page.getByRole('button', {name: /^Remove ~ops/})).toBeVisible();

        // A second team adds its channels; pick one of those too.
        await selectChipOption(page, 'Teams', 'team2');
        await expect(page.getByRole('option', {name: /alerts/})).toHaveCount(1);
        const channels = page.getByLabel('Channels');
        await channels.focus();

        // Simulate the Windows sequence (arrow key, then the change it causes)
        // in the page. A real key press is platform dependent: Linux Chromium
        // changes the closed select itself, macOS opens the list instead.
        await channels.evaluate((el: HTMLSelectElement) => {
            el.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowDown', bubbles: true}));
            el.value = 'chan9';
            el.dispatchEvent(new Event('change', {bubbles: true}));
        });
        await expect(page.getByRole('button', {name: /^Remove ~alerts/})).toHaveCount(0);
        await selectChipOption(page, 'Channels', 'chan9');
        await expect(page.getByRole('button', {name: /^Remove ~alerts/})).toBeVisible();

        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByText('Sent for approval.')).toBeVisible();
        expect(sent).toMatchObject({home_team_id: 'team1', home_channel_id: 'chan1', join_team_ids: ['team2'], join_channel_ids: ['chan2', 'chan9']});
    });

    test('cascading team/channel dropdowns and submit payload', async ({mount, page}) => {
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_bot_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Sent for approval.'})});
        });
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await expect(page.getByTestId('bot-mattermost-role')).toContainText('Regular user (member)');
        await expect(page.getByTestId('bot-mattermost-role').locator('input, select, textarea')).toHaveCount(0);
        await pickTeamAndChannel(page, 'team2', 'chan9');
        await expect(page.getByRole('button', {name: 'Remove Crimson'})).toBeVisible();
        await expect(page.getByRole('button', {name: 'Remove ~alerts · Crimson (home / webhooks)'})).toBeVisible();
        await page.getByLabel('Bot username').fill(' helper-bot ');
        await page.getByLabel('Display name').fill(' Helper Bot ');
        await page.getByLabel('Purpose').fill('CI notifier for builds');
        await pickBackupOwner(page);
        await page.getByLabel('Request an access token').uncheck();
        await page.getByRole('button', {name: 'Submit request'}).click();

        await expect(page.getByText('Sent for approval.')).toBeVisible();
        expect(sent).toMatchObject({
            username: 'helper-bot',
            display_name: 'Helper Bot',
            request_token: false,
            purpose: 'CI notifier for builds',
            backup_owner: 'pat',
            home_team_id: 'team2',
            home_channel_id: 'chan9',
        });
        for (const gone of ['architecture_url', 'integration_endpoint', 'hosting_env', 'hosting_other_detail', 'join_team_ids']) {
            expect(sent).not.toHaveProperty(gone);
        }
    });

    test('an outgoing webhook needs an http or https callback URL', async ({mount, page}) => {
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await fillRequired(page);
        await page.getByRole('button', {name: 'Add outgoing webhook'}).click();
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByRole('alert')).toHaveText('Webhook 1: a callback URL is required for outgoing webhooks.');

        await page.getByLabel('Callback URL').fill('ftp://example.com/hook');
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByRole('alert')).toHaveText('Webhook 1: callback URL must start with http:// or https://.');
    });

    test('sends both webhooks for the selected home channel', async ({mount, page}) => {
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_bot_request`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: '{}'});
        });
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await fillRequired(page, 'helper-bot', 'Helper Bot', 'Posts build results to the team channel');
        await page.getByRole('button', {name: 'Add incoming webhook'}).click();
        await expect(page.locator('#wh-name-0')).toHaveValue('helper-bot incoming');
        await page.getByRole('button', {name: 'Add outgoing webhook'}).click();
        await page.locator('#wh-name-1').fill('Build relay');
        await page.locator('#wh-cb-1').fill('https://example.com/hook');
        await page.getByRole('button', {name: 'Submit request'}).click();

        await expect(page.getByText('Your bot account request has been submitted.')).toBeVisible();
        await expect(page.getByLabel('Request a new bot', {exact: true})).toHaveCount(0);
        await expect(page.getByLabel('Update a bot I own', {exact: true})).toHaveCount(0);
        await expect(page.getByRole('button', {name: 'Close'})).toBeVisible();
        expect(sent).toMatchObject({
            home_channel_id: 'chan1',
            webhooks: [
                {type: 'incoming', channel_id: 'chan1', display_name: 'helper-bot incoming'},
                {type: 'outgoing', channel_id: 'chan1', display_name: 'Build relay', callback_url: 'https://example.com/hook'},
            ],
        });
    });

    test('shows the server error and allows a retry', async ({mount, page}) => {
        await page.route(`${API}/submit_bot_request`, (route) => route.fulfill({status: 400, contentType: 'application/json', body: JSON.stringify({error: 'That username is taken.'})}));
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await fillRequired(page);
        await page.getByRole('button', {name: 'Submit request'}).click();
        await expect(page.getByRole('alert')).toHaveText('That username is taken.');
        await expect(page.getByRole('button', {name: 'Submit request'})).toBeEnabled();
    });

    test('Cancel closes and a reopened form starts empty', async ({mount, page}) => {
        await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
        await page.getByLabel('Bot username').fill('helper-bot');
        await page.getByRole('button', {name: 'Add incoming webhook'}).click();
        await expect(page.getByText('Webhook 1')).toBeVisible();
        await page.getByRole('button', {name: 'Cancel'}).click();
        await expect(page.getByText(TITLE)).toBeHidden();

        await page.getByRole('button', {name: 'harness: open bot'}).click();
        await expect(page.getByLabel('Bot username')).toHaveValue('');
        await expect(page.getByText('Webhook 1')).toBeHidden();
        await expect(page.getByLabel('Request an access token')).toBeChecked();
    });

    test.describe('bot questionnaire', () => {
        test.beforeEach(async ({page}) => {
            // Registered after the describe-level stub, so it answers first.
            await page.route(`${API}/bot_form`, (route) => route.fulfill({
                contentType: 'application/json',
                body: JSON.stringify({compliance: {enabled: false}, questionnaire: {enabled: true, required: true}}),
            }));
        });

        test('download link carries the form values and waits for the top fields', async ({mount, page}) => {
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            const wait = page.getByText('Fill in the bot username, purpose, a team and channel to download the questionnaire.');
            await expect(wait).toBeVisible();
            await page.getByLabel('Bot username').fill('helper-bot');
            await page.getByLabel('Purpose').fill('CI notifier for builds');
            await expect(wait).toBeVisible();
            await fillRequired(page);
            await page.getByRole('button', {name: 'Add incoming webhook'}).click();
            const link = page.getByRole('link', {name: 'Download questionnaire'});
            const href = await link.getAttribute('href');
            expect(href).toContain('/api/v1/bot_questionnaire.pdf?');
            const params = new URL(href as string, 'http://x').searchParams;
            expect(params.get('username')).toBe('helper-bot');
            expect(params.get('purpose')).toBe('CI notifier for builds');
            expect(params.get('team_id')).toBe('team1');
            expect(params.get('channel_id')).toBe('chan1');
            expect(params.get('backup_owner')).toBe('pat');
            expect(params.get('token')).toBe('true');
            expect(params.get('incoming')).toBe('true');
            expect(params.has('outgoing')).toBe(false);

            // Changing what the PDF was filled with asks for a fresh copy,
            // and changing it back clears the hint.
            await link.evaluate((a) => a.addEventListener('click', (e) => e.preventDefault()));
            await link.click();
            const again = page.getByText('Download the questionnaire again so it matches.');
            await expect(again).toBeHidden();
            await page.getByLabel('Purpose').fill('CI notifier for deploys');
            await expect(again).toBeVisible();
            await page.getByLabel('Purpose').fill('CI notifier for builds');
            await expect(again).toBeHidden();
            await page.getByLabel('Request an access token').uncheck();
            await expect(again).toBeVisible();
        });

        test('submit needs an attached questionnaire and sends its id', async ({mount, page}) => {
            let sent: Record<string, unknown> = {};
            await page.route(`${API}/submit_bot_request`, async (route) => {
                sent = route.request().postDataJSON();
                await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Sent for approval.'})});
            });
            let uploads = 0;
            await page.route(`${API}/bot_questionnaire`, async (route) => {
                uploads++;
                expect(route.request().headers()['content-type']).toBe('application/pdf');
                const body = uploads === 1 ?
                    {error: 'Answer these and attach the questionnaire again: Backup owner; Data', missing: ['Backup owner', 'Data']} :
                    {id: 'stage-1', answered: 11, total: 11};
                await route.fulfill({contentType: 'application/json', body: JSON.stringify(body)});
            });
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await fillRequired(page);
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByRole('alert')).toHaveText('Attach the completed bot questionnaire.');

            const pdf = {name: 'q.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.7')};
            await page.getByLabel('Completed questionnaire (PDF)').setInputFiles(pdf);
            await expect(page.getByRole('alert')).toContainText('Answer these and attach the questionnaire again: Backup owner; Data');
            await page.getByLabel('Completed questionnaire (PDF)').setInputFiles(pdf);
            await expect(page.getByRole('status')).toHaveText('Attached: 11 of 11 questions answered.');

            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByText('Sent for approval.')).toBeVisible();
            expect(sent).toMatchObject({questionnaire_id: 'stage-1', username: 'helper-bot'});
        });

        test('changing the form after attaching needs a fresh copy, even after downloading again', async ({mount, page}) => {
            let submits = 0;
            await page.route(`${API}/submit_bot_request`, async (route) => {
                submits++;
                await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Sent for approval.'})});
            });
            let uploads = 0;
            await page.route(`${API}/bot_questionnaire`, async (route) => {
                uploads++;
                await route.fulfill({contentType: 'application/json', body: JSON.stringify({id: `stage-${uploads}`, answered: 11, total: 11})});
            });
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await fillRequired(page);
            const pdf = {name: 'q.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.7')};
            await page.getByLabel('Completed questionnaire (PDF)').setInputFiles(pdf);
            await expect(page.getByRole('status')).toHaveText('Attached: 11 of 11 questions answered.');

            const outdated = 'You changed the form after attaching the questionnaire. Download it again, fill it in and attach the new copy.';
            await page.getByLabel('Purpose').fill('Something else entirely');
            await expect(page.getByText(outdated)).toBeVisible();

            // Downloading again doesn't make the attached copy current.
            const link = page.getByRole('link', {name: 'Download questionnaire'});
            await link.evaluate((a) => a.addEventListener('click', (e) => e.preventDefault()));
            await link.click();
            await expect(page.getByText(outdated)).toBeVisible();
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByRole('alert')).toHaveText(outdated);
            expect(submits).toBe(0);

            // Attaching the new copy clears it.
            await page.getByLabel('Completed questionnaire (PDF)').setInputFiles({...pdf, name: 'q2.pdf'});
            await expect(page.getByText(outdated)).toBeHidden();
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByText('Sent for approval.')).toBeVisible();
        });

        test('an optional questionnaire can be left off', async ({mount, page}) => {
            await page.route(`${API}/bot_form`, (route) => route.fulfill({
                contentType: 'application/json',
                body: JSON.stringify({compliance: {enabled: false}, questionnaire: {enabled: true, required: false}}),
            }));
            let sent: Record<string, unknown> = {};
            await page.route(`${API}/submit_bot_request`, async (route) => {
                sent = route.request().postDataJSON();
                await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Sent for approval.'})});
            });
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await expect(page.getByText('Bot questionnaire (optional)')).toBeVisible();
            await fillRequired(page);
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByText('Sent for approval.')).toBeVisible();
            expect(sent).not.toHaveProperty('questionnaire_id');
        });
    });

    test.describe('manage mode', () => {
        test('switches to the manage title and a single owned bot is preselected', async ({mount, page}) => {
            await stubOwnedBots(page);
            await stubMembership(page);
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await enterManageMode(page);
            await expect(page.getByText('Update a bot you own')).toBeVisible();
            await expect(page.getByLabel('Bot', {exact: true})).toHaveValue('bot1');
        });

        test('requires at least one change', async ({mount, page}) => {
            await stubOwnedBots(page);
            await stubMembership(page);
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await enterManageMode(page);
            await expect(page.getByLabel('Bot', {exact: true})).toHaveValue('bot1');
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByRole('alert')).toHaveText('Pick at least one change to request.');
        });

        test('issues a token for the owned bot', async ({mount, page}) => {
            await stubOwnedBots(page);
            await stubMembership(page);
            const sent = await captureManageSubmit(page);
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await enterManageMode(page);
            await expect(page.getByLabel('Bot', {exact: true})).toHaveValue('bot1');
            await page.getByLabel('Issue / rotate access token', {exact: true}).check();
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByText('Update sent.')).toBeVisible();
            expect(sent.body).toMatchObject({bot_user_id: 'bot1', issue_token: true});
        });

        test('disabling a bot hides the other actions and sends only disable_bot', async ({mount, page}) => {
            await stubOwnedBots(page);
            await stubMembership(page);
            const sent = await captureManageSubmit(page);
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await enterManageMode(page);
            await expect(page.getByLabel('Bot', {exact: true})).toHaveValue('bot1');
            await page.getByLabel('Disable this bot', {exact: true}).check();
            await expect(page.getByLabel('Issue / rotate access token', {exact: true})).toBeHidden();
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByText('Update sent.')).toBeVisible();
            expect(sent.body).toMatchObject({bot_user_id: 'bot1', disable_bot: true});
            expect(sent.body).not.toHaveProperty('issue_token');
        });

        test('picks a bot, adds a webhook on a current channel, and removes another', async ({mount, page}) => {
            await stubOwnedBots(page, TWO_BOTS);
            await stubMembership(page);
            const sent = await captureManageSubmit(page, {});
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await enterManageMode(page);
            await page.getByLabel('Bot', {exact: true}).selectOption('bot1');
            await page.getByRole('button', {name: 'Add incoming webhook'}).click();
            await expect(page.locator('#wh-name-0')).toHaveValue('helper incoming');
            await expect(page.locator('#wh-ch-0')).toHaveValue('chan1');
            await page.getByRole('button', {name: 'Add channel membership…'}).click();
            await selectChipOption(page, 'Remove from channels', 'chan2');
            await expect(page.getByRole('button', {name: 'Remove ~ops'})).toBeVisible();
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByText('Your bot update request has been submitted for approval.')).toBeVisible();
            await expect(page.getByLabel('Request a new bot', {exact: true})).toHaveCount(0);
            await expect(page.getByLabel('Update a bot I own', {exact: true})).toHaveCount(0);
            await expect(page.getByRole('button', {name: 'Close'})).toBeVisible();
            expect(sent.body).toMatchObject({
                bot_user_id: 'bot1',
                webhooks: [{type: 'incoming', channel_id: 'chan1', display_name: 'helper incoming'}],
                remove_channel_ids: ['chan2'],
            });
        });

        test('adds a team and channel, then sets that channel as the new home', async ({mount, page}) => {
            await stubOwnedBots(page);
            await stubMembership(page, []);
            const sent = await captureManageSubmit(page);
            await mount(<StoreHarness pluginState={open}><RequestBotModal/></StoreHarness>);
            await enterManageMode(page);
            await expect(page.getByLabel('Bot', {exact: true})).toHaveValue('bot1');
            await page.getByRole('button', {name: 'Add channel membership…'}).click();
            await selectChipOption(page, 'Add to teams', 'team2');
            await expect(page.getByRole('button', {name: 'Remove Crimson'})).toBeVisible();
            await expect(page.getByLabel('Add to channels')).toBeEnabled();
            await selectChipOption(page, 'Add to channels', 'chan9');
            await expect(page.getByRole('button', {name: 'Remove ~alerts'})).toBeVisible();
            await page.getByLabel('Change home channel', {exact: true}).check();
            await page.getByLabel('New home channel').selectOption('chan9');
            await page.getByRole('button', {name: 'Submit request'}).click();
            await expect(page.getByText('Update sent.')).toBeVisible();
            expect(sent.body).toMatchObject({
                bot_user_id: 'bot1',
                join_team_ids: ['team2'],
                join_channel_ids: ['chan9'],
                home_team_id: 'team2',
                home_channel_id: 'chan9',
            });
        });
    });
});
