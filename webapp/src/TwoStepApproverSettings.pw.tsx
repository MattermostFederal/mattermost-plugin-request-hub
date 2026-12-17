import React from 'react';

import manifest from './manifest';
import {SecurityApproverGroupSetting, TwoStepApproverModeSetting} from './TwoStepApproverSettings';

import {expect, test} from '../playwright/ct-coverage';

type Change = [string, string | boolean];

const ID = 'PluginSettings.Plugins.com+x.twostepapprovermode';
const SIBLING = 'PluginSettings.Plugins.com+x.allowcustomapprovergroups';
const GROUP_ID = 'PluginSettings.Plugins.com+x.securityapprovergroup';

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

    test('turning the toggle on defaults to user groups without enabling custom groups', async ({mount, page}) => {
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
        expect(changes.some(([id]) => id === SIBLING)).toBe(false);
    });

    test('re-enabling two-step restores the prior attribute pool', async ({mount, page}) => {
        const Harness: React.FC = () => {
            const [value, setValue] = React.useState('attribute');
            return (
                <TwoStepApproverModeSetting
                    id={ID}
                    value={value}
                    onChange={(_id, v) => setValue(String(v))}
                />
            );
        };
        await mount(<Harness/>);
        await page.getByRole('checkbox').click();
        await expect(page.getByRole('checkbox')).not.toBeChecked();
        await page.getByRole('checkbox').click();
        await expect(page.getByRole('checkbox')).toBeChecked();
        await expect(page.getByRole('radio', {name: /User Attribute/})).toBeChecked();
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

    test('switching from attribute back to user groups leaves custom groups untouched', async ({mount, page}) => {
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
        expect(changes.some(([id]) => id === SIBLING)).toBe(false);
    });
});

test.describe('SecurityApproverGroupSetting', () => {
    const pluginState = {
        PluginSettings: {
            Plugins: {
                [manifest.id]: {
                    TwoStepApproverMode: 'usergroup',
                    AllowCustomApproverGroups: true,
                },
            },
        },
    };

    test('hides when two-step pool is not user groups', async ({mount, page}) => {
        await mount(
            <SecurityApproverGroupSetting
                id={GROUP_ID}
                value='security-approvers'
                onChange={() => undefined}
                currentState={{
                    PluginSettings: {
                        Plugins: {
                            [manifest.id]: {
                                TwoStepApproverMode: 'attribute',
                            },
                        },
                    },
                }}
            />,
        );
        await expect(page.getByLabel('Security approver user group')).toHaveCount(0);
    });

    test('accepts typed group names and lists existing groups', async ({mount, page}) => {
        await page.route('**/api/v4/groups**', async (route) => {
            if (route.request().method() !== 'GET' || route.request().url().includes('/members')) {
                await route.fallback();
                return;
            }
            await route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify([
                    {id: 'g1', name: 'security-approvers', display_name: 'Security Approvers', source: 'custom'},
                    {id: 'g2', name: 'ldap-sec', display_name: 'LDAP Sec', source: 'ldap'},
                ]),
            });
        });
        await page.route('**/api/v4/groups/g1/members**', async (route) => {
            await route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify({members: [{id: 'u1', username: 'alice', first_name: 'Alice', last_name: 'A'}], total_member_count: 1}),
            });
        });

        const changes: Change[] = [];
        await mount(
            <SecurityApproverGroupSetting
                id={GROUP_ID}
                value='security-approvers'
                onChange={(id, v) => changes.push([id, v])}
                currentState={pluginState}
            />,
        );

        const text = page.getByLabel('Security approver user group');
        await expect(text).toHaveValue('security-approvers');
        await expect(page.getByLabel('Select existing user group')).toBeVisible();
        await expect(page.getByText('@alice')).toBeVisible();

        await text.fill('ops-security');
        await text.blur();
        expect(changes.at(-1)).toEqual([GROUP_ID, 'ops-security']);
    });

    test('selecting an existing group commits its name', async ({mount, page}) => {
        await page.route('**/api/v4/groups**', async (route) => {
            if (route.request().method() !== 'GET' || route.request().url().includes('/members')) {
                await route.fallback();
                return;
            }
            await route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify([
                    {id: 'g1', name: 'security-approvers', display_name: 'Security Approvers', source: 'custom'},
                    {id: 'g2', name: 'ldap-sec', display_name: 'LDAP Sec', source: 'ldap'},
                ]),
            });
        });
        await page.route('**/api/v4/groups/*/members**', async (route) => {
            await route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify({members: [], total_member_count: 0}),
            });
        });

        const changes: Change[] = [];
        await mount(
            <SecurityApproverGroupSetting
                id={GROUP_ID}
                value='security-approvers'
                onChange={(id, v) => changes.push([id, v])}
                currentState={pluginState}
            />,
        );

        await page.getByLabel('Select existing user group').selectOption('ldap-sec');
        expect(changes.at(-1)).toEqual([GROUP_ID, 'ldap-sec']);
        await expect(page.getByText(/Membership for LDAP/)).toBeVisible();
    });
});
