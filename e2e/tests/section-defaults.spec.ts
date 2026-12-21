// Mattermost 11.3 does not apply settings_schema.sections defaults (MM-68276).
// This hub starts from a minimal config (no allow* / perteam seeds) and checks
// that request types and per-team channels come up enabled after plugin enable.
import {expect, test} from '../helpers/fixtures';
import {ADMIN, PLUGIN_ID, TEAM} from '../helpers/requesthub';

test.use({
    hubOptions: {
        name: 'section-defaults',
        pluginConfig: {
            approvalteam: TEAM,
            botcomplianceenabled: false,
            botquestionnairerequired: false,
            botquestionnairecardfields: 'data',
            channelnameprefixes: 'proj-|Project channels|32',
        },
    },
});

test.describe('section schema defaults on minimal config', () => {
    test('request types and per-team channels are enabled after enable', async ({hub}) => {
        const admin = await hub.client(ADMIN);
        const cfg = (await admin.getConfig()).PluginSettings.Plugins[PLUGIN_ID] as Record<string, unknown>;

        expect(cfg.allowchannelrequests).toBe(true);
        expect(cfg.allowchanneladminrequests).toBe(true);
        expect(cfg.allowteamrequests).toBe(true);
        expect(cfg.allowteamadminrequests).toBe(true);
        expect(cfg.allowteammemberrequests).toBe(true);
        expect(cfg.allowbottokenrequests).toBe(true);
        expect(cfg.allowwebhookrequests).toBe(true);
        expect(cfg.allowbugreportrequests).toBe(true);
        expect(cfg.allowbottransferrequests).toBe(true);
        expect(cfg.allowwebhooktransferrequests).toBe(true);
        expect(cfg.perteamapprovalchannels).toBe(true);
        expect(cfg.twostepapprovermode).toBe('usergroup');
        expect(cfg.maxpendingrequestsperuser).toBe('10');
        expect(cfg.auditchanneldetail).toBe('all');
    });
});
