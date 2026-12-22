import type {Page} from '@playwright/test';
import React from 'react';

import manifest from './manifest';
import {RequestBotModal} from './RequestBotModal';
import {RequestChannelAdminModal} from './RequestChannelAdminModal';
import {RequestHubModal} from './RequestHubModal';
import {TransferModal} from './RequestTransferModal';
import {RequestWebhookModal} from './RequestWebhookModal';
import {StoreHarness} from './StoreHarness';

import {expect, test} from '../playwright/ct-coverage';
import {API, configLoaded, routeConfig} from '../playwright/ct-helpers';

const TITLE = 'Mattermost Request Hub';

const open = {hubModalOpen: true};

const ALL_OFF = {
    channel: false,
    channel_admin: false,
    team: false,
    team_admin: false,
    team_member: false,
    team_guest: false,
    bot: false,
    webhook: false,
    bug_report: false,
    bot_transfer: false,
    webhook_transfer: false,
    user_group: false,
    user_group_manage: false,
};

const ALL_TILES = [
    'Request a Channel',
    'Request Channel Admin',
    'Request a Team',
    'Request Team Admin',
    'Request Team Members',
    'Request Guest Invite',
    'Bot requests',
    'Request a Webhook',
    'Transfer or Retire',
    'User group requests',
];

// The tiles left outside a public or private channel.
const OUTSIDE_TEAM_CHANNEL = [
    'Request a Channel',
    'Request a Team',
    'Request Team Admin',
    'Request Team Members',
    'Bot requests',
    'Transfer or Retire',
    'User group requests',
];

// tiles returns the titles of the request tiles, in order. A tile's
// accessible name is its title followed by its description. Footer rows
// (audit, docs, bug report) are excluded by the name pattern.
async function tiles(page: Page): Promise<string[]> {
    const names = await page.getByRole('dialog').getByRole('button', {name: /^(Request |Bot requests|Transfer or Retire|User group requests)/}).evaluateAll(
        (els) => els.map((el) => (el.textContent ?? '').replace(/^[^A-Za-z]+/, '')),
    );
    return names.map((name) => ALL_TILES.filter((t) => name.startsWith(t)).sort((a, b) => b.length - a.length)[0] ?? name);
}

