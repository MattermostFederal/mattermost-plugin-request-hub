import manifest from 'manifest';
import type {Action} from 'redux';

export const OPEN_REQUEST_MODAL = `${manifest.id}_open_request_modal`;
export const CLOSE_REQUEST_MODAL = `${manifest.id}_close_request_modal`;
export const OPEN_ADMIN_MODAL = `${manifest.id}_open_admin_modal`;
export const CLOSE_ADMIN_MODAL = `${manifest.id}_close_admin_modal`;
export const OPEN_TEAM_CREATION_MODAL = `${manifest.id}_open_team_creation_modal`;
export const CLOSE_TEAM_CREATION_MODAL = `${manifest.id}_close_team_creation_modal`;
export const OPEN_TEAM_ADMIN_REQUEST_MODAL = `${manifest.id}_open_team_admin_request_modal`;
export const CLOSE_TEAM_ADMIN_REQUEST_MODAL = `${manifest.id}_close_team_admin_request_modal`;
export const OPEN_TEAM_MEMBER_REQUEST_MODAL = `${manifest.id}_open_team_member_request_modal`;
export const CLOSE_TEAM_MEMBER_REQUEST_MODAL = `${manifest.id}_close_team_member_request_modal`;
export const OPEN_TEAM_GUEST_REQUEST_MODAL = `${manifest.id}_open_team_guest_request_modal`;
export const CLOSE_TEAM_GUEST_REQUEST_MODAL = `${manifest.id}_close_team_guest_request_modal`;
export const OPEN_BOT_REQUEST_MODAL = `${manifest.id}_open_bot_request_modal`;
export const CLOSE_BOT_REQUEST_MODAL = `${manifest.id}_close_bot_request_modal`;
export const OPEN_INCOMING_WEBHOOK_MODAL = `${manifest.id}_open_incoming_webhook_modal`;
export const CLOSE_INCOMING_WEBHOOK_MODAL = `${manifest.id}_close_incoming_webhook_modal`;
export const OPEN_OUTGOING_WEBHOOK_MODAL = `${manifest.id}_open_outgoing_webhook_modal`;
export const CLOSE_OUTGOING_WEBHOOK_MODAL = `${manifest.id}_close_outgoing_webhook_modal`;
export const OPEN_HUB_MODAL = `${manifest.id}_open_hub_modal`;
export const CLOSE_HUB_MODAL = `${manifest.id}_close_hub_modal`;
export const OPEN_AUDIT_HISTORY_MODAL = `${manifest.id}_open_audit_history_modal`;
export const CLOSE_AUDIT_HISTORY_MODAL = `${manifest.id}_close_audit_history_modal`;
export const OPEN_AUDIT_EXPORT_REQUEST_MODAL = `${manifest.id}_open_audit_export_request_modal`;
export const CLOSE_AUDIT_EXPORT_REQUEST_MODAL = `${manifest.id}_close_audit_export_request_modal`;
export const OPEN_BUG_REPORT_MODAL = `${manifest.id}_open_bug_report_modal`;
export const CLOSE_BUG_REPORT_MODAL = `${manifest.id}_close_bug_report_modal`;
export const OPEN_BOT_TRANSFER_MODAL = `${manifest.id}_open_bot_transfer_modal`;
export const CLOSE_BOT_TRANSFER_MODAL = `${manifest.id}_close_bot_transfer_modal`;
export const OPEN_WEBHOOK_TRANSFER_MODAL = `${manifest.id}_open_webhook_transfer_modal`;
export const CLOSE_WEBHOOK_TRANSFER_MODAL = `${manifest.id}_close_webhook_transfer_modal`;
export const OPEN_BOT_RENEWAL_MODAL = `${manifest.id}_open_bot_renewal_modal`;
export const CLOSE_BOT_RENEWAL_MODAL = `${manifest.id}_close_bot_renewal_modal`;
export const OPEN_USER_GROUP_REQUEST_MODAL = `${manifest.id}_open_user_group_request_modal`;
export const CLOSE_USER_GROUP_REQUEST_MODAL = `${manifest.id}_close_user_group_request_modal`;
export const OPEN_USER_GROUP_MANAGE_REQUEST_MODAL = `${manifest.id}_open_user_group_manage_request_modal`;
export const CLOSE_USER_GROUP_MANAGE_REQUEST_MODAL = `${manifest.id}_close_user_group_manage_request_modal`;

