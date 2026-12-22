import type {Page} from '@playwright/test';
import React from 'react';

import {RenewBotQuestionnaireModal} from './RenewBotQuestionnaireModal';
import {StoreHarness} from './StoreHarness';

import {expect, test} from '../playwright/ct-coverage';
import {API} from '../playwright/ct-helpers';

const TITLE = 'Renew bot questionnaire';
const open = {botRenewalModalOpen: true};
const pdf = {name: 'questionnaire.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.7\n')};

const dueBot = {
    bot_user_id: 'b1',
    username: 'svcbot',
    display_name: 'Service Bot',
    reason: 'It has no bot questionnaire on file.',
    deadline: Date.UTC(2027, 0, 15),
};

async function routeRenewals(page: Page, bots: unknown[]) {
    await page.route(`${API}/bot_renewals`, (route) => route.fulfill({
        contentType: 'application/json',
        body: JSON.stringify({bots}),
    }));
}

test.describe('RenewBotQuestionnaireModal', () => {
    test('renders nothing while closed', async ({mount, page}) => {
        await mount(<StoreHarness><RenewBotQuestionnaireModal/></StoreHarness>);
        await expect(page.getByText(TITLE)).toBeHidden();
    });

    test('picks the only bot and links its prefilled questionnaire', async ({mount, page}) => {
        await routeRenewals(page, [dueBot]);
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        await expect(page.getByLabel('Bot', {exact: true})).toHaveValue('b1');
        await expect(page.getByText('It has no bot questionnaire on file.')).toBeVisible();
        await expect(page.getByText('Deactivated on January 15, 2027 (UTC) unless renewed.')).toBeVisible();
        await expect(page.getByRole('link', {name: 'Download questionnaire'})).toHaveAttribute('href', /bot_questionnaire\.pdf\?renew_bot_id=b1$/);
    });

    test('needs the questionnaire attached', async ({mount, page}) => {
        await routeRenewals(page, [dueBot]);
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        await page.getByRole('button', {name: 'Submit renewal'}).click();
        await expect(page.getByRole('alert')).toHaveText('Attach the completed bot questionnaire.');
    });

    test('shows the questions left unanswered', async ({mount, page}) => {
        await routeRenewals(page, [dueBot]);
        await page.route(`${API}/bot_questionnaire`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({error: 'Answer these questions:', missing: ['Where does it run?']}),
        }));
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        await page.getByLabel('Attach the completed questionnaire').setInputFiles(pdf);
        await expect(page.getByRole('alert')).toContainText('Answer these questions:');
        await expect(page.getByText('Where does it run?')).toBeVisible();
    });

    test('attaches and submits the renewal', async ({mount, page}) => {
        await routeRenewals(page, [dueBot]);
        await page.route(`${API}/bot_questionnaire`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({id: 'stage1', answered: 4, total: 4}),
        }));
        let sent: Record<string, unknown> = {};
        await page.route(`${API}/submit_bot_renewal`, async (route) => {
            sent = route.request().postDataJSON();
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Renewal queued.'})});
        });
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        await page.getByLabel('Attach the completed questionnaire').setInputFiles(pdf);
        await expect(page.getByText('Attached: 4 of 4 questions answered.')).toBeVisible();
        await page.getByRole('button', {name: 'Submit renewal'}).click();

        await expect(page.getByText('Renewal queued.')).toBeVisible();
        expect(sent).toEqual({bot_user_id: 'b1', questionnaire_id: 'stage1'});
        await page.getByRole('button', {name: 'Done'}).click();
        await expect(page.getByText(TITLE)).toBeHidden();
    });

    test('the bot can\'t be switched while the renewal is being sent', async ({mount, page}) => {
        await routeRenewals(page, [dueBot, {...dueBot, bot_user_id: 'b2', username: 'otherbot', display_name: 'Other Bot'}]);
        await page.route(`${API}/bot_questionnaire`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({id: 'stage1', answered: 4, total: 4}),
        }));
        let release = () => {};
        const held = new Promise<void>((resolve) => {
            release = resolve;
        });
        await page.route(`${API}/submit_bot_renewal`, async (route) => {
            await held;
            await route.fulfill({contentType: 'application/json', body: JSON.stringify({message: 'Renewal queued.'})});
        });
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        const picker = page.getByLabel('Bot', {exact: true});
        await picker.selectOption('b1');
        await page.getByLabel('Attach the completed questionnaire').setInputFiles(pdf);
        await expect(page.getByText('Attached: 4 of 4 questions answered.')).toBeVisible();
        await page.getByRole('button', {name: 'Submit renewal'}).click();
        await expect(picker).toBeDisabled();
        release();
        await expect(page.getByText('Renewal queued.')).toBeVisible();
    });

    test('shows the server refusal', async ({mount, page}) => {
        await routeRenewals(page, [dueBot]);
        await page.route(`${API}/bot_questionnaire`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({id: 'stage1', answered: 4, total: 4}),
        }));
        await page.route(`${API}/submit_bot_renewal`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({error: '@svcbot already has a questionnaire renewal waiting for review.'}),
        }));
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        await page.getByLabel('Attach the completed questionnaire').setInputFiles(pdf);
        await expect(page.getByText('Attached: 4 of 4 questions answered.')).toBeVisible();
        await page.getByRole('button', {name: 'Submit renewal'}).click();
        await expect(page.getByRole('alert')).toHaveText('@svcbot already has a questionnaire renewal waiting for review.');
    });

    test('attaching a questionnaire clears the last submit error', async ({mount, page}) => {
        await routeRenewals(page, [dueBot]);
        await page.route(`${API}/bot_questionnaire`, (route) => route.fulfill({
            contentType: 'application/json',
            body: JSON.stringify({id: 'stage1', answered: 4, total: 4}),
        }));
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        await page.getByRole('button', {name: 'Submit renewal'}).click();
        await expect(page.getByRole('alert')).toHaveText('Attach the completed bot questionnaire.');
        await page.getByLabel('Attach the completed questionnaire').setInputFiles(pdf);
        await expect(page.getByText('Attached: 4 of 4 questions answered.')).toBeVisible();
        await expect(page.getByRole('alert')).toBeHidden();
    });

    test('a bot under review offers no upload', async ({mount, page}) => {
        await routeRenewals(page, [{...dueBot, pending: true}, {...dueBot, bot_user_id: 'b2', username: 'other', display_name: '', deactivated: true}]);
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        await expect(page.getByLabel('Bot', {exact: true})).toHaveValue('b2', {timeout: 5000});
        await expect(page.getByText('Deactivated until a renewal is approved.')).toBeVisible();
        await page.getByLabel('Bot', {exact: true}).selectOption('b1');
        await expect(page.getByText('A renewal is waiting for review.')).toBeVisible();
        await expect(page.getByLabel('Attach the completed questionnaire')).toBeHidden();
        await expect(page.getByRole('button', {name: 'Submit renewal'})).toBeDisabled();
    });

    test('says when the list could not load', async ({mount, page}) => {
        await page.route(`${API}/bot_renewals`, (route) => route.fulfill({status: 500, body: 'x'}));
        await mount(<StoreHarness pluginState={open}><RenewBotQuestionnaireModal/></StoreHarness>);
        await expect(page.getByRole('alert')).toHaveText('Could not load your bots. Try again.');
    });
});
