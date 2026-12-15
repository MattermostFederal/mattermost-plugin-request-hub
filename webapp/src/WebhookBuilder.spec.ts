import {expect, test} from '@playwright/test';

import {channelLabel, MAX_BOT_WEBHOOKS, validateWebhookDrafts} from './WebhookBuilder';
import type {WebhookDraft} from './WebhookBuilder';

const channels = [
    {id: 'pub', name: 'town-square', display_name: 'Town Square', type: 'O'},
    {id: 'priv', name: 'secret', display_name: 'Secret', type: 'P'},
];

const baseIncoming = (): WebhookDraft => ({
    type: 'incoming',
    channelId: 'pub',
    displayName: 'Alerts',
    description: '',
    username: 'svcbot',
    callbackURL: '',
});

test.describe('validateWebhookDrafts', () => {
    test('accepts a valid incoming draft with username and description', () => {
        expect(validateWebhookDrafts([{
            ...baseIncoming(),
            description: 'CI noise',
            username: 'poster',
        }], channels)).toBeNull();
    });

    test('rejects username over 64 characters', () => {
        expect(validateWebhookDrafts([{
            ...baseIncoming(),
            username: 'u'.repeat(65),
        }], channels)).toContain('username must be 64');
    });

    test('rejects description over 500 characters', () => {
        expect(validateWebhookDrafts([{
            ...baseIncoming(),
            description: 'd'.repeat(501),
        }], channels)).toContain('description must be 500');
    });

    test('rejects outgoing without callback', () => {
        expect(validateWebhookDrafts([{
            ...baseIncoming(),
            type: 'outgoing',
            callbackURL: '',
        }], channels)).toContain('callback URL is required');
    });

    test('enforces the soft cap', () => {
        const rows = Array.from({length: MAX_BOT_WEBHOOKS + 1}, () => baseIncoming());
        expect(validateWebhookDrafts(rows, channels)).toContain(`At most ${MAX_BOT_WEBHOOKS}`);
    });
});

test.describe('channelLabel', () => {
    test('includes public/private and optional team', () => {
        expect(channelLabel(channels[0])).toBe('Town Square (~town-square, public)');
        expect(channelLabel(channels[1], 'Ops')).toBe('Secret (~secret, private) · Ops');
    });
});