export const openRequestModal = (): Action => ({type: OPEN_REQUEST_MODAL});
export const closeRequestModal = (): Action => ({type: CLOSE_REQUEST_MODAL});

// openAdminRequestModal carries the channel the request is scoped to, since
// the "Request Channel Admin" action is invoked from a specific channel's
// header menu.
type OpenAdminModalAction = Action & {channelId: string};
export const openAdminRequestModal = (channelId: string): OpenAdminModalAction => ({type: OPEN_ADMIN_MODAL, channelId});
export const closeAdminRequestModal = (): Action => ({type: CLOSE_ADMIN_MODAL});

export const openTeamCreationModal = (): Action => ({type: OPEN_TEAM_CREATION_MODAL});
export const closeTeamCreationModal = (): Action => ({type: CLOSE_TEAM_CREATION_MODAL});
export const openTeamAdminRequestModal = (): Action => ({type: OPEN_TEAM_ADMIN_REQUEST_MODAL});
export const closeTeamAdminRequestModal = (): Action => ({type: CLOSE_TEAM_ADMIN_REQUEST_MODAL});
export const openTeamMemberRequestModal = (): Action => ({type: OPEN_TEAM_MEMBER_REQUEST_MODAL});
export const closeTeamMemberRequestModal = (): Action => ({type: CLOSE_TEAM_MEMBER_REQUEST_MODAL});
export const openTeamGuestRequestModal = (): Action => ({type: OPEN_TEAM_GUEST_REQUEST_MODAL});
export const closeTeamGuestRequestModal = (): Action => ({type: CLOSE_TEAM_GUEST_REQUEST_MODAL});
export const openBotRequestModal = (): Action => ({type: OPEN_BOT_REQUEST_MODAL});
export const closeBotRequestModal = (): Action => ({type: CLOSE_BOT_REQUEST_MODAL});
export const openIncomingWebhookModal = (): Action => ({type: OPEN_INCOMING_WEBHOOK_MODAL});
export const closeIncomingWebhookModal = (): Action => ({type: CLOSE_INCOMING_WEBHOOK_MODAL});
export const openOutgoingWebhookModal = (): Action => ({type: OPEN_OUTGOING_WEBHOOK_MODAL});
export const closeOutgoingWebhookModal = (): Action => ({type: CLOSE_OUTGOING_WEBHOOK_MODAL});
export const openHubModal = (): Action => ({type: OPEN_HUB_MODAL});
export const closeHubModal = (): Action => ({type: CLOSE_HUB_MODAL});
export const openAuditHistoryModal = (): Action => ({type: OPEN_AUDIT_HISTORY_MODAL});
export const closeAuditHistoryModal = (): Action => ({type: CLOSE_AUDIT_HISTORY_MODAL});
export const openAuditExportRequestModal = (): Action => ({type: OPEN_AUDIT_EXPORT_REQUEST_MODAL});
export const closeAuditExportRequestModal = (): Action => ({type: CLOSE_AUDIT_EXPORT_REQUEST_MODAL});
export const openBugReportModal = (): Action => ({type: OPEN_BUG_REPORT_MODAL});
export const closeBugReportModal = (): Action => ({type: CLOSE_BUG_REPORT_MODAL});