test.describe('RequestHubModal', () => {
    test('renders nothing while closed', async ({mount, page}) => {
        await routeConfig(page);
        await mount(<StoreHarness><RequestHubModal/></StoreHarness>);
        await expect(page.getByText(TITLE)).toBeHidden();
    });

    test('shows every enabled type in a team channel', async ({mount, page}) => {
        await routeConfig(page);
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await configLoaded(page);
        await expect.poll(() => tiles(page)).toEqual(ALL_TILES);
    });

    test('hides the types an admin turned off', async ({mount, page}) => {
        // Create toggles off; transfer stays on by default so owners can still
        // hand off or retire existing bots/webhooks.
        await routeConfig(page, {bot: false, webhook: false, team_guest: false, channel: false});
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await configLoaded(page);
        await expect.poll(() => tiles(page)).toEqual([
            'Request Channel Admin',
            'Request a Team',
            'Request Team Admin',
            'Request Team Members',
            'Transfer or Retire',
            'User group requests',
        ]);
    });

    test('says so when every type is off', async ({mount, page}) => {
        await routeConfig(page, ALL_OFF);
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await expect(page.getByText('No request types are currently enabled.', {exact: false})).toBeVisible();
        expect(await tiles(page)).toEqual([]);
    });

    test('offers a questionnaire renewal only when a bot needs one', async ({mount, page}) => {
        await routeConfig(page, ALL_OFF);
        await page.route(`${API}/bot_renewals`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({bots: [
                {bot_user_id: 'b1', username: 'svcbot', display_name: '', reason: 'x'},
                {bot_user_id: 'b2', username: 'other', display_name: '', reason: 'x', pending: true},
            ]}),
        }));
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        const tile = page.getByRole('button', {name: /Renew Bot Questionnaire/});
        await expect(tile).toContainText('One of your bots must answer the current bot questionnaire');
        await tile.click();
        await expect(page.getByText(TITLE)).toBeHidden();
    });

    test('reopened, the renewal tile waits for the fresh list', async ({mount, page}) => {
        await routeConfig(page, ALL_OFF);
        let bots: unknown[] = [{bot_user_id: 'b1', username: 'svcbot', display_name: '', reason: 'x'}];
        let release = () => {};
        let held: Promise<void> = Promise.resolve();
        await page.route(`${API}/bot_renewals`, async (route) => {
            await held;
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({bots})});
        });
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        const tile = page.getByRole('button', {name: /Renew Bot Questionnaire/});
        await expect(tile).toBeVisible();
        await page.keyboard.press('Escape');

        // The renewal was submitted meanwhile; the next list is slow to come.
        bots = [{bot_user_id: 'b1', username: 'svcbot', display_name: '', reason: 'x', pending: true}];
        held = new Promise<void>((resolve) => {
            release = resolve;
        });
        await page.getByRole('button', {name: 'harness: open hub'}).click();
        await expect(page.getByRole('dialog')).toBeVisible();
        await expect(tile).toBeHidden();
        release();
        await expect(tile).toBeHidden();
    });

    test('no renewal tile when no bot needs one', async ({mount, page}) => {
        await routeConfig(page, ALL_OFF);
        await page.route(`${API}/bot_renewals`, (route) => route.fulfill({contentType: 'application/json', body: JSON.stringify({bots: []})}));
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await expect(page.getByText('No request types are currently enabled.', {exact: false})).toBeVisible();
        await expect(page.getByRole('button', {name: /Renew Bot Questionnaire/})).toBeHidden();
    });

    test('falls back to the defaults when the config cannot load', async ({mount, page}) => {
        // Open once with the bot type off, so the defaults are a visible change.
        await routeConfig(page, {bot: false});
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await configLoaded(page);
        await expect.poll(() => tiles(page)).not.toContain('Bot requests');
        await page.getByRole('button', {name: 'Close'}).click();

        await page.unroute(`${API}/config`);
        const failed = page.waitForResponse(`${API}/config`);
        await page.route(`${API}/config`, (route) => route.fulfill({status: 500, body: ''}));
        await page.getByRole('button', {name: 'harness: open hub'}).click();
        await failed;
        await expect.poll(() => tiles(page)).toEqual(ALL_TILES.filter((t) => t !== 'Request Guest Invite'));
    });

    for (const [where, channels] of [
        ['a DM', {currentChannelId: 'dm1', channels: {dm1: {display_name: 'alice, bob', type: 'D'}}}],
        ['a group message', {currentChannelId: 'gm1', channels: {gm1: {display_name: 'alice, bob, carol', type: 'G'}}}],
        ['an unknown channel', {currentChannelId: 'gone', channels: {}}],
    ] as const) {
        test(`hides the channel-bound tiles in ${where}`, async ({mount, page}) => {
            await routeConfig(page);
            await mount(
                <StoreHarness
                    pluginState={open}
                    entities={{channels}}
                ><RequestHubModal/></StoreHarness>,
            );
            await configLoaded(page);
            await expect.poll(() => tiles(page)).toEqual(OUTSIDE_TEAM_CHANNEL);
        });
    }

    test('keeps Request a Webhook in a private channel', async ({mount, page}) => {
        await routeConfig(page);
        await mount(
            <StoreHarness
                pluginState={open}
                entities={{channels: {currentChannelId: 'p1', channels: {p1: {display_name: 'Ops', type: 'P'}}}}}
            ><RequestHubModal/></StoreHarness>,
        );
        await configLoaded(page);
        await expect.poll(() => tiles(page)).toEqual(ALL_TILES);
    });

    test('hides the webhook tile with no current team', async ({mount, page}) => {
        await routeConfig(page);
        await mount(
            <StoreHarness
                pluginState={open}
                entities={{teams: {currentTeamId: '', teams: {}, myMembers: {}}}}
            ><RequestHubModal/></StoreHarness>,
        );
        await configLoaded(page);
        await expect(page.getByText('Request Guest Invite')).toBeVisible();
        expect(await tiles(page)).not.toContain('Request a Webhook');
    });

    test('hides Team Admin, Team Members, and Channel from a Team Admin who can create channels', async ({mount, page}) => {
        await routeConfig(page);
        await mount(
            <StoreHarness
                pluginState={open}
                entities={{
                    users: {currentUserId: 'me', profiles: {me: {roles: 'system_user'}}},
                    teams: {
                        currentTeamId: 'team1',
                        teams: {team1: {id: 'team1', display_name: 'Team One', name: 'team-one'}},
                        myMembers: {team1: {roles: 'team_user team_admin', scheme_admin: false}},
                    },
                    roles: {
                        roles: {
                            team_admin: {permissions: ['create_public_channel', 'create_private_channel']},
                            team_user: {permissions: []},
                            system_user: {permissions: []},
                        },
                    },
                }}
            ><RequestHubModal/></StoreHarness>,
        );
        await configLoaded(page);
        await expect(page.getByText('Request Guest Invite')).toBeVisible();
        const shown = await tiles(page);
        expect(shown).not.toContain('Request Team Admin');
        expect(shown).not.toContain('Request Team Members');
        expect(shown).not.toContain('Request a Channel');
        expect(shown).toContain('Request a Team');
        expect(shown).toContain('Request Channel Admin');
    });

    test('keeps Request a Channel for a member who can create only public channels', async ({mount, page}) => {
        await routeConfig(page);
        await mount(
            <StoreHarness
                pluginState={open}
                entities={{
                    users: {currentUserId: 'me', profiles: {me: {roles: 'system_user'}}},
                    teams: {
                        currentTeamId: 'team1',
                        teams: {team1: {id: 'team1', display_name: 'Team One', name: 'team-one'}},
                        myMembers: {team1: {roles: 'team_user', scheme_admin: false}},
                    },
                    roles: {
                        roles: {
                            team_user: {permissions: ['create_public_channel']},
                            system_user: {permissions: []},
                        },
                    },
                }}
            ><RequestHubModal/></StoreHarness>,
        );
        await configLoaded(page);
        await expect(page.getByText('Request Guest Invite')).toBeVisible();
        const shown = await tiles(page);

        // Private channels still route through requests, so the tile stays.
        expect(shown).toContain('Request a Channel');
    });

    test('keeps Request a Channel for a Team Admin whose scheme has no create permission', async ({mount, page}) => {
        await routeConfig(page);
        await mount(
            <StoreHarness
                pluginState={open}
                entities={{
                    users: {currentUserId: 'me', profiles: {me: {roles: 'system_user'}}},
                    teams: {
                        currentTeamId: 'team1',
                        teams: {team1: {id: 'team1', display_name: 'Team One', name: 'team-one'}},
                        myMembers: {team1: {roles: 'team_user team_admin', scheme_admin: false}},
                    },
                    roles: {
                        roles: {
                            team_admin: {permissions: []},
                            team_user: {permissions: []},
                            system_user: {permissions: []},
                        },
                    },
                }}
            ><RequestHubModal/></StoreHarness>,
        );
        await configLoaded(page);
        await expect(page.getByText('Request Guest Invite')).toBeVisible();
        const shown = await tiles(page);
        expect(shown).not.toContain('Request Team Admin');
        expect(shown).not.toContain('Request Team Members');
        expect(shown).toContain('Request a Channel');
    });

    test('hides Request Channel Admin from a Channel Admin', async ({mount, page}) => {
        await routeConfig(page);
        await mount(
            <StoreHarness
                pluginState={open}
                entities={{
                    users: {currentUserId: 'me', profiles: {me: {roles: 'system_user'}}},
                    channels: {
                        currentChannelId: 'chan1',
                        channels: {chan1: {display_name: 'Town Square', type: 'O'}},
                        myMembers: {chan1: {roles: 'channel_user channel_admin', scheme_admin: false}},
                    },
                }}
            ><RequestHubModal/></StoreHarness>,
        );
        await configLoaded(page);
        await expect(page.getByText('Request Guest Invite')).toBeVisible();
        const shown = await tiles(page);
        expect(shown).not.toContain('Request Channel Admin');
        expect(shown).toContain('Request a Channel');
        expect(shown).toContain('Request Team Admin');
    });

    test('hides channel, channel admin, team, and team member tiles from a System Admin', async ({mount, page}) => {
        await routeConfig(page);
        await mount(
            <StoreHarness
                pluginState={open}
                entities={{
                    users: {currentUserId: 'me', profiles: {me: {roles: 'system_user system_admin'}}},
                }}
            ><RequestHubModal/></StoreHarness>,
        );
        await configLoaded(page);
        await expect(page.getByText('Request Guest Invite')).toBeVisible();
        const shown = await tiles(page);
        expect(shown).not.toContain('Request a Channel');
        expect(shown).not.toContain('Request Channel Admin');
        expect(shown).not.toContain('Request a Team');
        expect(shown).not.toContain('Request Team Admin');
        expect(shown).not.toContain('Request Team Members');
        expect(shown).toContain('Bot requests');
        expect(shown).toContain('Request a Webhook');
    });

    test('a tile closes the hub and opens its form', async ({mount, page}) => {
        await routeConfig(page);
        await mount(<StoreHarness pluginState={open}><RequestHubModal/><RequestBotModal/></StoreHarness>);
        await page.getByText('Bot requests', {exact: true}).click();
        await expect(page.getByText(TITLE)).toBeHidden();
        await expect(page.getByText('Request a Bot Account')).toBeVisible();
    });

    test('the Channel Admin tile opens the form for the current channel', async ({mount, page}) => {
        await routeConfig(page);
        await mount(<StoreHarness pluginState={open}><RequestHubModal/><RequestChannelAdminModal/></StoreHarness>);
        await page.getByText('Request Channel Admin').click();
        await expect(page.getByText(TITLE)).toBeHidden();
        await expect(page.locator('strong')).toHaveText('Town Square');
    });

    test('links to the plugin docs in a new tab', async ({mount, page}) => {
        await routeConfig(page);
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        const docs = page.getByRole('link', {name: /Documentation/});
        await expect(docs).toHaveAttribute('href', `/plugins/${manifest.id}/public/help/docs.html`);
        await expect(docs).toHaveAttribute('target', '_blank');
    });

    test('puts bug report under documentation as a full-width row', async ({mount, page}) => {
        await routeConfig(page);
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await configLoaded(page);
        expect(await tiles(page)).not.toContain('Report a Bug or Feedback');
        const bug = page.getByRole('button', {name: /Report a Bug or Feedback/});
        await expect(bug).toBeVisible();
        const docsBox = await page.getByRole('link', {name: /Documentation/}).boundingBox();
        const bugBox = await bug.boundingBox();
        expect(docsBox && bugBox && bugBox.y > docsBox.y).toBe(true);
    });

    test('hides transfer when bot and webhook transfer are both off', async ({mount, page}) => {
        await routeConfig(page, {bot_transfer: false, webhook_transfer: false});
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await configLoaded(page);
        expect(await tiles(page)).not.toContain('Transfer or Retire');
    });

    test('keeps transfer when bot create is off but bot transfer is on', async ({mount, page}) => {
        await routeConfig(page, {bot: false, webhook: false, webhook_transfer: false});
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await configLoaded(page);
        expect(await tiles(page)).toContain('Transfer or Retire');
        expect(await tiles(page)).not.toContain('Bot requests');
    });

    test('keeps transfer when only webhook transfer is on', async ({mount, page}) => {
        await routeConfig(page, {bot: false, bot_transfer: false});
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await configLoaded(page);
        expect(await tiles(page)).toContain('Transfer or Retire');
        expect(await tiles(page)).not.toContain('Bot requests');
    });

    test('the Request a Webhook tile opens the webhook form on incoming', async ({mount, page}) => {
        await routeConfig(page);
        await mount(<StoreHarness pluginState={open}><RequestHubModal/><RequestWebhookModal/></StoreHarness>);
        await configLoaded(page);
        await page.getByRole('button', {name: /^Request a Webhook/}).click();
        await expect(page.getByText(TITLE)).toBeHidden();
        await expect(page.getByRole('heading', {name: 'Request an Incoming Webhook'})).toBeVisible();
        await expect(page.getByRole('radio', {name: 'Incoming Webhook'})).toBeChecked();
    });

    test('the Transfer or Retire tile opens the transfer form', async ({mount, page}) => {
        await routeConfig(page, {webhook: false, webhook_transfer: false});
        await page.route(`${API}/transferable_assets`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({bots: [{asset_id: 'b1', display_name: '@svcbot', orphaned: false}], webhooks: []}),
        }));
        await mount(<StoreHarness pluginState={open}><RequestHubModal/><TransferModal/></StoreHarness>);
        await configLoaded(page);
        await page.getByRole('button', {name: /^Transfer or Retire/}).click();
        await expect(page.getByText(TITLE)).toBeHidden();
        await expect(page.getByText('Transfer or retire a bot')).toBeVisible();
    });

    test('the close button, Escape and the overlay close it', async ({mount, page}) => {
        await routeConfig(page);
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await page.getByText(TITLE).click();
        await expect(page.getByText(TITLE)).toBeVisible();
        await page.getByRole('button', {name: 'Close'}).click();
        await expect(page.getByText(TITLE)).toBeHidden();

        await page.getByRole('button', {name: 'harness: open hub'}).click();
        await expect(page.getByRole('button', {name: 'Close'})).toBeFocused();
        await page.keyboard.press('Escape');
        await expect(page.getByText(TITLE)).toBeHidden();

        await page.getByRole('button', {name: 'harness: open hub'}).click();
        await expect(page.getByText(TITLE)).toBeVisible();
        await page.mouse.click(5, 5);
        await expect(page.getByText(TITLE)).toBeHidden();
    });

    for (const [who, access, card] of [
        ['a System Admin', {can_view: true, can_request: false}, 'Audit history'],
        ['a security approver', {can_view: false, can_request: true}, 'Request Audit Export'],
    ] as const) {
        test(`offers ${who} the ${card} card`, async ({mount, page}) => {
            await routeConfig(page);
            await page.route(`${API}/audit/access`, (route) => route.fulfill({contentType: 'application/json', body: JSON.stringify(access)}));
            await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
            const button = page.getByRole('button', {name: new RegExp(`^\\W*${card}`)});
            await expect(button).toBeVisible();
            await expect(page.getByRole('button', {name: /Audit history|Request Audit Export/})).toHaveCount(1);
        });
    }

    test('offers no audit card to anyone else, or when the check fails', async ({mount, page}) => {
        await routeConfig(page);
        await page.route(`${API}/audit/access`, (route) => route.fulfill({status: 500, body: ''}));
        await mount(<StoreHarness pluginState={open}><RequestHubModal/></StoreHarness>);
        await configLoaded(page);
        await expect.poll(() => tiles(page)).toEqual(ALL_TILES);
        await expect(page.getByRole('button', {name: /Audit history|Request Audit Export/})).toHaveCount(0);
    });
});
