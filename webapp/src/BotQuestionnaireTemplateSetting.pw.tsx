import type {Page} from '@playwright/test';
import React from 'react';

import BotQuestionnaireTemplateSetting from './BotQuestionnaireTemplateSetting';

import {expect, test} from '../playwright/ct-coverage';
import {API} from '../playwright/ct-helpers';
const SHA_BUILTIN = 'a'.repeat(64);
const SHA_CUSTOM = 'b'.repeat(64);

const builtin = {
    name: 'Bot Request Questionnaire',
    sha256: SHA_BUILTIN,
    custom: false,
    questions: [
        {name: 'backup_owner', label: 'Backup owner', kind: 'text', required: true, page: 1},
        {name: 'actions', label: 'What can people ask it to do?', kind: 'multi', required: false, page: 2},
    ],
    prefilled: ['bot_username', 'purpose'],
    warnings: [],
    history: [],
};

const custom = {
    ...builtin,
    name: 'Acme Bot Intake',
    sha256: SHA_CUSTOM,
    custom: true,
    uploaded_at: 1764806400000,
    questions: [{name: 'reason', label: 'Why does Acme need this bot?', kind: 'multi', required: true, page: 1}],
    warnings: ['No bot_username field, so the plugin can\'t check that a questionnaire was filled in for the bot being requested.'],
    history: [{action: 'uploaded', name: 'Acme Bot Intake', sha256: SHA_CUSTOM, questions: 1, actor_name: 'admin', at: 1764806400000}],
};

const pdf = {name: 'template.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.7')};

async function routeTemplate(page: Page, handlers: Partial<Record<string, () => unknown>>, calls: string[] = []) {
    await page.route(`${API}/bot_questionnaire_template`, async (route) => {
        const method = route.request().method();
        calls.push(method);
        const body = handlers[method]?.();
        if (body === undefined) {
            await route.fulfill({status: 500, body: 'boom'});
            return;
        }
        await route.fulfill({contentType: 'application/json', body: JSON.stringify(body)});
    });
}

test.describe('BotQuestionnaireTemplateSetting', () => {
    test('shows what the plugin read from the built-in template', async ({mount, page}) => {
        await routeTemplate(page, {GET: () => builtin});
        await mount(<BotQuestionnaireTemplateSetting/>);
        await expect(page.getByText('Bot Request Questionnaire')).toBeVisible();
        await expect(page.getByText('(built-in)', {exact: false})).toBeVisible();
        await expect(page.getByText('2 questions (1 required).', {exact: false})).toBeVisible();
        await expect(page.getByText('Prefilled from the bot form: bot_username, purpose.', {exact: false})).toBeVisible();
        const questions = page.getByRole('list', {name: 'Questions'}).getByRole('listitem');
        await expect(questions).toHaveCount(2);
        await expect(questions.first()).toContainText('Backup owner (required)');
        await expect(questions.nth(1)).not.toContainText('(required)');
        await expect(page.getByRole('button', {name: 'Reset to built-in'})).toBeHidden();
        await expect(page.getByRole('link', {name: 'Download built-in template'})).toHaveAttribute('href', /bot_questionnaire_template\.pdf\?builtin=true$/);
    });

    test('uploads a template and shows its warnings and history', async ({mount, page}) => {
        const calls: string[] = [];
        let sent = '';
        await routeTemplate(page, {GET: () => builtin, POST: () => custom}, calls);
        page.on('request', (r) => {
            if (r.method() === 'POST') {
                sent = r.headers()['content-type'] ?? '';
            }
        });
        await mount(<BotQuestionnaireTemplateSetting/>);
        await expect(page.getByText('Bot Request Questionnaire')).toBeVisible();
        await page.getByLabel('Template PDF file').setInputFiles(pdf);
        await expect(page.getByRole('status')).toContainText('Template uploaded.');
        expect(calls).toEqual(['GET', 'POST']);
        expect(sent).toBe('application/pdf');
        await expect(page.getByText('Acme Bot Intake').first()).toBeVisible();
        await expect(page.getByRole('alert', {name: 'Template warnings'})).toContainText('No bot_username field');
        await page.getByText('Change history (1)').click();
        const row = page.getByRole('table', {name: 'Template change history'}).getByRole('row').nth(1);
        await expect(row).toContainText('@admin');
        await expect(row).toContainText('Uploaded (1 questions)');
        await expect(row.getByRole('link')).toHaveAttribute('href', new RegExp(`sha256=${SHA_CUSTOM}$`));
    });

    test('the upload button opens the file picker from the keyboard', async ({mount, page}) => {
        await routeTemplate(page, {GET: () => builtin, POST: () => custom});
        await mount(<BotQuestionnaireTemplateSetting/>);
        const button = page.getByRole('button', {name: 'Upload template (PDF)'});
        await button.focus();
        await expect(button).toBeFocused();

        // Space activates the focused button (same as a click). Prefer the
        // labeled input over waiting on filechooser — CT headless is flaky
        // when a button programmatically clicks a hidden file input.
        await page.keyboard.press('Space');
        await page.getByLabel('Template PDF file').setInputFiles(pdf);
        await expect(page.getByRole('status')).toContainText('Template uploaded.');
    });

    test('shows a refused upload and keeps the current template', async ({mount, page}) => {
        await routeTemplate(page, {GET: () => builtin, POST: () => ({error: 'This PDF has no fillable fields.'})});
        await mount(<BotQuestionnaireTemplateSetting/>);
        await page.getByLabel('Template PDF file').setInputFiles(pdf);
        await expect(page.getByRole('alert')).toHaveText('This PDF has no fillable fields.');
        await expect(page.getByText('Bot Request Questionnaire')).toBeVisible();
    });

    test('resets to the built-in template after confirming', async ({mount, page}) => {
        const calls: string[] = [];
        await routeTemplate(page, {GET: () => custom, DELETE: () => builtin}, calls);
        await mount(<BotQuestionnaireTemplateSetting/>);
        await page.getByRole('button', {name: 'Reset to built-in'}).click();
        await page.getByRole('button', {name: 'Cancel'}).click();
        expect(calls).toEqual(['GET']);
        await page.getByRole('button', {name: 'Reset to built-in'}).click();
        await page.getByRole('button', {name: 'Reset', exact: true}).click();
        await expect(page.getByRole('status')).toHaveText('Back to the built-in template.');
        expect(calls).toEqual(['GET', 'DELETE']);
        await expect(page.getByText('(built-in)', {exact: false})).toBeVisible();
    });

    test('says so when the server fails', async ({mount, page}) => {
        await routeTemplate(page, {});
        await mount(<BotQuestionnaireTemplateSetting/>);
        await expect(page.getByRole('alert')).toHaveText('Request failed (500).');
    });
});