export const openBotTransferModal = (): Action => ({type: OPEN_BOT_TRANSFER_MODAL});
export const closeBotTransferModal = (): Action => ({type: CLOSE_BOT_TRANSFER_MODAL});
export const openWebhookTransferModal = (): Action => ({type: OPEN_WEBHOOK_TRANSFER_MODAL});
export const closeWebhookTransferModal = (): Action => ({type: CLOSE_WEBHOOK_TRANSFER_MODAL});
export const openBotRenewalModal = (): Action => ({type: OPEN_BOT_RENEWAL_MODAL});
export const closeBotRenewalModal = (): Action => ({type: CLOSE_BOT_RENEWAL_MODAL});
export const openUserGroupRequestModal = (): Action => ({type: OPEN_USER_GROUP_REQUEST_MODAL});
export const closeUserGroupRequestModal = (): Action => ({type: CLOSE_USER_GROUP_REQUEST_MODAL});
export const openUserGroupManageRequestModal = (): Action => ({type: OPEN_USER_GROUP_MANAGE_REQUEST_MODAL});
export const closeUserGroupManageRequestModal = (): Action => ({type: CLOSE_USER_GROUP_MANAGE_REQUEST_MODAL});

export type PluginState = {
    modalOpen: boolean;

    // adminModalChannelId is the channel the "Request Channel Admin" modal is
    // open for, or null when the modal is closed.
    adminModalChannelId: string | null;

    teamCreationModalOpen: boolean;
    teamAdminRequestModalOpen: boolean;
    teamMemberRequestModalOpen: boolean;
    teamGuestRequestModalOpen: boolean;
    botRequestModalOpen: boolean;
    incomingWebhookModalOpen: boolean;
    outgoingWebhookModalOpen: boolean;
    hubModalOpen: boolean;

    // The audit history window (System Admins) and the form security
    // approvers use to ask for a copy of it.
    auditHistoryModalOpen: boolean;
    auditExportRequestModalOpen: boolean;
    bugReportModalOpen: boolean;
    botTransferModalOpen: boolean;
    webhookTransferModalOpen: boolean;
    botRenewalModalOpen: boolean;
    userGroupRequestModalOpen: boolean;
    userGroupManageRequestModalOpen: boolean;
};

// GlobalState is a minimal shape of the parts of the Redux store this plugin reads. Plugin state is
// namespaced under "plugins-<pluginId>"; team + channel entities live under entities.
export type GlobalState = {
    entities: {
        teams: {
            currentTeamId: string;

            // Matches TeamsState from @mattermost/types — Record<string, Team>.
            // display_name and name are non-optional on the Team type.
            teams: Record<string, {id: string; display_name: string; name: string}>;

            // Matches TeamsState.myMembers — Record<string, TeamMembership>.
            // roles and scheme_admin are non-optional on TeamMembership.
            myMembers: Record<string, {roles: string; scheme_admin: boolean}>;
        };
        users?: {
            currentUserId?: string;
            profiles?: Record<string, {roles?: string}>;
        };
        channels?: {
            currentChannelId?: string;
            channels?: Record<string, {display_name?: string; type?: string}>;

            // myMembers holds the current user's membership per channel,
            // including their per-channel roles ("channel_admin") and the
            // scheme_admin flag (permissions v2). Used to hide the "Request
            // Admin" action from users who are already Channel Admins.
            myMembers?: Record<string, {roles?: string; scheme_admin?: boolean}>;
        };

        // Role definitions from the permission scheme (System / Team scheme).
        // permissions lists are the source of truth for create-channel rights.
        roles?: {
            roles?: Record<string, {permissions?: string[]}>;
        };
    };
    [pluginKey: string]: unknown;
};

/** Mattermost team-scope permissions for native channel creation. */
export const PERMISSION_CREATE_PUBLIC_CHANNEL = 'create_public_channel';
export const PERMISSION_CREATE_PRIVATE_CHANNEL = 'create_private_channel';

export const isRequestModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.modalOpen);
};

export const getAdminModalChannelId = (state: GlobalState): string | null => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return pluginState?.adminModalChannelId ?? null;
};

export const isTeamCreationModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.teamCreationModalOpen);
};

export const isTeamAdminRequestModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.teamAdminRequestModalOpen);
};

export const isTeamMemberRequestModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.teamMemberRequestModalOpen);
};

export const isTeamGuestRequestModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.teamGuestRequestModalOpen);
};

export const isBotRequestModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.botRequestModalOpen);
};

export const isIncomingWebhookModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.incomingWebhookModalOpen);
};

