import manifest from 'manifest';

export type ChannelRequestPayload = {
    team_id: string;
    display_name: string;
    name: string;

    // prefix is the selected domain prefix (e.g., "team-") when the
    // admin has configured a prefix list.
    prefix?: string;
    purpose: string;
    channel_type: string;
    members: string[];

    // admin_members are usernames the requester is proposing to have
    // Channel Admin role on the newly-created channel. Server promotes
    // them via UpdateChannelMemberRoles at creation time.
    admin_members: string[];

    // category is the optional sidebar category name to place the channel in
    // on approval. Matched case-insensitively; created per user if missing.
    category?: string;
};

export type SidebarCategory = {
    id: string;
    display_name: string;
    type: string;
};

export type ChannelRequestResult = {
    message?: string;
    error?: string;
};

// AdminRequestPayload is sent by the "Request Channel Admin" modal. nominees
// are usernames the requester wants promoted to Channel Admin on channel_id.
export type AdminRequestPayload = {
    channel_id: string;
    nominees: string[];
};

export type ChannelPrefix = {
    prefix: string;
    description: string;
    suffix_regex: string;

    // Set when the prefix always creates public ("O") or private ("P")
    // channels.
    channel_type?: string;

    // Used as the purpose when the requester leaves it blank.
    default_purpose?: string;
};

// fetchPrefixes returns the admin-configured domain prefix list. An empty
// array means the admin hasn't configured any prefixes ("not configured").
// A load FAILURE (network error / non-OK status) THROWS so callers can
// distinguish a transient outage from a genuinely empty config — otherwise
// a 500 would masquerade as "not configured" and block valid requests.
export async function fetchPrefixes(): Promise<ChannelPrefix[]> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/prefixes`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error(`Failed to load prefixes (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body) ? body : [];
}

