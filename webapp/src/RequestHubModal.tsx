import manifest from 'manifest';
import React, {useEffect, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';
import type {Action} from 'redux';

import {fetchAuditAccess, fetchBotRenewals, fetchEnabledRequestTypes} from './client';
import type {AuditAccess, EnabledRequestTypes} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {
    closeHubModal,
    getChannelType,
    getCurrentChannelId,
    getCurrentTeamId,
    currentUserCanCreateAllChannelTypesInTeam,
    isCurrentUserChannelAdmin,
    isCurrentUserSystemAdmin,
    isCurrentUserTeamAdmin,
    isHubModalOpen,
    openAdminRequestModal,
    openAuditExportRequestModal,
    openAuditHistoryModal,
    openBotRenewalModal,
    openBotRequestModal,
    openBotTransferModal,
    openIncomingWebhookModal,
    openBugReportModal,
    openRequestModal,
    openTeamAdminRequestModal,
    openTeamCreationModal,
    openTeamGuestRequestModal,
    openTeamMemberRequestModal,
    openUserGroupRequestModal,
    openWebhookTransferModal,
} from './store';
import type {GlobalState} from './store';

const DOCS_URL = `/plugins/${manifest.id}/public/help/docs.html`;

const overlayStyle: React.CSSProperties = {
    position: 'fixed',
    inset: 0,
    background: 'rgba(0, 0, 0, 0.5)',
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    zIndex: 1050,
};
const dialogStyle: React.CSSProperties = {
    background: 'var(--center-channel-bg, #fff)',
    color: 'var(--center-channel-color, #3d3c40)',
    borderRadius: 8,
    width: 600,
    maxWidth: '92vw',
    maxHeight: '90vh',
    overflowY: 'auto',
    padding: 24,
    boxShadow: '0 8px 24px rgba(0, 0, 0, 0.24)',
};
const gridStyle: React.CSSProperties = {
    display: 'grid',
    gridTemplateColumns: 'repeat(2, 1fr)',
    gap: 12,
    marginTop: 16,
};
const cardStyle: React.CSSProperties = {
    display: 'flex',
    flexDirection: 'column',
    gap: 6,
    padding: '16px 18px',
    border: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
    borderRadius: 6,
    cursor: 'pointer',
    transition: 'background 0.1s',
    textAlign: 'left',
    background: 'transparent',
    color: 'inherit',
    width: '100%',
};

// Fixed square so emoji glyphs (🤖 vs 📤) paint at the same visual size.
const iconBoxStyle: React.CSSProperties = {
    display: 'inline-flex',
    alignItems: 'center',
    justifyContent: 'center',
    width: 24,
    height: 24,
    fontSize: 20,
    lineHeight: 1,
    overflow: 'hidden',
    flexShrink: 0,
};

type RequestItem = {
    icon: string;
    title: string;
    description: string;
    action: () => Action;
    enabled: boolean;
    hidden?: boolean;

    /** When true, only show in public/private channels (not DM/GM). */
    requiresTeamChannel?: boolean;

    /** When true, only show in public channels. */
    requiresPublicChannel?: boolean;

    /** When true, only show when a team is selected (any team — not just the approval team). */
    requiresTeam?: boolean;

    /** Override emoji font-size inside the 24×24 box (large glyphs like 🤖). */
    iconFontSize?: number;
};

// Fail-closed for newer types until /api/v1/config responds — matches client.ts.
const defaultEnabled: EnabledRequestTypes = {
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

export const RequestHubModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isHubModalOpen);
    const channelId = useSelector((state: GlobalState) => getCurrentChannelId(state));
    const teamId = useSelector((state: GlobalState) => getCurrentTeamId(state));
    const channelType = useSelector((state: GlobalState) => getChannelType(state, channelId));
    const inTeamChannel = channelType === 'O' || channelType === 'P';
    const alreadyTeamAdmin = useSelector((state: GlobalState) => isCurrentUserTeamAdmin(state, teamId));
    const alreadyChannelAdmin = useSelector((state: GlobalState) => isCurrentUserChannelAdmin(state, channelId));
    const isSystemAdmin = useSelector((state: GlobalState) => isCurrentUserSystemAdmin(state));
    const canCreateChannel = useSelector((state: GlobalState) => currentUserCanCreateAllChannelTypesInTeam(state, teamId));
    const [enabled, setEnabled] = useState<EnabledRequestTypes>(defaultEnabled);

    // Hidden until the server says otherwise: System Admins get the audit
    // history, security approvers the request for a copy of it.
    const [audit, setAudit] = useState<AuditAccess>({can_view: false, can_request: false, direct_export: false});

    // How many of the caller's bots must renew their questionnaire; the
    // tile shows only when there are some.
    const [renewals, setRenewals] = useState(0);
    const close = () => dispatch(closeHubModal());
    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }
        let cancelled = false;

        // A count from the last time the hub was open may be stale (the
        // renewal was just submitted): hide the tile until this one loads.
        setRenewals(0);
        fetchEnabledRequestTypes().then((types) => {
            if (!cancelled) {
                setEnabled(types);
            }
        });
        fetchAuditAccess().then((access) => {
            if (!cancelled) {
                setAudit(access);
            }
        });
        fetchBotRenewals().then((bots) => {
            if (!cancelled) {
                setRenewals(bots.filter((b) => !b.pending).length);
            }
        }).catch(() => {
            if (!cancelled) {
                setRenewals(0);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [isOpen]);

    if (!isOpen) {
        return null;
    }

    // Close the hub first, then open the target modal on the next tick so the
    // originating click cannot land on the new modal's overlay and immediately
    // dismiss it (mousedown on hub tile → unmount → mouseup on new overlay).
    const open = (action: () => Action) => {
        dispatch(closeHubModal());
        window.setTimeout(() => {
            dispatch(action());
        }, 0);
    };

    const items: RequestItem[] = [
        {
            icon: '📝',
            title: 'Renew Bot Questionnaire',
            description: `${renewals === 1 ? 'One' : renewals} of your bots must answer the current bot questionnaire to keep running.`,
            action: openBotRenewalModal,
            enabled: renewals > 0,
        },
        {
            icon: '📢',
            title: 'Request a Channel',
            description: 'Ask for a new public or private channel to be created.',
            action: openRequestModal,
            enabled: enabled.channel,

            // Hide only when the user can already create BOTH public and
            // private channels here (System Admins, or a scheme that grants
            // both). A user who can make just one type still needs the request
            // flow for the other, so the tile stays for them.
            hidden: canCreateChannel,
        },
        {
            icon: '⭐',
            title: 'Request Channel Admin',
            description: 'Nominate a Channel Admin for the current channel.',
            action: () => openAdminRequestModal(channelId),
            enabled: enabled.channelAdmin,
            requiresTeamChannel: true,

            // Channel Admins (and System Admins) can manage members themselves.
            hidden: alreadyChannelAdmin,
        },
        {
            icon: '🏢',
            title: 'Request a Team',
            description: 'Ask for a new team to be created.',
            action: openTeamCreationModal,
            enabled: enabled.team,
            hidden: isSystemAdmin,
        },
        {
            icon: '🔑',
            title: 'Request Team Admin',
            description: 'Request Team Admin privileges for your current team.',
            action: openTeamAdminRequestModal,
            enabled: enabled.teamAdmin,
            hidden: alreadyTeamAdmin,
        },
        {
            icon: '👥',
            title: 'Request Team Members',
            description: 'Ask to add existing users or bots to your current team.',
            action: openTeamMemberRequestModal,
            enabled: enabled.teamMember,

            // Team Admins (and System Admins) can add members themselves on
            // teams they administer — only hide for the current team.
            hidden: alreadyTeamAdmin,
        },
        {
            icon: '✉️',
            title: 'Request Guest Invite',
            description: 'Request a channel-scoped guest invitation email for this team.',
            action: openTeamGuestRequestModal,
            enabled: enabled.teamGuest,
            requiresTeamChannel: true,
        },
        {
            icon: '🤖',
            title: 'Bot requests',
            description: 'Request a new bot, or manage a bot you own.',
            action: openBotRequestModal,
            enabled: enabled.bot,

            // Robot glyph paints larger than tray/building emojis at the same em.
            iconFontSize: 16,
        },
        {
            icon: '🔗',
            title: 'Request a Webhook',
            description: 'Create an incoming or outgoing webhook for a channel.',
            action: openIncomingWebhookModal,

            // Any team the user is on, not tied to the approval/primary team.
            // Incoming works in public or private channels; outgoing needs a
            // public channel and is gated inside the form. Hide in DMs/GMs.
            enabled: enabled.webhook,
            requiresTeam: true,
            requiresTeamChannel: true,
        },
        {
            icon: '🔁',
            title: 'Transfer or Retire',
            description: 'Hand off or retire an RH-managed bot or webhook.',

            // Transfer toggles alone gate this tile (server AllowBotTransfer /
            // AllowWebhookTransfer). New bot/webhook create can be off while
            // owners still hand off or retire what they already have.
            action: () => (enabled.botTransfer ? openBotTransferModal() : openWebhookTransferModal()),
            enabled: enabled.botTransfer || enabled.webhookTransfer,
        },
        {
            icon: '👤',
            title: 'User group requests',
            description: 'Request a new custom @mention group, or update members on an existing one.',
            action: openUserGroupRequestModal,

            // One tile covers create + manage (same AllowUserGroupRequests toggle).
            enabled: enabled.userGroup || enabled.userGroupManage,
        },
    ];

    const visible = items.filter((item) =>
        !item.hidden &&
        item.enabled &&
        (!item.requiresTeamChannel || inTeamChannel) &&
        (!item.requiresPublicChannel || channelType === 'O') &&
        (!item.requiresTeam || Boolean(teamId)),
    );

    return (
        <div
            style={overlayStyle}
            onClick={close}
        >
            <div
                ref={dialogRef}
                style={dialogStyle}
                role='dialog'
                aria-modal={true}
                aria-labelledby='hub-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <div style={{display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start'}}>
                    <div>
                        <h3
                            id='hub-title'
                            style={{marginTop: 0, marginBottom: 4}}
                        >{'Mattermost Request Hub'}</h3>
                        <p style={{margin: 0, opacity: 0.72, fontSize: 14}}>
                            {'Choose a request type. Each request is reviewed by the appropriate admins.'}
                        </p>
                    </div>
                    <button
                        style={{background: 'none', border: 'none', cursor: 'pointer', fontSize: 20, lineHeight: 1, opacity: 0.6, padding: 0}}
                        onClick={close}
                        aria-label='Close'
                    >
                        {'×'}
                    </button>
                </div>

                {visible.length === 0 ? (
                    <p style={{marginTop: 24, opacity: 0.72}}>
                        {'No request types are currently enabled. Ask a System Admin to enable them in System Console → Plugins → Mattermost Request Hub.'}
                    </p>
                ) : (
                    <div style={gridStyle}>
                        {visible.map((item) => (
                            <button
                                key={item.title}
                                style={cardStyle}
                                onClick={() => open(item.action)}
                                onMouseEnter={(e) => {
                                    (e.currentTarget as HTMLButtonElement).style.background =
                                        'var(--center-channel-color-08, rgba(61,60,64,0.08))';
                                }}
                                onMouseLeave={(e) => {
                                    (e.currentTarget as HTMLButtonElement).style.background = 'transparent';
                                }}
                            >
                                <span
                                    style={item.iconFontSize ? {...iconBoxStyle, fontSize: item.iconFontSize} : iconBoxStyle}
                                    aria-hidden={true}
                                >
                                    {item.icon}
                                </span>
                                <span style={{fontWeight: 600, fontSize: 14}}>{item.title}</span>
                                <span style={{fontSize: 13, opacity: 0.7, lineHeight: 1.4}}>{item.description}</span>
                            </button>
                        ))}
                    </div>
                )}

                {audit.can_view || audit.can_request ? (
                    <button
                        style={{...cardStyle, marginTop: 16, flexDirection: 'row', alignItems: 'center', gap: 14}}
                        onClick={() => open(audit.can_view ? openAuditHistoryModal : openAuditExportRequestModal)}
                        onMouseEnter={(e) => {
                            (e.currentTarget as HTMLButtonElement).style.background =
                                'var(--center-channel-color-08, rgba(61,60,64,0.08))';
                        }}
                        onMouseLeave={(e) => {
                            (e.currentTarget as HTMLButtonElement).style.background = 'transparent';
                        }}
                    >
                        <span
                            style={iconBoxStyle}
                            aria-hidden={true}
                        >{'🗂️'}</span>
                        <span style={{display: 'flex', flexDirection: 'column', gap: 4}}>
                            <span style={{fontWeight: 600, fontSize: 14}}>{audit.can_view ? 'Audit history' : 'Request Audit Export'}</span>
                            <span style={{fontSize: 13, opacity: 0.7, lineHeight: 1.4}}>
                                {audit.can_view ?
                                    'Every request and everything that happened to it. Search, review and download.' :
                                    'Ask a System Admin for a copy of the request audit history.'}
                            </span>
                        </span>
                    </button>
                ) : null}

                {/* Always shown — docs without needing /mattermost-request-hub slash commands. */}
                <a
                    href={DOCS_URL}
                    target='_blank'
                    rel='noopener noreferrer'
                    style={{
                        ...cardStyle,
                        marginTop: 16,
                        textDecoration: 'none',
                        flexDirection: 'row',
                        alignItems: 'center',
                        gap: 14,
                    }}
                    onMouseEnter={(e) => {
                        (e.currentTarget as HTMLAnchorElement).style.background =
                            'var(--center-channel-color-08, rgba(61,60,64,0.08))';
                    }}
                    onMouseLeave={(e) => {
                        (e.currentTarget as HTMLAnchorElement).style.background = 'transparent';
                    }}
                >
                    <span
                        style={iconBoxStyle}
                        aria-hidden={true}
                    >{'📖'}</span>
                    <span style={{display: 'flex', flexDirection: 'column', gap: 4}}>
                        <span style={{fontWeight: 600, fontSize: 14}}>{'Documentation'}</span>
                        <span style={{fontSize: 13, opacity: 0.7, lineHeight: 1.4}}>
                            {'Guides for every request type — no slash commands needed.'}
                        </span>
                    </span>
                </a>

                {enabled.bugReport ? (
                    <button
                        style={{...cardStyle, marginTop: 16, flexDirection: 'row', alignItems: 'center', gap: 14}}
                        onClick={() => open(openBugReportModal)}
                        onMouseEnter={(e) => {
                            (e.currentTarget as HTMLButtonElement).style.background =
                                'var(--center-channel-color-08, rgba(61,60,64,0.08))';
                        }}
                        onMouseLeave={(e) => {
                            (e.currentTarget as HTMLButtonElement).style.background = 'transparent';
                        }}
                    >
                        <span
                            style={iconBoxStyle}
                            aria-hidden={true}
                        >{'🐞'}</span>
                        <span style={{display: 'flex', flexDirection: 'column', gap: 4}}>
                            <span style={{fontWeight: 600, fontSize: 14}}>{'Report a Bug or Feedback'}</span>
                            <span style={{fontSize: 13, opacity: 0.7, lineHeight: 1.4}}>
                                {'Tell System Admins about a Request Hub problem or suggestion.'}
                            </span>
                        </span>
                    </button>
                ) : null}
            </div>
        </div>
    );
};