export const isOutgoingWebhookModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.outgoingWebhookModalOpen);
};

export const isHubModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.hubModalOpen);
};

export const isAuditHistoryModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.auditHistoryModalOpen);
};

export const isAuditExportRequestModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.auditExportRequestModalOpen);
};

export const isBugReportModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.bugReportModalOpen);
};

export const isBotTransferModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.botTransferModalOpen);
};

export const isWebhookTransferModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.webhookTransferModalOpen);
};

export const isBotRenewalModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.botRenewalModalOpen);
};

export const isUserGroupRequestModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.userGroupRequestModalOpen);
};

export const isUserGroupManageRequestModalOpen = (state: GlobalState): boolean => {
    const pluginState = state[`plugins-${manifest.id}`] as PluginState | undefined;
    return Boolean(pluginState?.userGroupManageRequestModalOpen);
};

// isCurrentUserSystemAdmin is true when the logged-in user holds system_admin.
// Used to hide request tiles/menus that System Admins can already do themselves
// (channel, channel admin, team, team members).
export const isCurrentUserSystemAdmin = (state: GlobalState): boolean => {
    const users = state?.entities?.users;
    const currentUserId = users?.currentUserId ?? '';
    const systemRoles = (currentUserId ? users?.profiles?.[currentUserId]?.roles : '') ?? '';
    return systemRoles.split(' ').includes('system_admin');
};

// isCurrentUserTeamAdmin returns true when the logged-in user is already a
// Team Admin (or System Admin) in the given team. Used to hide the
// "Request Team Admin" / "Request Team Members" affordances for users who
// already have that authority on the current team.
export const isCurrentUserTeamAdmin = (state: GlobalState, teamId: string): boolean => {
    if (isCurrentUserSystemAdmin(state)) {
        return true;
    }
    const myMember = teamId ? state.entities?.teams?.myMembers?.[teamId] : undefined;
    if (!myMember) {
        return false;
    }

    // scheme_admin and roles are non-optional on TeamMembership.
    return myMember.scheme_admin || myMember.roles.split(' ').includes('team_admin');
};

function roleNamesForUserInTeam(state: GlobalState, teamId: string): string[] {
    const users = state.entities?.users;
    const currentUserId = users?.currentUserId ?? '';
    const systemRoles = ((currentUserId ? users?.profiles?.[currentUserId]?.roles : '') ?? '').
        split(/\s+/).
        filter(Boolean);
    const teamRoles = ((teamId ? state.entities?.teams?.myMembers?.[teamId]?.roles : '') ?? '').
        split(/\s+/).
        filter(Boolean);
    return [...systemRoles, ...teamRoles];
}

// haveITeamPermission mirrors Mattermost's client check: system role
// permissions apply everywhere; team membership roles apply on that team.
export const haveITeamPermission = (state: GlobalState, teamId: string, permission: string): boolean => {
    const roleDefs = state.entities?.roles?.roles ?? {};
    for (const roleName of roleNamesForUserInTeam(state, teamId)) {
        const perms = roleDefs[roleName]?.permissions;
        if (perms?.includes(permission)) {
            return true;
        }
    }
    return false;
};

// currentUserCanCreateChannelInTeam is true when the permission scheme
// grants create_public_channel or create_private_channel for this team.
// System Admins short-circuit via the system_admin role string even before
// role permission lists are loaded into Redux.
export const currentUserCanCreateChannelInTeam = (state: GlobalState, teamId: string): boolean => {
    const users = state.entities?.users;
    const currentUserId = users?.currentUserId ?? '';
    const systemRoles = (currentUserId ? users?.profiles?.[currentUserId]?.roles : '') ?? '';
    if (systemRoles.split(/\s+/).includes('system_admin')) {
        return true;
    }
    if (!teamId) {
        return false;
    }
    return haveITeamPermission(state, teamId, PERMISSION_CREATE_PUBLIC_CHANNEL) ||
        haveITeamPermission(state, teamId, PERMISSION_CREATE_PRIVATE_CHANNEL);
};