// fetchSidebarCategories returns the caller's sidebar categories for the given
// team. Used by the channel-request modal to populate the optional category
// placement dropdown. Throws on network or server error.
export async function fetchSidebarCategories(teamId: string): Promise<SidebarCategory[]> {
    const response = await fetch(
        `/plugins/${manifest.id}/api/v1/sidebar_categories?team_id=${encodeURIComponent(teamId)}`,
        {method: 'GET', credentials: 'same-origin', headers: {'X-Requested-With': 'XMLHttpRequest'}},
    );
    if (!response.ok) {
        throw new Error(`Failed to load sidebar categories (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body) ? body : [];
}

// EnabledRequestTypes mirrors /api/v1/config — which request kinds the admin
// has enabled. Used to hide hub tiles and other entry points.
export type EnabledRequestTypes = {
    channel: boolean;
    channelAdmin: boolean;
    team: boolean;
    teamAdmin: boolean;
    teamMember: boolean;
    teamGuest: boolean;
    bot: boolean;
    webhook: boolean;
    bugReport: boolean;
    botTransfer: boolean;
    webhookTransfer: boolean;
    userGroup: boolean;
    userGroupManage: boolean;
};

// fetchEnabledRequestTypesStrict reads /api/v1/config without a fallback: a
// load FAILURE (network error, non-OK status or an unreadable body) THROWS.
// For callers that must not act on a guess, such as the sidebar override,
// which replaces a native action only while channel requests are known to
// be on.
export async function fetchEnabledRequestTypesStrict(): Promise<EnabledRequestTypes> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/config`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error(`Failed to load request types (${response.status})`);
    }
    const body = await response.json();
    return {
        channel: Boolean(body?.channel),
        channelAdmin: Boolean(body?.channel_admin),
        team: Boolean(body?.team),
        teamAdmin: Boolean(body?.team_admin),
        teamMember: Boolean(body?.team_member),
        teamGuest: Boolean(body?.team_guest),
        bot: Boolean(body?.bot),
        webhook: Boolean(body?.webhook),
        bugReport: Boolean(body?.bug_report),
        botTransfer: Boolean(body?.bot_transfer),
        webhookTransfer: Boolean(body?.webhook_transfer),
        userGroup: Boolean(body?.user_group),
        userGroupManage: Boolean(body?.user_group_manage),
    };
}

// fetchEnabledRequestTypes fails open (channel + channelAdmin on) so a
// transient config-load failure never hides a working feature. The server
// re-checks toggles authoritatively on every submission.
export async function fetchEnabledRequestTypes(): Promise<EnabledRequestTypes> {
    const failOpen: EnabledRequestTypes = {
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
    try {
        return await fetchEnabledRequestTypesStrict();
    } catch {
        return failOpen;
    }
}

// TransferableAsset is one RH-managed bot or webhook the caller may transfer
// or retire, as returned by /api/v1/transferable_assets. Read access alone is
// not enough; the server runs the nominate ACL before listing an asset.
export type TransferableAsset = {
    asset_type: 'bot' | 'webhook';
    asset_id: string;
    webhook_type?: string;
    display_name: string;
    owner_id: string;
    owner_active: boolean;
    orphaned: boolean;

    // When set (orphaned incoming), only these actions are offered.
    allowed_actions?: string[];
};

export type TransferableAssets = {
    bots: TransferableAsset[];
    webhooks: TransferableAsset[];
};

// fetchTransferableAssets lists the bots and webhooks the caller may act on.
// Throws on network or server error so the modal can surface a retry.
export async function fetchTransferableAssets(): Promise<TransferableAssets> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/transferable_assets`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error(`Failed to load transferable assets (${response.status})`);
    }
    const body = await response.json();
    return {
        bots: Array.isArray(body?.bots) ? body.bots : [],
        webhooks: Array.isArray(body?.webhooks) ? body.webhooks : [],
    };
}

export type BotTransferPayload = {
    bot_user_id: string;
    action: 'transfer' | 'retire';

    // Supply either an explicit user ID or an @username; the server resolves
    // a username when no ID is given.
    new_owner_user_id?: string;
    new_owner_username?: string;
    reason?: string;
    note?: string;
    rotate_token?: boolean;
};

export type WebhookTransferPayload = {
    hook_id: string;
    action: 'reassign' | 'retire_recreate' | 'retire_only';
    new_owner_user_id?: string;
    new_owner_username?: string;
    reason?: string;
    note?: string;
};

export async function submitBotTransferRequest(payload: BotTransferPayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_bot_transfer_request', payload);
}

export async function submitWebhookTransferRequest(payload: WebhookTransferPayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_webhook_transfer_request', payload);
}

export type UserGroupRequestPayload = {
    display_name: string;
    name: string; // mention handle
    description?: string;
    members?: string[]; // usernames
    reason?: string;
};

export type UserGroupManagePayload = {
    group_id: string;
    action: 'add' | 'remove';
    nominees?: string[]; // usernames
    reason?: string;
};

// ManageableUserGroup is a custom group the caller can request changes to, as
// returned by /api/v1/manageable_user_groups.
export type ManageableUserGroup = {
    id: string;
    name: string;
    display_name: string;
};

export async function submitUserGroupRequest(payload: UserGroupRequestPayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_user_group_request', payload);
}

export async function submitUserGroupManageRequest(payload: UserGroupManagePayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_user_group_manage_request', payload);
}

export async function fetchManageableUserGroups(): Promise<ManageableUserGroup[]> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/manageable_user_groups`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error(`Failed to load user groups (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body) ? body : [];
}

// getCSRFToken reads the CSRF token Mattermost sets as a cookie, required for authenticated
// state-changing requests to plugin endpoints.
export function getCSRFToken(): string {
    const match = (typeof document === 'undefined' ? '' : document.cookie).match(/(?:^|;\s*)MMCSRF=([^;]+)/);
    return match ? match[1] : '';
}

export async function submitChannelRequest(payload: ChannelRequestPayload): Promise<ChannelRequestResult> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/create`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            'Content-Type': 'application/json',
            'X-CSRF-Token': getCSRFToken(),
            'X-Requested-With': 'XMLHttpRequest',
        },
        body: JSON.stringify(payload),
    });

    let body: ChannelRequestResult = {};
    try {
        body = await response.json();
    } catch {
        // Body may be empty or non-JSON on unexpected errors; fall through to status handling.
    }

    if (!response.ok && !body.error) {
        return {error: `Request failed (${response.status}). Please try again.`};
    }

    return body;
}

export type TeamCreationPayload = {
    display_name: string;
    name?: string; // optional URL slug — server generates from display_name if blank
    type: string; // 'O' (open) or 'I' (invite-only)
    description?: string;
    request_team_admin?: boolean;
};

export type TeamAdminRequestPayload = {
    team_id: string;
};

