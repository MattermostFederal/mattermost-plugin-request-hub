import React from 'react';

import AllowRequestTypeRow from './AllowRequestTypeRow';

import {expect, test} from '../playwright/ct-coverage';

type Change = [string, boolean];

const FIRST_ID = 'PluginSettings.Plugins.com+x.allowchannelrequests';
const OTHER_ID = 'PluginSettings.Plugins.com+x.allowwebhookrequests';

test.describe('AllowRequestTypeRow', () => {
    test('renders the column header only for the first request type', async ({mount, page}) => {
        await mount(
            <AllowRequestTypeRow
                id={FIRST_ID}
                label='Channel creation'
                helpText='Users can request new channels.'
                value={true}
                onChange={() => undefined}
            />,
        );
        await expect(page.getByText('Request type', {exact: true})).toBeVisible();
        await expect(page.getByText('Enabled', {exact: true})).toBeVisible();
        await expect(page.getByText('Description', {exact: true})).toBeVisible();
        await expect(page.getByText('Channel creation')).toBeVisible();
        await expect(page.getByText('Users can request new channels.')).toBeVisible();
        await expect(page.getByRole('checkbox')).toBeChecked();
    });

    test('omits the header for a non-first request type', async ({mount, page}) => {
        await mount(
            <AllowRequestTypeRow
                id={OTHER_ID}
                label='Webhooks'
                helpText='Users can request webhooks.'
                value={false}
                onChange={() => undefined}
            />,
        );
        await expect(page.getByText('Request type', {exact: true})).toBeHidden();
        await expect(page.getByRole('checkbox')).not.toBeChecked();
    });

    test('toggling fires onChange with the new boolean', async ({mount, page}) => {
        const changes: Change[] = [];
        await mount(
            <AllowRequestTypeRow
                id={OTHER_ID}
                label='Webhooks'
                value={false}
                onChange={(id, v) => changes.push([id, v])}
            />,
        );
        await page.getByRole('checkbox').click();
        expect(changes.at(-1)).toEqual([OTHER_ID, true]);
    });

    test('treats the string "true" as checked', async ({mount, page}) => {
        await mount(
            <AllowRequestTypeRow
                id={FIRST_ID}
                label='Channel creation'
                value={'true'}
                onChange={() => undefined}
            />,
        );
        await expect(page.getByRole('checkbox')).toBeChecked();
    });
});