// currentUserCanCreateAllChannelTypesInTeam is true only when the permission
// scheme grants BOTH create_public_channel and create_private_channel for this
// team (System Admins short-circuit). The "Request a Channel" tile hides only
// in this case: a user who can make just one type (for example a scheme that
// allows public channels but routes private ones through requests) still needs
// the request flow for the other, so the tile must stay for them.
export const currentUserCanCreateAllChannelTypesInTeam = (state: GlobalState, teamId: string): boolean => {
    const users = state.entities?.users;
    const currentUserId = users?.currentUserId ?? '';
    const systemRoles = (currentUserId ? users?.profiles?.[currentUserId]?.roles : '') ?? '';
    if (systemRoles.split(/\s+/).includes('system_admin')) {
        return true;
    }
    if (!teamId) {
        return false;
    }
    return haveITeamPermission(state, teamId, PERMISSION_CREATE_PUBLIC_CHANNEL) &&
        haveITeamPermission(state, teamId, PERMISSION_CREATE_PRIVATE_CHANNEL);
};

export const getCurrentTeamId = (state: GlobalState): string => state.entities?.teams?.currentTeamId ?? '';

// getCurrentTeamDisplayName returns the display name of the active team.
// Falls back to the team ID when the entity map hasn't populated yet —
// cosmetic fallback, acceptable on initial render.
export const getCurrentTeamDisplayName = (state: GlobalState): string => {
    const teamId = state.entities?.teams?.currentTeamId ?? '';
    return state.entities?.teams?.teams?.[teamId]?.display_name ?? teamId;
};

export const getCurrentChannelId = (state: GlobalState): string => state.entities?.channels?.currentChannelId ?? '';

export const getChannelDisplayName = (state: GlobalState, channelId: string): string =>
    state.entities?.channels?.channels?.[channelId]?.display_name ?? '';

// getChannelType returns the MM channel type: 'O' (public), 'P' (private),
// 'D' (direct), or 'G' (group). Empty string when unknown.
export const getChannelType = (state: GlobalState, channelId: string): string =>
    state.entities?.channels?.channels?.[channelId]?.type ?? '';

// isCurrentUserChannelAdmin reports whether the logged-in user is already an
// admin for the given channel — either a Channel Admin (via the roles string
// or the scheme_admin flag) or a System Admin (who can manage any channel).
// The "Request Admin" affordance is hidden for these users since they don't
// need to request what they already have.
export const isCurrentUserChannelAdmin = (state: GlobalState, channelId: string): boolean => {
    const users = state.entities?.users;
    const currentUserId = users?.currentUserId ?? '';
    const systemRoles = (currentUserId ? users?.profiles?.[currentUserId]?.roles : '') ?? '';
    if (systemRoles.split(' ').includes('system_admin')) {
        return true;
    }

    const member = channelId ? state.entities?.channels?.myMembers?.[channelId] : undefined;
    if (!member) {
        return false;
    }
    if (member.scheme_admin) {
        return true;
    }
    return (member.roles ?? '').split(' ').includes('channel_admin');
};

const initialState: PluginState = {
    modalOpen: false,
    adminModalChannelId: null,
    teamCreationModalOpen: false,
    teamAdminRequestModalOpen: false,
    teamMemberRequestModalOpen: false,
    teamGuestRequestModalOpen: false,
    botRequestModalOpen: false,
    incomingWebhookModalOpen: false,
    outgoingWebhookModalOpen: false,
    hubModalOpen: false,
    auditHistoryModalOpen: false,
    auditExportRequestModalOpen: false,
    bugReportModalOpen: false,
    botTransferModalOpen: false,
    webhookTransferModalOpen: false,
    botRenewalModalOpen: false,
    userGroupRequestModalOpen: false,
    userGroupManageRequestModalOpen: false,
};