export async function submitTeamCreationRequest(payload: TeamCreationPayload): Promise<ChannelRequestResult> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/submit_team_creation`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            'Content-Type': 'application/json',
            'X-CSRF-Token': getCSRFToken(),
            'X-Requested-With': 'XMLHttpRequest',
        },
        body: JSON.stringify(payload),
    });

    let body: ChannelRequestResult = {};
    try {
        body = await response.json();
    } catch {
        // fall through
    }

    if (!response.ok && !body.error) {
        return {error: `Request failed (${response.status}). Please try again.`};
    }
    return body;
}

export async function submitTeamAdminRequest(payload: TeamAdminRequestPayload): Promise<ChannelRequestResult> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/submit_team_admin_request`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            'Content-Type': 'application/json',
            'X-CSRF-Token': getCSRFToken(),
            'X-Requested-With': 'XMLHttpRequest',
        },
        body: JSON.stringify(payload),
    });

    let body: ChannelRequestResult = {};
    try {
        body = await response.json();
    } catch {
        // fall through
    }

    if (!response.ok && !body.error) {
        return {error: `Request failed (${response.status}). Please try again.`};
    }
    return body;
}

export type TeamMemberRequestPayload = {
    team_id: string;
    nominees: string[];
    reason?: string;
};

export type TeamGuestRequestPayload = {
    team_id: string;
    email?: string;
    channel_ids: string[];
    reason?: string;
};

async function postJSON(path: string, payload: unknown): Promise<ChannelRequestResult> {
    const response = await fetch(`/plugins/${manifest.id}${path}`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            'Content-Type': 'application/json',
            'X-CSRF-Token': getCSRFToken(),
            'X-Requested-With': 'XMLHttpRequest',
        },
        body: JSON.stringify(payload),
    });
    let body: ChannelRequestResult = {};
    try {
        body = await response.json();
    } catch {
        // fall through
    }
    if (!response.ok && !body.error) {
        return {error: `Request failed (${response.status}). Please try again.`};
    }
    return body;
}

export async function submitTeamMemberRequest(payload: TeamMemberRequestPayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_team_member_request', payload);
}

export async function submitTeamGuestRequest(payload: TeamGuestRequestPayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_team_guest_request', payload);
}

export type BotRequestPayload = {
    username: string;
    display_name: string;
    purpose: string;

    // backup_owner is a username: someone other than the owner who can
    // look after the bot.
    backup_owner: string;
    home_team_id: string;
    home_channel_id: string;
    join_team_ids?: string[];
    join_channel_ids?: string[];

    /** Optional PNG/JPEG as a data URL or bare base64 payload. */
    profile_image?: string;
    request_token?: boolean;

    /** Preferred multi-hook list (soft-capped server-side at 5). */
    webhooks?: BotWebhookSpec[];

    /** Legacy single-hook fields; still accepted when webhooks is empty. */
    incoming_webhook_channel_id?: string;
    incoming_webhook_display_name?: string;
    outgoing_webhook_channel_id?: string;
    outgoing_webhook_display_name?: string;
    outgoing_webhook_callback_url?: string;
    compliance_accepted?: boolean;
    compliance_text_hash?: string;
    compliance_section_hashes?: Record<string, string>;
    questionnaire_id?: string;
};

export type BotWebhookSpec = {
    type: 'incoming' | 'outgoing';
    channel_id: string;
    display_name?: string;
    description?: string;
    username?: string;
    callback_url?: string;
};

export type BotHomeTeam = {
    id: string;
    name: string;
    display_name: string;
};

export type BotHomeChannel = {
    id: string;
    name: string;
    display_name: string;
    type: string;
    team_id?: string;
};

export type BotComplianceSection = {
    id: string;
    title: string;
    text: string;
    required: boolean;
    sha256: string;
};

export type BotForm = {
    compliance: {
        enabled: boolean;
        text?: string;
        sha256?: string;
        sections?: BotComplianceSection[];
    };
    hosting_envs?: Array<{value: string; label: string}>;
    questionnaire: {
        enabled: boolean;
        required: boolean;
    };
};

// fetchBotHomeTeams lists teams the current user belongs to for the bot home picker.
export async function fetchBotHomeTeams(): Promise<BotHomeTeam[]> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/teams`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error(`Failed to load teams (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body) ? body : [];
}

