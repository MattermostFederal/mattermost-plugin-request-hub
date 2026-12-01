import type {Page} from '@playwright/test';
import React from 'react';

import {AuditHistoryModal} from './AuditHistoryModal';
import manifest from './manifest';
import {RequestAuditExportModal} from './RequestAuditExportModal';
import {StoreHarness} from './StoreHarness';

import {expect, test} from '../playwright/ct-coverage';
import {API} from '../playwright/ct-helpers';

const open = {auditHistoryModalOpen: true};
const EXPORT = `/plugins/${manifest.id}/api/v1/audit/export`;

const ROWS = [
    {request_id: 'r1', kind: 'bot', kind_label: 'bot account', title: 'svcbot', status: 'approved', requester_id: 'u1', requester_username: 'alice', created_at: 1, updated_at: 3, event_count: 3, last_event: 'approved'},
    {request_id: 'r2', kind: 'channel', kind_label: 'channel', title: 'Ops Room', status: 'pending', requester_id: 'u2', requester_username: 'bob', created_at: 2, updated_at: 2, event_count: 1, last_event: 'submitted'},
];

// routeAccess answers the access check, with direct export on or off.
async function routeAccess(page: Page, directExport: boolean) {
    await page.route(`${API}/audit/access`, (route) => route.fulfill({
        contentType: 'application/json',
        body: JSON.stringify({can_view: true, can_request: !directExport, direct_export: directExport}),
    }));
}

// routeList answers the list with ROWS (or rows) and records each query.
// Direct export is on unless a test routes the access check itself.
async function routeList(page: Page, rows = ROWS, total = rows.length): Promise<URLSearchParams[]> {
    await routeAccess(page, true);
    const queries: URLSearchParams[] = [];
    await page.route(`${API}/audit/requests**`, (route) => {
        const params = new URL(route.request().url()).searchParams;
        queries.push(params);
        const start = Number(params.get('page') ?? 0) * 25;
        route.fulfill({contentType: 'application/json', body: JSON.stringify({total, requests: rows.slice(start, start + 25)})});
    });
    return queries;
}