export default function reducer(state: PluginState = initialState, action: Action): PluginState {
    switch (action.type) {
    case OPEN_REQUEST_MODAL:
        return {...state, modalOpen: true};
    case CLOSE_REQUEST_MODAL:
        return {...state, modalOpen: false};
    case OPEN_ADMIN_MODAL:
        return {...state, adminModalChannelId: (action as OpenAdminModalAction).channelId};
    case CLOSE_ADMIN_MODAL:
        return {...state, adminModalChannelId: null};
    case OPEN_TEAM_CREATION_MODAL:
        return {...state, teamCreationModalOpen: true};
    case CLOSE_TEAM_CREATION_MODAL:
        return {...state, teamCreationModalOpen: false};
    case OPEN_TEAM_ADMIN_REQUEST_MODAL:
        return {...state, teamAdminRequestModalOpen: true};
    case CLOSE_TEAM_ADMIN_REQUEST_MODAL:
        return {...state, teamAdminRequestModalOpen: false};
    case OPEN_TEAM_MEMBER_REQUEST_MODAL:
        return {...state, teamMemberRequestModalOpen: true};
    case CLOSE_TEAM_MEMBER_REQUEST_MODAL:
        return {...state, teamMemberRequestModalOpen: false};
    case OPEN_TEAM_GUEST_REQUEST_MODAL:
        return {...state, teamGuestRequestModalOpen: true};
    case CLOSE_TEAM_GUEST_REQUEST_MODAL:
        return {...state, teamGuestRequestModalOpen: false};
    case OPEN_BOT_REQUEST_MODAL:
        return {...state, botRequestModalOpen: true};
    case CLOSE_BOT_REQUEST_MODAL:
        return {...state, botRequestModalOpen: false};
    case OPEN_INCOMING_WEBHOOK_MODAL:
        return {...state, incomingWebhookModalOpen: true};
    case CLOSE_INCOMING_WEBHOOK_MODAL:
        return {...state, incomingWebhookModalOpen: false};
    case OPEN_OUTGOING_WEBHOOK_MODAL:
        return {...state, outgoingWebhookModalOpen: true};
    case CLOSE_OUTGOING_WEBHOOK_MODAL:
        return {...state, outgoingWebhookModalOpen: false};
    case OPEN_HUB_MODAL:
        return {...state, hubModalOpen: true};
    case CLOSE_HUB_MODAL:
        return {...state, hubModalOpen: false};
    case OPEN_AUDIT_HISTORY_MODAL:
        return {...state, auditHistoryModalOpen: true};
    case CLOSE_AUDIT_HISTORY_MODAL:
        return {...state, auditHistoryModalOpen: false};
    case OPEN_AUDIT_EXPORT_REQUEST_MODAL:
        return {...state, auditExportRequestModalOpen: true};
    case CLOSE_AUDIT_EXPORT_REQUEST_MODAL:
        return {...state, auditExportRequestModalOpen: false};
    case OPEN_BUG_REPORT_MODAL:
        return {...state, bugReportModalOpen: true};
    case CLOSE_BUG_REPORT_MODAL:
        return {...state, bugReportModalOpen: false};
    case OPEN_BOT_TRANSFER_MODAL:
        return {...state, botTransferModalOpen: true};
    case CLOSE_BOT_TRANSFER_MODAL:
        return {...state, botTransferModalOpen: false};
    case OPEN_WEBHOOK_TRANSFER_MODAL:
        return {...state, webhookTransferModalOpen: true};
    case CLOSE_WEBHOOK_TRANSFER_MODAL:
        return {...state, webhookTransferModalOpen: false};
    case OPEN_BOT_RENEWAL_MODAL:
        return {...state, botRenewalModalOpen: true};
    case CLOSE_BOT_RENEWAL_MODAL:
        return {...state, botRenewalModalOpen: false};
    case OPEN_USER_GROUP_REQUEST_MODAL:
        return {...state, userGroupRequestModalOpen: true};
    case CLOSE_USER_GROUP_REQUEST_MODAL:
        return {...state, userGroupRequestModalOpen: false};
    case OPEN_USER_GROUP_MANAGE_REQUEST_MODAL:
        return {...state, userGroupManageRequestModalOpen: true};
    case CLOSE_USER_GROUP_MANAGE_REQUEST_MODAL:
        return {...state, userGroupManageRequestModalOpen: false};
    default:
        return state;
    }
}