// fetchBotHomeChannels lists public/private channels in a team for the bot home picker.
export async function fetchBotHomeChannels(teamId: string): Promise<BotHomeChannel[]> {
    const response = await fetch(
        `/plugins/${manifest.id}/api/v1/channels?team_id=${encodeURIComponent(teamId)}`,
        {method: 'GET', credentials: 'same-origin', headers: {'X-Requested-With': 'XMLHttpRequest'}},
    );
    if (!response.ok) {
        throw new Error(`Failed to load channels (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body) ? body : [];
}

// OwnedBot is one RH-managed bot the current user owns (owner only, never
// backup owner), as returned by /api/v1/owned_bots for the "Update a bot I
// own" mode. Only bots in the RH index are listed.
export type OwnedBot = {
    bot_user_id: string;
    username: string;
    display_name: string;
    has_token: boolean;

    // Current home, when the server knows it — prefills the "change home" picker.
    home_team_id?: string;
    home_channel_id?: string;
};

// fetchOwnedBots lists the bots the caller may manage. Throws on network or
// server error so the modal can surface a retry.
export async function fetchOwnedBots(): Promise<OwnedBot[]> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/owned_bots`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error(`Failed to load your bots (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body) ? body : [];
}

// fetchBotMembershipChannels lists the channels a bot is currently a member of
// (live membership) for the manage webhook and remove-membership pickers. A
// hook's channel must be one the bot is in. Throws on error.
export async function fetchBotMembershipChannels(botUserId: string): Promise<BotHomeChannel[]> {
    const response = await fetch(
        `/plugins/${manifest.id}/api/v1/bot_membership_channels?bot_user_id=${encodeURIComponent(botUserId)}`,
        {method: 'GET', credentials: 'same-origin', headers: {'X-Requested-With': 'XMLHttpRequest'}},
    );
    if (!response.ok) {
        throw new Error(`Failed to load the bot's channels (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body) ? body : [];
}

// fetchBotForm returns the Terms and Conditions settings, or null when they
// can't be loaded. The form must not be submitted without the statement the
// server requires when compliance is on.
export async function fetchBotForm(): Promise<BotForm | null> {
    try {
        const response = await fetch(`/plugins/${manifest.id}/api/v1/bot_form`, {
            method: 'GET',
            credentials: 'same-origin',
            headers: {'X-Requested-With': 'XMLHttpRequest'},
        });
        if (!response.ok) {
            return null;
        }
        const body = await response.json();
        const sectionsRaw = Array.isArray(body?.compliance?.sections) ? body.compliance.sections : [];
        const sections: BotComplianceSection[] = [];
        for (const s of sectionsRaw) {
            if (!s || typeof s !== 'object') {
                continue;
            }
            const row = s as Record<string, unknown>;
            if (typeof row.id !== 'string' || typeof row.title !== 'string' || typeof row.text !== 'string' || typeof row.sha256 !== 'string') {
                continue;
            }
            sections.push({
                id: row.id,
                title: row.title,
                text: row.text,
                required: row.required !== false,
                sha256: row.sha256,
            });
        }
        return {
            compliance: {
                enabled: Boolean(body?.compliance?.enabled),
                text: typeof body?.compliance?.text === 'string' ? body.compliance.text : undefined,
                sha256: typeof body?.compliance?.sha256 === 'string' ? body.compliance.sha256 : undefined,
                sections: sections.length > 0 ? sections : undefined,
            },
            hosting_envs: Array.isArray(body?.hosting_envs) ? body.hosting_envs.filter((e: unknown): e is {value: string; label: string} => (
                typeof (e as {value?: unknown})?.value === 'string' && typeof (e as {label?: unknown})?.label === 'string'
            )) : [],
            questionnaire: {
                enabled: Boolean(body?.questionnaire?.enabled),
                required: Boolean(body?.questionnaire?.required),
            },
        };
    } catch {
        return null;
    }
}

// botQuestionnaireURL downloads the bot questionnaire, prefilled
// by the server from what the bot form holds so far.
export function botQuestionnaireURL(values: {
    username?: string;
    display_name?: string;
    purpose?: string;
    team_id?: string;
    channel_id?: string;
    backup_owner?: string;
    token?: boolean;
    incoming?: boolean;
    outgoing?: boolean;
}): string {
    const params = new URLSearchParams();
    for (const [key, value] of Object.entries(values)) {
        if (value === true) {
            params.set(key, 'true');
        } else if (typeof value === 'string' && value.trim()) {
            params.set(key, value.trim());
        }
    }
    const query = params.toString();
    return `/plugins/${manifest.id}/api/v1/bot_questionnaire.pdf${query ? `?${query}` : ''}`;
}

// BotRenewal is a bot whose questionnaire the caller must renew, because
// the template changed or it has none on file.
export type BotRenewal = {
    bot_user_id: string;
    username: string;
    display_name: string;
    reason: string;

    // Unix millis the bot is deactivated at if not renewed; absent for never.
    deadline?: number;
    deactivated?: boolean;
    pending?: boolean;
};

// fetchBotRenewals lists the bots the caller can renew. Throws on network
// or server error so the modal can offer a retry.
export async function fetchBotRenewals(): Promise<BotRenewal[]> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/bot_renewals`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error(`Failed to load bots to renew (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body?.bots) ? body.bots : [];
}

// botRenewalQuestionnaireURL downloads the current questionnaire, prefilled
// by the server with what it knows about the bot.
export function botRenewalQuestionnaireURL(botUserId: string): string {
    return `/plugins/${manifest.id}/api/v1/bot_questionnaire.pdf?renew_bot_id=${encodeURIComponent(botUserId)}`;
}

export async function submitBotRenewal(payload: {bot_user_id: string; questionnaire_id: string}): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_bot_renewal', payload);
}

export type QuestionnaireUploadResult = {
    id?: string;
    answered?: number;
    total?: number;
    error?: string;
    missing?: string[];
};

// uploadBotQuestionnaire sends a completed questionnaire PDF. The server
// reads it now, so problems show before submit; the returned id goes with
// the bot request.
export async function uploadBotQuestionnaire(file: Blob): Promise<QuestionnaireUploadResult> {
    try {
        const response = await fetch(`/plugins/${manifest.id}/api/v1/bot_questionnaire`, {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
                'Content-Type': 'application/pdf',
                'X-CSRF-Token': getCSRFToken(),
                'X-Requested-With': 'XMLHttpRequest',
            },
            body: file,
        });
        if (!response.ok) {
            return {error: response.status === 413 ? 'The questionnaire must be 2 MB or smaller.' : `Upload failed (${response.status})`};
        }
        const body = await response.json();
        return {
            id: typeof body?.id === 'string' ? body.id : undefined,
            answered: typeof body?.answered === 'number' ? body.answered : undefined,
            total: typeof body?.total === 'number' ? body.total : undefined,
            error: typeof body?.error === 'string' ? body.error : undefined,
            missing: Array.isArray(body?.missing) ? body.missing.filter((m: unknown): m is string => typeof m === 'string') : undefined,
        };
    } catch {
        return {error: 'Could not reach the server. Check your connection and try again.'};
    }
}