test.describe('AuditHistoryModal', () => {
    test('renders nothing while closed', async ({mount, page}) => {
        await mount(<StoreHarness><AuditHistoryModal/></StoreHarness>);
        await expect(page.getByText('Audit history')).toBeHidden();
    });

    test('lists the requests with download links for the whole history', async ({mount, page}) => {
        await routeList(page);
        await mount(<StoreHarness pluginState={open}><AuditHistoryModal/></StoreHarness>);

        await expect(page.getByText('2 requests')).toBeVisible();
        await expect(page.getByRole('row')).toHaveCount(3);
        await expect(page.getByRole('row').nth(1)).toContainText('svcbot');
        await expect(page.getByRole('row').nth(1)).toContainText('@alice');
        await expect(page.getByRole('link', {name: 'Download CSV'})).toHaveAttribute('href', `${EXPORT}?format=csv`);
        await expect(page.getByRole('link', {name: 'Download JSON'})).toHaveAttribute('href', `${EXPORT}?format=json`);
        await expect(page.getByRole('button', {name: 'Columns (one bot per column)'})).toBeVisible();
        await expect(page.getByRole('link', {name: 'Download inventory PDF'})).toHaveAttribute('href', `${EXPORT}?type=bot_inventory&format=pdf&layout=column`);
        await expect(page.getByRole('link', {name: 'Download inventory CSV'})).toHaveAttribute('href', `${EXPORT}?type=bot_inventory&format=csv&layout=column`);
        await expect(page.getByRole('link', {name: 'Download inventory JSON'})).toHaveAttribute('href', `${EXPORT}?type=bot_inventory&format=json&layout=column`);
        await page.getByRole('button', {name: 'Rows (one bot per row)'}).click();
        await expect(page.getByRole('link', {name: 'Download inventory CSV'})).toHaveAttribute('href', `${EXPORT}?type=bot_inventory&format=csv&layout=row`);
        await page.getByLabel('Include recommended-extra inventory columns').check();
        await expect(page.getByRole('link', {name: 'Download inventory CSV'})).toHaveAttribute('href', `${EXPORT}?type=bot_inventory&format=csv&layout=row&verbose=1`);
    });

    test('offers a request instead of downloads while direct export is off', async ({mount, page}) => {
        await routeList(page);
        await page.unroute(`${API}/audit/access`);
        await routeAccess(page, false);
        await mount(<StoreHarness pluginState={open}><AuditHistoryModal/><RequestAuditExportModal/></StoreHarness>);

        await expect(page.getByText('Direct downloads are off. Another System Admin approves each export.')).toBeVisible();
        await expect(page.getByRole('link', {name: 'Download CSV'})).toHaveCount(0);
        await expect(page.getByRole('link', {name: 'Download inventory PDF'})).toHaveCount(0);
        await page.getByRole('button', {name: 'Request an export'}).click();
        await expect(page.getByRole('heading', {name: 'Request Audit Export'})).toBeVisible();
        await expect(page.getByRole('heading', {name: 'Audit history'})).toBeHidden();
    });

    test('search, type and status narrow the list and the download', async ({mount, page}) => {
        const queries = await routeList(page);
        await mount(<StoreHarness pluginState={open}><AuditHistoryModal/></StoreHarness>);
        await expect(page.getByText('2 requests')).toBeVisible();

        await page.getByLabel('Search').fill('alice');
        await expect.poll(() => queries.at(-1)?.get('q')).toBe('alice');
        await page.getByLabel('Type').selectOption('bot');
        await expect.poll(() => queries.at(-1)?.get('kind')).toBe('bot');
        await page.getByLabel('Status').selectOption('approved');
        await expect.poll(() => queries.at(-1)?.get('status')).toBe('approved');

        // Bot-type view keeps ticket-event downloads, labelled separately from inventory.
        await expect(page.getByText('Bot ticket events (not the inventory):')).toBeVisible();
        await expect(page.getByRole('link', {name: 'Download CSV'})).toHaveAttribute('href', `${EXPORT}?format=csv&kind=bot`);
        await expect(page.getByRole('link', {name: 'Download inventory CSV'})).toHaveAttribute('href', `${EXPORT}?type=bot_inventory&format=csv&layout=column`);
        await expect(page.getByText('Bot inventory CSV/PDF layout:')).toBeVisible();
    });

    test('loads more pages', async ({mount, page}) => {
        const many = Array.from({length: 30}, (_, i) => ({...ROWS[0], request_id: `r${i}`, title: `bot${i}`}));
        await routeList(page, many);
        await mount(<StoreHarness pluginState={open}><AuditHistoryModal/></StoreHarness>);
        await expect(page.getByRole('row')).toHaveCount(26);
        await page.getByRole('button', {name: 'Load more'}).click();
        await expect(page.getByRole('row')).toHaveCount(31);
        await expect(page.getByRole('button', {name: 'Load more'})).toBeHidden();
    });

    test('shows a request\'s timeline, with messages and details', async ({mount, page}) => {
        const botId = 'abcdefghijklmnopqrstuvwx';
        await routeList(page);
        await page.route(`${API}/audit/request?id=r1`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({
                summary: ROWS[0],
                requester_username: 'alice',
                history: {
                    request_id: 'r1',
                    kind: 'bot',
                    status: 'approved',
                    created_at: 1,
                    updated_at: 3,
                    events: [
                        {at: 1, event: 'submitted', actor_id: 'u1', actor_name: 'alice', outcome: 'success', note: '@alice submitted a bot account request'},
                        {at: 2, event: 'message_relayed', actor_id: 'u1', actor_name: 'alice', outcome: 'success', note: '@alice wrote in a bot account ticket thread', detail: {message: 'please hurry', direction: 'requester_to_approvers'}},
                        {at: 3, event: 'approved', actor_id: 'u9', actor_name: 'sec', outcome: 'success', note: 'approved', detail: {bot_user_id: botId}},
                        {at: 4, event: 'decision_refused', actor_id: 'u9', outcome: 'fail', note: 'User u9 could not approve', detail: {reason: 'no permission'}},
                    ],
                },
            }),
        }));
        await page.route(`${API}/audit/bot_forensic**`, (route) => {
            const url = new URL(route.request().url());
            expect(url.searchParams.get('bot')).toBe(botId);
            route.fulfill({
                contentType: 'application/json',
                body: JSON.stringify({
                    bot_id: botId,
                    since: Number(url.searchParams.get('since')),
                    until: Number(url.searchParams.get('until')),
                    bot_status: 'active',
                    rh_managed: true,
                    post_count: 1,
                    bot: {username: 'svcbot'},
                    membership_live: [{team_name: 'Ops', channel_name: 'Alerts', channel_id: 'c1', channel_type: 'O'}],
                    membership_drift: [{
                        channel_name: 'Alerts',
team_name: 'Ops',
channel_id: 'c1',
                        in_approved: true,
in_live: true,
approved_role: 'home',
status: 'ok',
posts_in_window: 1,
evidence_note: 'home channel',
                    }],
                    drift_summary: {
                        ok: 1,
undeclared: 0,
missing_approved: 0,
posts_in_undeclared: 0,
                        needs_review: false,
headline: 'live membership matches the RH approved set',
                    },
                    posts: [{id: 'p1', channel_id: 'c1', create_at: 2, message: 'hello from svcbot'}],
                }),
            });
        });
        await mount(<StoreHarness pluginState={open}><AuditHistoryModal/></StoreHarness>);

        await page.getByRole('button', {name: 'svcbot'}).click();

        await expect(page.getByText('bot account request: svcbot')).toBeVisible();
        const events = page.getByRole('list', {name: 'Events'}).getByRole('listitem');
        await expect(events).toHaveCount(4);
        await expect(events.nth(0)).toContainText('Submitted');
        await expect(events.nth(1).locator('blockquote')).toHaveText('please hurry');
        await expect(events.nth(3)).toContainText('failed');
        await events.nth(3).getByText('Details').click();
        await expect(events.nth(3).locator('pre')).toContainText('no permission');
        await expect(page.getByRole('link', {name: 'Download CSV'})).toHaveAttribute('href', `${EXPORT}?format=csv&request=r1`);
        const zipHref = await page.getByRole('link', {name: 'Download forensic ZIP'}).getAttribute('href');
        expect(zipHref).toContain(`${EXPORT}?type=bot_forensic&format=csv&bot=${botId}`);
        expect(zipHref).toMatch(/since=\d+/);
        expect(zipHref).toMatch(/until=\d+/);
        await expect(page.getByRole('link', {name: 'Download forensic JSON'})).toBeVisible();
        await expect(page.getByText('Bot activity (live)')).toBeHidden();
        await page.getByRole('button', {name: 'Load bot activity'}).click();
        await expect(page.getByText('Bot activity (live)')).toBeVisible();
        await expect(page.getByText('In sync')).toBeVisible();
        await expect(page.getByRole('list', {name: 'Bot posts'}).getByRole('listitem')).toContainText('hello from svcbot');

        await page.getByRole('button', {name: '← All requests'}).click();
        await expect(page.getByText('2 requests')).toBeVisible();
    });

    test('says when the history cannot load', async ({mount, page}) => {
        await page.route(`${API}/audit/requests**`, (route) => route.fulfill({status: 403, body: 'only System Admins can read the audit history'}));
        await mount(<StoreHarness pluginState={open}><AuditHistoryModal/></StoreHarness>);
        await expect(page.getByRole('alert')).toHaveText('Could not load the audit history: only System Admins can read the audit history');
    });

    test('reopening after Load more starts again from the first page', async ({mount, page}) => {
        const many = Array.from({length: 30}, (_, i) => ({...ROWS[0], request_id: `r${i}`, title: `bot${i}`}));
        await routeList(page, many);
        await mount(<StoreHarness pluginState={open}><AuditHistoryModal/></StoreHarness>);
        await page.getByRole('button', {name: 'Load more'}).click();
        await expect(page.getByRole('row')).toHaveCount(31);
        await page.keyboard.press('Escape');
        await expect(page.getByRole('dialog')).toBeHidden();

        await page.getByRole('button', {name: 'harness: open audit history'}).click();
        await expect(page.getByRole('row')).toHaveCount(26);
        await expect(page.getByRole('button', {name: 'Load more'})).toBeVisible();
    });

    test('Escape and the close button close it', async ({mount, page}) => {
        await routeList(page);
        await mount(<StoreHarness pluginState={open}><AuditHistoryModal/></StoreHarness>);
        await expect(page.getByText('2 requests')).toBeVisible();
        await page.keyboard.press('Escape');
        await expect(page.getByRole('dialog')).toBeHidden();
        await page.getByRole('button', {name: 'harness: open audit history'}).click();
        await page.getByRole('button', {name: 'Close'}).click();
        await expect(page.getByRole('dialog')).toBeHidden();
    });
});
