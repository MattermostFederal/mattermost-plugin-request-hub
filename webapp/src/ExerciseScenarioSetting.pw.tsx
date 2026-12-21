import manifest from 'manifest';
import React from 'react';

import ExerciseScenarioSetting from './ExerciseScenarioSetting';
import {ExerciseScenarioSettingHarness} from './ExerciseScenarioSettingHarness';

import {expect, test} from '../playwright/ct-coverage';

const ID = 'PluginSettings.Plugins.com+x.exercisescenariojson';

const config = (enableExercise: boolean) => ({
    PluginSettings: {Plugins: {[manifest.id]: {EnableExercise: enableExercise}}},
});

test.describe('ExerciseScenarioSetting', () => {
    test('stays hidden while exercise mode is off', async ({mount, page}) => {
        await mount(
            <ExerciseScenarioSetting
                id={ID}
                value=''
                config={config(false)}
                onChange={() => undefined}
            />,
        );
        await expect(page.getByRole('textbox')).toBeHidden();
        await expect(page.getByRole('button', {name: 'Load example'})).toBeHidden();
    });

    test('shows the editor once exercise mode is on', async ({mount, page}) => {
        await mount(
            <ExerciseScenarioSetting
                id={ID}
                value=''
                config={config(true)}
                onChange={() => undefined}
            />,
        );
        await expect(page.getByRole('textbox')).toBeVisible();
        await expect(page.getByRole('button', {name: 'Load example'})).toBeVisible();
    });

    test('Load example fills a sample scenario', async ({mount, page}) => {
        const changes: string[] = [];
        await mount(
            <ExerciseScenarioSetting
                id={ID}
                value=''
                config={config(true)}
                onChange={(_id, v) => changes.push(v)}
            />,
        );
        await page.getByRole('button', {name: 'Load example'}).click();
        expect(changes.at(-1)).toContain('"Example Exercise"');
        expect(changes.at(-1)).toContain('operations');
    });

    test('typing in the editor emits the raw value', async ({mount, page}) => {
        const changes: string[] = [];
        await mount(
            <ExerciseScenarioSettingHarness
                id={ID}
                config={config(true)}
                onChange={(_id, v) => changes.push(v)}
            />,
        );
        await page.getByRole('textbox').fill('{"id":"x"}');
        expect(changes.at(-1)).toBe('{"id":"x"}');
    });
});