export type IncomingWebhookPayload = {
    channel_id: string;
    display_name: string;
    description?: string;
    username?: string;
    icon?: string;
};

export type OutgoingWebhookPayload = {
    channel_id: string;
    display_name: string;
    description?: string;
    callback_url: string;
    username?: string;
    icon?: string;
};

export async function submitBotRequest(payload: BotRequestPayload): Promise<ChannelRequestResult> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/submit_bot_request`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            'Content-Type': 'application/json',
            'X-CSRF-Token': getCSRFToken(),
            'X-Requested-With': 'XMLHttpRequest',
        },
        body: JSON.stringify(payload),
    });
    let body: ChannelRequestResult = {};
    try {
        body = await response.json();
    } catch {
        // fall through
    }
    if (!response.ok && !body.error) {
        return {error: `Request failed (${response.status}). Please try again.`};
    }
    return body;
}

// BotManagePayload is sent by "Update a bot I own". Every action is optional;
// the server requires at least one and re-checks owner-only authorization
// against the RH bot index before anything two-step runs.
export type BotManagePayload = {
    bot_user_id: string;
    issue_token?: boolean;
    webhooks?: BotWebhookSpec[];
    join_team_ids?: string[];
    join_channel_ids?: string[];
    remove_channel_ids?: string[];
    home_team_id?: string;
    home_channel_id?: string;
    disable_bot?: boolean;
};

export async function submitBotManageRequest(payload: BotManagePayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_bot_manage_request', payload);
}

export async function submitIncomingWebhookRequest(payload: IncomingWebhookPayload): Promise<ChannelRequestResult> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/submit_incoming_webhook_request`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            'Content-Type': 'application/json',
            'X-CSRF-Token': getCSRFToken(),
            'X-Requested-With': 'XMLHttpRequest',
        },
        body: JSON.stringify(payload),
    });
    let body: ChannelRequestResult = {};
    try {
        body = await response.json();
    } catch {
        // fall through
    }
    if (!response.ok && !body.error) {
        return {error: `Request failed (${response.status}). Please try again.`};
    }
    return body;
}

