import React from 'react';

import PrefixesSection from './PrefixesSection';

import {expect, test} from '../playwright/ct-coverage';

test.describe('PrefixesSection', () => {
    test('is collapsed by default and shows a one-line summary', async ({mount, page}) => {
        await mount(
            <PrefixesSection
                sectionTitle='Channel domain prefixes'
                settingsList={<div data-testid='editors'>{'prefix editors'}</div>}
            />,
        );
        await expect(page.getByText('Channel domain prefixes')).toBeVisible();
        await expect(page.getByText('Optional.', {exact: false})).toBeVisible();
        await expect(page.getByTestId('editors')).toBeHidden();
        await expect(page.getByRole('button')).toHaveAttribute('aria-expanded', 'false');
    });

    test('expands to reveal the editors when toggled', async ({mount, page}) => {
        await mount(
            <PrefixesSection
                sectionTitle='Channel domain prefixes'
                settingsList={<div data-testid='editors'>{'prefix editors'}</div>}
            />,
        );
        await page.getByRole('button').click();
        await expect(page.getByTestId('editors')).toBeVisible();
        await expect(page.getByRole('button')).toHaveAttribute('aria-expanded', 'true');
        await expect(page.getByText('Optional.', {exact: false})).toBeHidden();
    });
});
