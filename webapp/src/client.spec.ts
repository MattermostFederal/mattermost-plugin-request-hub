import {expect, test} from '@playwright/test';
import manifest from 'manifest';

import {
    botQuestionnaireURL,
    fetchBotForm,
    fetchBotMembershipChannels,
    fetchEnabledRequestTypes,
    fetchEnabledRequestTypesStrict,
    fetchManageableUserGroups,
    fetchOwnedBots,
    fetchPrefixes,
    fetchSidebarCategories,
    submitAdminRequest,
    submitBotManageRequest,
    submitBotRequest,
    submitBotTransferRequest,
    submitChannelRequest,
    submitIncomingWebhookRequest,
    submitOutgoingWebhookRequest,
    submitTeamAdminRequest,
    submitTeamCreationRequest,
    submitTeamGuestRequest,
    submitTeamMemberRequest,
    submitUserGroupManageRequest,
    submitUserGroupRequest,
    submitWebhookTransferRequest,
    uploadBotQuestionnaire,
} from './client';
import type {ChannelRequestPayload} from './client';

type Call = {url: string; init?: RequestInit};

const originalFetch = globalThis.fetch;
const originalDocument = (globalThis as {document?: unknown}).document;

let calls: Call[];

// mockFetch replaces fetch with one that records each call and answers with
// the given status and body. A body of undefined makes json() throw, like an
// empty or non-JSON response.
function mockFetch(status: number, body?: unknown) {
    globalThis.fetch = (async (url: string, init?: RequestInit) => {
        calls.push({url, init});
        return {
            ok: status >= 200 && status < 300,
            status,
            json: async () => {
                if (body === undefined) {
                    throw new SyntaxError('Unexpected end of JSON input');
                }
                return body;
            },
        };
    }) as unknown as typeof globalThis.fetch;
}

function setCookie(cookie: string) {
    (globalThis as {document?: unknown}).document = {cookie};
}

function headersOf(call: Call): Record<string, string> {
    return call.init?.headers as Record<string, string>;
}

const payload: ChannelRequestPayload = {
    team_id: 'team1',
    display_name: 'Ops',
    name: 'ops',
    prefix: 'team-',
    purpose: '',
    channel_type: 'O',
    members: ['alice'],
    admin_members: [],
};

test.beforeEach(() => {
    calls = [];
});

test.afterEach(() => {
    globalThis.fetch = originalFetch;
    if (originalDocument === undefined) {
        delete (globalThis as {document?: unknown}).document;
    } else {
        (globalThis as {document?: unknown}).document = originalDocument;
    }
});

// The CSRF token is read from the MMCSRF cookie and sent on every POST.
test.describe('CSRF token header', () => {
    const tokenSent = async () => {
        mockFetch(200, {});
        await submitChannelRequest(payload);
        return headersOf(calls[0])['X-CSRF-Token'];
    };

    test('is empty without a document', async () => {
        expect(await tokenSent()).toBe('');
    });

    test('reads the MMCSRF cookie', async () => {
        setCookie('MMUSERID=u1; MMCSRF=token123; other=x');
        expect(await tokenSent()).toBe('token123');
    });

    test('is empty when the cookie is missing', async () => {
        setCookie('MMUSERID=u1');
        expect(await tokenSent()).toBe('');
    });
});