export async function submitOutgoingWebhookRequest(payload: OutgoingWebhookPayload): Promise<ChannelRequestResult> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/submit_outgoing_webhook_request`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            'Content-Type': 'application/json',
            'X-CSRF-Token': getCSRFToken(),
            'X-Requested-With': 'XMLHttpRequest',
        },
        body: JSON.stringify(payload),
    });
    let body: ChannelRequestResult = {};
    try {
        body = await response.json();
    } catch {
        // fall through
    }
    if (!response.ok && !body.error) {
        return {error: `Request failed (${response.status}). Please try again.`};
    }
    return body;
}

export async function submitAdminRequest(payload: AdminRequestPayload): Promise<ChannelRequestResult> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/request_admin`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            'Content-Type': 'application/json',
            'X-CSRF-Token': getCSRFToken(),
            'X-Requested-With': 'XMLHttpRequest',
        },
        body: JSON.stringify(payload),
    });

    let body: ChannelRequestResult = {};
    try {
        body = await response.json();
    } catch {
        // Body may be empty or non-JSON on unexpected errors; fall through to status handling.
    }

    if (!response.ok && !body.error) {
        return {error: `Request failed (${response.status}). Please try again.`};
    }

    return body;
}

// AuditAccess says what the user may do with the audit history: System
// Admins view it, and download it while direct export is on; security
// approvers (and System Admins while direct export is off) ask for a copy.
export type AuditAccess = {
    can_view: boolean;
    can_request: boolean;
    direct_export: boolean;
};

// fetchAuditAccess fails closed: on any error neither entry point shows.
export async function fetchAuditAccess(): Promise<AuditAccess> {
    try {
        const response = await fetch(`/plugins/${manifest.id}/api/v1/audit/access`, {
            method: 'GET',
            credentials: 'same-origin',
            headers: {'X-Requested-With': 'XMLHttpRequest'},
        });
        if (!response.ok) {
            return {can_view: false, can_request: false, direct_export: false};
        }
        const body = await response.json();
        return {can_view: Boolean(body?.can_view), can_request: Boolean(body?.can_request), direct_export: Boolean(body?.direct_export)};
    } catch {
        return {can_view: false, can_request: false, direct_export: false};
    }
}

export type AuditRequestSummary = {
    request_id: string;
    kind: string;
    kind_label: string;
    title: string;
    status: string;
    requester_id: string;
    requester_username?: string;
    created_at: number;
    updated_at: number;
    event_count: number;
    last_event: string;
    exercise?: boolean;
};

export type AuditEvent = {
    at: number;
    event: string;
    actor_id?: string;
    actor_name?: string;
    outcome: string;
    note?: string;
    detail?: Record<string, unknown>;
};

export type AuditHistory = {
    request_id: string;
    kind: string;
    requester_id?: string;
    created_at: number;
    updated_at: number;
    status: string;
    exercise?: boolean;
    request?: Record<string, unknown>;
    events: AuditEvent[];
};

export type AuditListQuery = {
    q?: string;
    kind?: string;
    status?: string;
    page?: number;
    perPage?: number;
};

function auditQuery(params: Record<string, string | number | undefined>): string {
    const search = new URLSearchParams();
    for (const [key, value] of Object.entries(params)) {
        if (value !== undefined && value !== '') {
            search.set(key, String(value));
        }
    }
    const text = search.toString();
    return text ? `?${text}` : '';
}

async function getAuditJSON<T>(path: string): Promise<T> {
    const response = await fetch(`/plugins/${manifest.id}${path}`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error((await response.text()).trim() || `Request failed (${response.status})`);
    }
    return response.json() as Promise<T>;
}

// fetchAuditRequests returns a page of the audit history list, newest
// activity first. System Admins only; throws on any failure.
export function fetchAuditRequests(query: AuditListQuery): Promise<{total: number; requests: AuditRequestSummary[]}> {
    return getAuditJSON(`/api/v1/audit/requests${auditQuery({q: query.q, kind: query.kind, status: query.status, page: query.page, per_page: query.perPage})}`);
}

