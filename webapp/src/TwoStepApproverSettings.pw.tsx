import React from 'react';

import {TwoStepApproverModeSetting} from './TwoStepApproverSettings';

import {expect, test} from '../playwright/ct-coverage';

type Change = [string, string | boolean];

const ID = 'PluginSettings.Plugins.com+x.twostepapprovermode';
const SIBLING = 'PluginSettings.Plugins.com+x.allowcustomapprovergroups';

test.describe('TwoStepApproverModeSetting', () => {
    test('user-group mode shows the toggle on with the user group pool selected', async ({mount, page}) => {
        await mount(
            <TwoStepApproverModeSetting
                id={ID}
                value='usergroup'
                onChange={() => undefined}
            />,
        );
        await expect(page.getByRole('checkbox')).toBeChecked();
        await expect(page.getByRole('radio', {name: /User group/})).toBeChecked();
        await expect(page.getByRole('radio', {name: /User Attribute/})).not.toBeChecked();
    });

    test('system-admin mode turns the toggle off and hides the pool choice', async ({mount, page}) => {
        await mount(
            <TwoStepApproverModeSetting
                id={ID}
                value='system_admin'
                onChange={() => undefined}
            />,
        );
        await expect(page.getByRole('checkbox')).not.toBeChecked();
        await expect(page.getByRole('radiogroup')).toBeHidden();
    });

    test('turning the toggle on defaults to user groups and enables custom groups', async ({mount, page}) => {
        const changes: Change[] = [];
        await mount(
            <TwoStepApproverModeSetting
                id={ID}
                value='system_admin'
                onChange={(id, v) => changes.push([id, v])}
            />,
        );
        await page.getByRole('checkbox').click();
        expect(changes).toContainEqual([ID, 'usergroup']);
        expect(changes).toContainEqual([SIBLING, true]);
    });

    test('turning the toggle off selects the System Admin backup mode', async ({mount, page}) => {
        const changes: Change[] = [];
        await mount(
            <TwoStepApproverModeSetting
                id={ID}
                value='usergroup'
                onChange={(id, v) => changes.push([id, v])}
            />,
        );
        await page.getByRole('checkbox').click();
        expect(changes.at(-1)).toEqual([ID, 'system_admin']);
    });

    test('choosing the attribute pool commits attribute mode without touching custom groups', async ({mount, page}) => {
        const changes: Change[] = [];
        await mount(
            <TwoStepApproverModeSetting
                id={ID}
                value='usergroup'
                onChange={(id, v) => changes.push([id, v])}
            />,
        );
        await page.getByRole('radio', {name: /User Attribute/}).click();
        expect(changes.at(-1)).toEqual([ID, 'attribute']);
        expect(changes.some(([id]) => id === SIBLING)).toBe(false);
    });

    test('switching from attribute back to user groups re-enables custom groups', async ({mount, page}) => {
        const changes: Change[] = [];
        await mount(
            <TwoStepApproverModeSetting
                id={ID}
                value='attribute'
                onChange={(id, v) => changes.push([id, v])}
            />,
        );
        await page.getByRole('radio', {name: /User group/}).click();
        expect(changes).toContainEqual([ID, 'usergroup']);
        expect(changes).toContainEqual([SIBLING, true]);
    });
});