test.describe('fetchPrefixes', () => {
    test('returns the prefix list', async () => {
        const list = [{prefix: 'team-', description: 'Team', suffix_regex: ''}];
        mockFetch(200, list);
        expect(await fetchPrefixes()).toEqual(list);
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/prefixes`);
        expect(calls[0].init?.method).toBe('GET');
    });

    test('returns an empty list for a non-array body', async () => {
        mockFetch(200, {unexpected: true});
        expect(await fetchPrefixes()).toEqual([]);
    });

    test('throws on a non-OK status', async () => {
        mockFetch(500, {});
        await expect(fetchPrefixes()).rejects.toThrow('Failed to load prefixes (500)');
    });
});

([
    ['submitChannelRequest', () => submitChannelRequest(payload), 'create'],
    ['submitAdminRequest', () => submitAdminRequest({channel_id: 'chan1', nominees: ['alice']}), 'request_admin'],
    ['submitTeamCreationRequest', () => submitTeamCreationRequest({display_name: 'Team Two', type: 'O'}), 'submit_team_creation'],
    ['submitTeamAdminRequest', () => submitTeamAdminRequest({team_id: 'team1'}), 'submit_team_admin_request'],
    ['submitTeamMemberRequest', () => submitTeamMemberRequest({team_id: 'team1', nominees: ['alice']}), 'submit_team_member_request'],
    ['submitTeamGuestRequest', () => submitTeamGuestRequest({team_id: 'team1', email: 'guest@example.com', channel_ids: ['chan1']}), 'submit_team_guest_request'],
    ['submitBotRequest', () => submitBotRequest({username: 'helper-bot', display_name: 'Helper', purpose: 'CI', backup_owner: 'pat', home_team_id: 'team1', home_channel_id: 'chan1'}), 'submit_bot_request'],
    ['submitBotManageRequest', () => submitBotManageRequest({bot_user_id: 'bot1', issue_token: true, join_channel_ids: ['chan1']}), 'submit_bot_manage_request'],
    ['submitIncomingWebhookRequest', () => submitIncomingWebhookRequest({channel_id: 'chan1', display_name: 'Alerts'}), 'submit_incoming_webhook_request'],
    ['submitOutgoingWebhookRequest', () => submitOutgoingWebhookRequest({channel_id: 'chan1', display_name: 'Relay', callback_url: 'https://example.com/hook'}), 'submit_outgoing_webhook_request'],
    ['submitBotTransferRequest', () => submitBotTransferRequest({bot_user_id: 'b1', action: 'transfer', new_owner_user_id: 'u2'}), 'submit_bot_transfer_request'],
    ['submitWebhookTransferRequest', () => submitWebhookTransferRequest({hook_id: 'h1', action: 'reassign', new_owner_user_id: 'u2'}), 'submit_webhook_transfer_request'],
    ['submitUserGroupRequest', () => submitUserGroupRequest({display_name: 'Security Reviewers', name: 'security-reviewers', members: ['alice']}), 'submit_user_group_request'],
    ['submitUserGroupManageRequest', () => submitUserGroupManageRequest({group_id: 'g1', action: 'add', nominees: ['alice']}), 'submit_user_group_manage_request'],
] as const).forEach(([name, submit, path]) => {
    test.describe(name, () => {
        test('posts JSON with the CSRF token', async () => {
            setCookie('MMCSRF=token123');
            mockFetch(200, {message: 'ok'});
            expect(await submit()).toEqual({message: 'ok'});
            expect(typeof calls[0].init?.body).toBe('string');
            expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/${path}`);
            expect(calls[0].init?.method).toBe('POST');
            expect(headersOf(calls[0])['X-CSRF-Token']).toBe('token123');
            expect(headersOf(calls[0])['Content-Type']).toBe('application/json');
        });

        test('returns the server error message', async () => {
            mockFetch(400, {error: 'Channel name is already taken'});
            expect(await submit()).toEqual({error: 'Channel name is already taken'});
        });

        test('builds an error when a failed response has no error body', async () => {
            mockFetch(502);
            expect(await submit()).toEqual({error: 'Request failed (502). Please try again.'});
        });

        test('returns an empty result for a successful response with no body', async () => {
            mockFetch(200);
            expect(await submit()).toEqual({});
        });
    });
});

test.describe('webhook submit payloads', () => {
    test('incoming includes username and icon', async () => {
        setCookie('MMCSRF=token123');
        mockFetch(200, {message: 'ok'});
        await submitIncomingWebhookRequest({
            channel_id: 'chan1',
            display_name: 'Alerts',
            description: 'ops',
            username: 'poster',
            icon: 'data:image/png;base64,abc',
        });
        expect(JSON.parse(String(calls[0].init?.body))).toMatchObject({
            channel_id: 'chan1',
            display_name: 'Alerts',
            description: 'ops',
            username: 'poster',
            icon: 'data:image/png;base64,abc',
        });
    });

    test('outgoing includes username and icon', async () => {
        setCookie('MMCSRF=token123');
        mockFetch(200, {message: 'ok'});
        await submitOutgoingWebhookRequest({
            channel_id: 'chan1',
            display_name: 'Relay',
            callback_url: 'https://example.com/hook',
            username: 'relay',
            icon: 'data:image/jpeg;base64,xyz',
        });
        expect(JSON.parse(String(calls[0].init?.body))).toMatchObject({
            username: 'relay',
            icon: 'data:image/jpeg;base64,xyz',
            callback_url: 'https://example.com/hook',
        });
    });
});