// fetchAuditHistory returns one request's whole history. System Admins only.
export function fetchAuditHistory(requestId: string): Promise<{summary: AuditRequestSummary; requester_username: string; history: AuditHistory}> {
    return getAuditJSON(`/api/v1/audit/request${auditQuery({id: requestId})}`);
}

export type AuditExportFormat = 'csv' | 'json' | 'pdf';

// auditExportURL is the download link for an export: the request
// histories by default, narrowed to one request or one kind when given, or
// another type such as bot_inventory. It works only while direct export is
// on.
export type InventoryLayout = 'column' | 'row';

export function auditExportURL(format: AuditExportFormat, filter: {
    type?: string;
    request?: string;
    kind?: string;
    layout?: InventoryLayout;
    verbose?: boolean;
    bot?: string;
    since?: number;
    until?: number;
} = {}): string {
    return `/plugins/${manifest.id}/api/v1/audit/export${auditQuery({
        type: filter.type,
        format,
        request: filter.request,
        kind: filter.kind,
        layout: filter.layout,
        verbose: filter.verbose ? '1' : undefined,
        bot: filter.bot,
        since: filter.since,
        until: filter.until,
    })}`;
}

export type BotForensicDriftSummary = {
    ok: number;
    undeclared: number;
    missing_approved: number;
    posts_in_undeclared: number;
    needs_review: boolean;
    review_reasons?: string[];
    headline: string;
};

export type BotForensicLiveChannel = {
    team_name?: string;
    channel_name?: string;
    channel_id: string;
    channel_type?: string;
    joined_at?: number;
};

export type BotForensicDriftRow = {
    channel_name?: string;
    team_name?: string;
    channel_id: string;
    in_approved: boolean;
    in_live: boolean;
    approved_role?: string;
    status: string;
    likely_cause?: string;
    join_at?: number;
    minutes_after_approval?: number;
    posts_in_window: number;
    evidence_note?: string;
};

export type BotForensicPost = {
    id: string;
    channel_id: string;
    create_at: number;
    type?: string;
    message: string;
    file_ids?: string[];
};

export type BotForensic = {
    bot_id: string;
    since: number;
    until: number;
    bot_status: string;
    rh_managed: boolean;
    post_count: number;
    truncated?: boolean;
    truncated_reason?: string;
    bot?: {username?: string};
    membership_live?: BotForensicLiveChannel[];
    membership_drift?: BotForensicDriftRow[];
    drift_summary?: BotForensicDriftSummary;
    posts?: BotForensicPost[];
    limitations?: string[];
};

// fetchBotForensic loads live bot activity for the Audit history detail
// pane. System Admin + Allow direct audit export only; server records
// requesthub_audit_bot_forensic_viewed (counts, not post bodies).
export function fetchBotForensic(botId: string, since: number, until: number): Promise<BotForensic> {
    return getAuditJSON(`/api/v1/audit/bot_forensic${auditQuery({bot: botId, since, until})}`);
}

export type AuditExportRequestPayload = {
    type: string;
    format: AuditExportFormat;
    kind?: string;
    env?: string;

    // bot is a bot's username, for bot_forensic.
    bot?: string;
    requester?: string;

    // verbose adds recommended-extra Security columns on bot_inventory.
    verbose?: boolean;

    // layout: column = one bot per column (default); row = one bot per row.
    layout?: InventoryLayout;
    since?: number;
    until?: number;
    reason: string;
};

export async function submitAuditExportRequest(payload: AuditExportRequestPayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_audit_export_request', payload);
}

export type BugReportPayload = {
    category: string;
    about_kind: string;
    about_options?: string;
    related_request_id?: string;
    description: string;
};

export async function submitBugReportRequest(payload: BugReportPayload): Promise<ChannelRequestResult> {
    return postJSON('/api/v1/submit_bug_report_request', payload);
}

export type MyRequestSummary = {
    id: string;
    kind: string;
    summary: string;
};

export async function fetchMyRequests(): Promise<MyRequestSummary[]> {
    const response = await fetch(`/plugins/${manifest.id}/api/v1/my_requests`, {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    });
    if (!response.ok) {
        throw new Error(`Failed to load your requests (${response.status})`);
    }
    const body = await response.json();
    return Array.isArray(body) ? body : [];
}