test.describe('fetchSidebarCategories', () => {
    test('returns the categories for the team', async () => {
        const list = [{id: 'cat1', display_name: 'Favorites', type: 'favorites'}];
        mockFetch(200, list);
        expect(await fetchSidebarCategories('team 1')).toEqual(list);
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/sidebar_categories?team_id=team%201`);
    });

    test('returns an empty list for a non-array body', async () => {
        mockFetch(200, {unexpected: true});
        expect(await fetchSidebarCategories('team1')).toEqual([]);
    });

    test('throws on a non-OK status', async () => {
        mockFetch(403, {});
        await expect(fetchSidebarCategories('team1')).rejects.toThrow('Failed to load sidebar categories (403)');
    });
});

test.describe('fetchBotForm', () => {
    test('maps the compliance statement', async () => {
        mockFetch(200, {
            compliance: {
                enabled: true,
                text: 'Be good.',
                sha256: 'abc',
                sections: [{id: 's1', title: 'One', text: 'Body', required: true, sha256: 'def'}],
            },
            hosting_envs: [{value: 'ci_cd', label: 'CI/CD pipeline'}, {value: 7}],
            questionnaire: {enabled: true, required: true},
        });
        expect(await fetchBotForm()).toEqual({
            compliance: {
                enabled: true,
                text: 'Be good.',
                sha256: 'abc',
                sections: [{id: 's1', title: 'One', text: 'Body', required: true, sha256: 'def'}],
            },
            hosting_envs: [{value: 'ci_cd', label: 'CI/CD pipeline'}],
            questionnaire: {enabled: true, required: true},
        });
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/bot_form`);
    });

    test('a statement that is off has no text', async () => {
        mockFetch(200, {compliance: {enabled: false}});
        expect(await fetchBotForm()).toEqual({
            compliance: {enabled: false, text: undefined, sha256: undefined, sections: undefined},
            hosting_envs: [],
            questionnaire: {enabled: false, required: false},
        });
    });

    test('returns null on a non-OK status or a network failure', async () => {
        mockFetch(500, {});
        expect(await fetchBotForm()).toBeNull();
        globalThis.fetch = (async () => {
            throw new Error('offline');
        }) as typeof fetch;
        expect(await fetchBotForm()).toBeNull();
    });
});

test.describe('fetchOwnedBots', () => {
    test('returns the owned bots', async () => {
        const list = [{bot_user_id: 'b1', username: 'helper', display_name: 'Helper', has_token: true}];
        mockFetch(200, list);
        expect(await fetchOwnedBots()).toEqual(list);
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/owned_bots`);
        expect(calls[0].init?.method).toBe('GET');
    });

    test('returns an empty list for a non-array body', async () => {
        mockFetch(200, {unexpected: true});
        expect(await fetchOwnedBots()).toEqual([]);
    });

    test('throws on a non-OK status', async () => {
        mockFetch(403, {});
        await expect(fetchOwnedBots()).rejects.toThrow('Failed to load your bots (403)');
    });
});

test.describe('fetchBotMembershipChannels', () => {
    test('returns the channels and encodes the bot id', async () => {
        const list = [{id: 'c1', name: 'ops', display_name: 'Ops', type: 'O'}];
        mockFetch(200, list);
        expect(await fetchBotMembershipChannels('bot 1')).toEqual(list);
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/bot_membership_channels?bot_user_id=bot%201`);
        expect(calls[0].init?.method).toBe('GET');
    });

    test('returns an empty list for a non-array body', async () => {
        mockFetch(200, {unexpected: true});
        expect(await fetchBotMembershipChannels('b1')).toEqual([]);
    });

    test('throws on a non-OK status', async () => {
        mockFetch(500, {});
        await expect(fetchBotMembershipChannels('b1')).rejects.toThrow("Failed to load the bot's channels (500)");
    });
});

test.describe('fetchManageableUserGroups', () => {
    test('returns the group list', async () => {
        const list = [{id: 'g1', name: 'security-reviewers', display_name: 'Security Reviewers'}];
        mockFetch(200, list);
        expect(await fetchManageableUserGroups()).toEqual(list);
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/manageable_user_groups`);
        expect(calls[0].init?.method).toBe('GET');
    });

    test('returns an empty list for a non-array body', async () => {
        mockFetch(200, {unexpected: true});
        expect(await fetchManageableUserGroups()).toEqual([]);
    });

    test('throws on a non-OK status', async () => {
        mockFetch(500, {});
        await expect(fetchManageableUserGroups()).rejects.toThrow('Failed to load user groups (500)');
    });
});

test.describe('user group manage payloads', () => {
    test('modify carries set_description so an empty description clears it', async () => {
        setCookie('MMCSRF=token123');
        mockFetch(200, {message: 'ok'});
        await submitUserGroupManageRequest({
            group_id: 'g1',
            action: 'modify',
            new_display_name: 'Renamed',
            new_description: '',
            set_description: true,
        });
        expect(JSON.parse(String(calls[0].init?.body))).toMatchObject({
            group_id: 'g1',
            action: 'modify',
            new_display_name: 'Renamed',
            new_description: '',
            set_description: true,
        });
    });
});

test.describe('fetchEnabledRequestTypes', () => {
    const failOpen = {
        channel: true,
        channelAdmin: true,
        team: true,
        teamAdmin: true,
        teamMember: true,
        teamGuest: false,
        bot: true,
        webhook: true,
        bugReport: true,
        botTransfer: true,
        webhookTransfer: true,
        userGroup: true,
        userGroupManage: true,
    };

    test('maps the config fields', async () => {
        mockFetch(200, {channel: true, channel_admin: false, team: true, team_admin: false, team_member: true, team_guest: true, bot: false, webhook: true, bug_report: true, bot_transfer: true, webhook_transfer: false, user_group: true, user_group_manage: false});
        expect(await fetchEnabledRequestTypes()).toEqual({
            channel: true,
            channelAdmin: false,
            team: true,
            teamAdmin: false,
            teamMember: true,
            teamGuest: true,
            bot: false,
            webhook: true,
            bugReport: true,
            botTransfer: true,
            webhookTransfer: false,
            userGroup: true,
            userGroupManage: false,
        });
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/config`);
        expect(calls[0].init?.method).toBe('GET');
    });

    test('treats missing fields as off', async () => {
        mockFetch(200, {});
        expect(Object.values(await fetchEnabledRequestTypes()).every((v) => v === false)).toBe(true);
    });

    test('falls back to the defaults on a non-OK status', async () => {
        mockFetch(500, {});
        expect(await fetchEnabledRequestTypes()).toEqual(failOpen);
    });

    test('falls back to the defaults when the request fails', async () => {
        globalThis.fetch = (async () => {
            throw new TypeError('Failed to fetch');
        }) as unknown as typeof globalThis.fetch;
        expect(await fetchEnabledRequestTypes()).toEqual(failOpen);
    });

    test('falls back to the defaults when the body is unreadable', async () => {
        mockFetch(200);
        expect(await fetchEnabledRequestTypes()).toEqual(failOpen);
    });
});

test.describe('fetchEnabledRequestTypesStrict', () => {
    test('maps the config fields like fetchEnabledRequestTypes', async () => {
        mockFetch(200, {channel: true, channel_admin: false, team: false});
        const types = await fetchEnabledRequestTypesStrict();
        expect(types.channel).toBe(true);
        expect(types.channelAdmin).toBe(false);
        expect(types.team).toBe(false);
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/config`);
        expect(calls[0].init?.method).toBe('GET');
    });

    test('throws on a non-OK status instead of failing open', async () => {
        mockFetch(500, {});
        await expect(fetchEnabledRequestTypesStrict()).rejects.toThrow('Failed to load request types (500)');
    });

    test('throws when the request fails', async () => {
        globalThis.fetch = (async () => {
            throw new TypeError('Failed to fetch');
        }) as unknown as typeof globalThis.fetch;
        await expect(fetchEnabledRequestTypesStrict()).rejects.toThrow('Failed to fetch');
    });

    test('throws when the body is unreadable', async () => {
        mockFetch(200);
        await expect(fetchEnabledRequestTypesStrict()).rejects.toThrow();
    });
});

test.describe('botQuestionnaireURL', () => {
    test('carries only the filled-in values', () => {
        expect(botQuestionnaireURL({username: ' svcbot ', purpose: 'Posts & reports', team_id: '', backup_owner: 'pat', token: true, incoming: false})).toBe(
            `/plugins/${manifest.id}/api/v1/bot_questionnaire.pdf?username=svcbot&purpose=Posts+%26+reports&backup_owner=pat&token=true`,
        );
        expect(botQuestionnaireURL({})).toBe(`/plugins/${manifest.id}/api/v1/bot_questionnaire.pdf`);
    });
});

test.describe('uploadBotQuestionnaire', () => {
    test('posts the PDF as is and maps the staged questionnaire', async () => {
        mockFetch(200, {id: 'q1', answered: 32, total: 32});
        const file = new Blob(['%PDF-1.7'], {type: 'application/pdf'});
        expect(await uploadBotQuestionnaire(file)).toEqual({id: 'q1', answered: 32, total: 32, error: undefined, missing: undefined});
        expect(calls[0].url).toBe(`/plugins/${manifest.id}/api/v1/bot_questionnaire`);
        expect(calls[0].init?.method).toBe('POST');
        expect(calls[0].init?.body).toBe(file);
        expect((calls[0].init?.headers as Record<string, string>)['Content-Type']).toBe('application/pdf');
    });

    test('passes on what is missing', async () => {
        mockFetch(200, {error: 'Answer these and attach the questionnaire again: 1.3.', missing: ['1.3', 7]});
        expect(await uploadBotQuestionnaire(new Blob([]))).toMatchObject({error: 'Answer these and attach the questionnaire again: 1.3.', missing: ['1.3']});
    });

    test('names the size limit on 413 and survives a network failure', async () => {
        mockFetch(413, {});
        expect(await uploadBotQuestionnaire(new Blob([]))).toEqual({error: 'The questionnaire must be 2 MB or smaller.'});
        globalThis.fetch = (async () => {
            throw new Error('offline');
        }) as typeof fetch;
        expect((await uploadBotQuestionnaire(new Blob([]))).error).toContain('Could not reach the server');
    });
});
