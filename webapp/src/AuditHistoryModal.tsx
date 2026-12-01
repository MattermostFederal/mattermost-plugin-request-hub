import React, {useEffect, useRef, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {auditExportURL, fetchAuditAccess, fetchAuditHistory, fetchAuditRequests, fetchBotForensic} from './client';
import type {AuditExportFormat, AuditEvent, AuditHistory, AuditRequestSummary, BotForensic, InventoryLayout} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {closeAuditHistoryModal, isAuditHistoryModalOpen, openAuditExportRequestModal} from './store';

const FORENSIC_MAX_MS = 90 * 24 * 60 * 60 * 1000;

const PAGE_SIZE = 25;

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
    width: 880,
    maxWidth: '94vw',
    maxHeight: '90vh',
    overflowY: 'auto',
    padding: 24,
    boxShadow: '0 8px 24px rgba(0, 0, 0, 0.24)',
};
const mutedStyle: React.CSSProperties = {opacity: 0.72, fontSize: 13};
const cellStyle: React.CSSProperties = {padding: '8px 10px', borderBottom: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))', verticalAlign: 'top', textAlign: 'left'};
const linkButtonStyle: React.CSSProperties = {background: 'none', border: 'none', padding: 0, color: 'var(--link-color, #1c58d9)', cursor: 'pointer', textAlign: 'left', font: 'inherit'};

// KIND_OPTIONS are the request types, as the server names them.
export const KIND_OPTIONS: Array<[string, string]> = [
    ['channel', 'Channel'],
    ['admin', 'Channel Admin'],
    ['team', 'Team creation'],
    ['team_admin', 'Team Admin'],
    ['team_member', 'Team member'],
    ['team_guest', 'Guest invite'],
    ['bot', 'Bot account'],
    ['bot_transfer', 'Bot transfer / retire'],
    ['webhook', 'Webhook'],
    ['webhook_transfer', 'Webhook transfer / retire'],
    ['audit_export', 'Audit export'],
    ['bug_report', 'Bug / feedback'],
];

const STATUS_OPTIONS = ['pending', 'approved', 'denied', 'withdrawn', 'acknowledged', 'expired', 'failed', 'lost', 'closed'];

const EVENT_LABELS: Record<string, string> = {
    submitted: 'Submitted',
    submit_failed: 'Submission failed',
    submit_refused: 'Submission refused',
    step_approved: 'Step approved',
    approved: 'Approved',
    approved_partial: 'Approved with problems',
    denied: 'Denied',
    withdrawn: 'Withdrawn',
    acknowledged: 'Acknowledged',
    expired: 'Expired',
    approve_failed: 'Approval failed',
    lost: 'Request lost',
    undelivered: 'Not delivered',
    closed_after_teardown: 'Closed after teardown',
    decision_refused: 'Approve or Deny refused',
    message_relayed: 'Message',
    message_dropped: 'Message not relayed',
    token_reminder: 'Token reminder',
    token_tracking_ended: 'Token reminders ended',
    token_post_deleted: 'Token message deleted',
    exercise_seeded: 'Exercise seeded',
    exercise_removed: 'Exercise removed',
    migrated: 'Upgraded',
};

const formatTime = (millis: number) => (millis ? new Date(millis).toLocaleString() : '');

const actorOf = (ev: AuditEvent) => {
    if (!ev.actor_id) {
        return 'Request Hub';
    }
    return ev.actor_name ? `@${ev.actor_name}` : ev.actor_id;
};

type DownloadLinksProps = {
    label: string;
    filter?: {
        type?: string;
        request?: string;
        kind?: string;
        layout?: InventoryLayout;
        verbose?: boolean;
        bot?: string;
        since?: number;
        until?: number;
    };
    formats?: AuditExportFormat[];

    // noun goes in each link's name, as in "Download inventory PDF".
    noun?: string;
};

const downloadFormatLabel = (format: AuditExportFormat, type?: string) => {
    if (type === 'bot_forensic' && format === 'csv') {
        return 'ZIP';
    }
    return format.toUpperCase();
};

const DownloadLinks = ({label, filter, formats = ['csv', 'json'], noun}: DownloadLinksProps) => (
    <span style={{display: 'inline-flex', gap: 8, alignItems: 'center', flexWrap: 'wrap'}}>
        <span style={mutedStyle}>{label}</span>
        {formats.map((format) => (
            <a
                key={format}
                className='btn btn-tertiary btn-sm'
                href={auditExportURL(format, filter)}
                download={true}
            >{`Download ${noun ? `${noun} ` : ''}${downloadFormatLabel(format, filter?.type)}`}</a>
        ))}
    </span>
);

const eventDownloadLabel = (kind: string) => {
    if (kind === 'bot') {
        return 'Bot ticket events (not the inventory):';
    }
    if (kind) {
        return 'Every request of this type, every event:';
    }
    return 'Whole audit history, every event:';
};

// botUserIdFromHistory finds the created/transferred bot's user ID from the
// stored request or an approval event detail.
const botUserIdFromHistory = (history: AuditHistory): string | undefined => {
    const fromRequest = history.request?.bot_user_id;
    if (typeof fromRequest === 'string' && fromRequest) {
        return fromRequest;
    }
    for (let i = history.events.length - 1; i >= 0; i--) {
        const id = history.events[i].detail?.bot_user_id;
        if (typeof id === 'string' && id) {
            return id;
        }
    }
    return undefined;
};

// forensicWindow is at most 90 days ending now, starting at the request
// create time when that is newer.
const forensicWindow = (createdAt: number): {since: number; until: number} => {
    const until = Date.now();
    const earliest = until - FORENSIC_MAX_MS;
    return {since: Math.max(createdAt || earliest, earliest), until};
};

const channelLabel = (team?: string, channel?: string, id?: string) => {
    const name = [team, channel].filter(Boolean).join(' / ') || id || 'channel';
    return name;
};

const BotForensicPanel = ({fx}: {fx: BotForensic}) => {
    const driftByChannel = new Map((fx.membership_drift ?? []).map((row) => [row.channel_id, row]));
    const liveName = new Map((fx.membership_live ?? []).map((row) => [row.channel_id, channelLabel(row.team_name, row.channel_name, row.channel_id)]));
    return (
        <div style={{marginTop: 20}}>
            <h4 style={{margin: '0 0 4px'}}>{'Bot activity (live)'}</h4>
            <p style={{margin: 0, ...mutedStyle}}>
                {`Where @${fx.bot?.username || 'bot'} is now, compared to the RH ticket, and posts in the last ${Math.ceil((fx.until - fx.since) / (24 * 60 * 60 * 1000))} days.`}
                {fx.truncated ? ` Truncated: ${fx.truncated_reason || 'caps hit'}.` : ''}
            </p>
            {fx.drift_summary ? (
                <p
                    style={{
                    margin: '10px 0 0',
                    padding: '8px 10px',
                    borderRadius: 4,
                    background: fx.drift_summary.needs_review ? 'var(--error-text-08, rgba(210,75,78,0.08))' : 'var(--center-channel-color-08, rgba(61,60,64,0.08))',
                    borderLeft: fx.drift_summary.needs_review ? '3px solid var(--error-text, #d24b4e)' : '3px solid var(--center-channel-color-24, rgba(61,60,64,0.24))',
                }}
                >
                    <strong>{fx.drift_summary.needs_review ? 'Needs review' : 'In sync'}</strong>
                    {` · ${fx.drift_summary.headline}`}
                </p>
            ) : null}
            {(fx.membership_drift ?? []).length > 0 ? (
                <div style={{marginTop: 12, overflowX: 'auto'}}>
                    <table style={{width: '100%', borderCollapse: 'collapse', fontSize: 13}}>
                        <caption style={{captionSide: 'top', textAlign: 'left', ...mutedStyle}}>{'Membership drift'}</caption>
                        <thead>
                            <tr>
                                <th style={cellStyle}>{'Channel'}</th>
                                <th style={cellStyle}>{'Status'}</th>
                                <th style={cellStyle}>{'Cause'}</th>
                                <th style={cellStyle}>{'Posts'}</th>
                                <th style={cellStyle}>{'Note'}</th>
                            </tr>
                        </thead>
                        <tbody>
                            {(fx.membership_drift ?? []).map((row) => (
                                <tr key={row.channel_id}>
                                    <td style={cellStyle}>{channelLabel(row.team_name, row.channel_name, row.channel_id)}</td>
                                    <td style={cellStyle}>{row.status}</td>
                                    <td style={cellStyle}>{row.likely_cause || ''}</td>
                                    <td style={cellStyle}>{row.posts_in_window}</td>
                                    <td style={cellStyle}>{row.evidence_note || ''}</td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            ) : null}
            <ol
                aria-label='Bot posts'
                style={{listStyle: 'none', padding: 0, margin: '12px 0 0'}}
            >
                {(fx.posts ?? []).length === 0 ? (
                    <li style={{...mutedStyle, padding: '8px 0'}}>{'No posts by this bot in the window.'}</li>
                ) : (fx.posts ?? []).map((post) => {
                    const drift = driftByChannel.get(post.channel_id);
                    const where = liveName.get(post.channel_id) || post.channel_id;
                    const system = Boolean(post.type?.startsWith('system_'));
                    return (
                        <li
                            key={post.id}
                            style={{padding: '10px 0', borderBottom: '1px solid var(--center-channel-color-08, rgba(61,60,64,0.08))'}}
                        >
                            <div style={{display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'baseline'}}>
                                <strong>{system ? (post.type || 'System') : 'Posted'}</strong>
                                <span style={mutedStyle}>{`${formatTime(post.create_at)} · ${where}`}</span>
                                {drift?.status && drift.status !== 'ok' ? (
                                    <span style={{fontSize: 12, color: 'var(--error-text, #d24b4e)'}}>{drift.status}</span>
                                ) : null}
                            </div>
                            {post.message ? (
                                <div style={{marginTop: 4, whiteSpace: 'pre-wrap'}}>{post.message}</div>
                            ) : null}
                        </li>
                    );
                })}
            </ol>
        </div>
    );
};

const EventItem = ({ev}: {ev: AuditEvent}) => {
    const {message, ...rest} = ev.detail ?? {};
    const failed = ev.outcome === 'fail';
    return (
        <li style={{padding: '10px 0', borderBottom: '1px solid var(--center-channel-color-08, rgba(61,60,64,0.08))'}}>
            <div style={{display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'baseline'}}>
                <strong>{EVENT_LABELS[ev.event] ?? ev.event}</strong>
                {failed ? (
                    <span
                        style={{fontSize: 12, color: 'var(--error-text, #d24b4e)'}}
                    >{'failed'}</span>
                ) : null}
                <span style={mutedStyle}>{`${formatTime(ev.at)} · ${actorOf(ev)}`}</span>
            </div>
            {ev.note ? <div style={{marginTop: 4, whiteSpace: 'pre-wrap'}}>{ev.note}</div> : null}
            {typeof message === 'string' && message !== '' ? (
                <blockquote style={{margin: '6px 0 0', padding: '4px 10px', borderLeft: '3px solid var(--center-channel-color-24, rgba(61,60,64,0.24))', whiteSpace: 'pre-wrap'}}>
                    {message}
                </blockquote>
            ) : null}
            {Object.keys(rest).length > 0 ? (
                <details style={{marginTop: 4}}>
                    <summary style={{cursor: 'pointer', ...mutedStyle}}>{'Details'}</summary>
                    <pre style={{fontSize: 12, whiteSpace: 'pre-wrap', margin: '4px 0 0'}}>{JSON.stringify(rest, null, 2)}</pre>
                </details>
            ) : null}
        </li>
    );
};

type Detail = {summary: AuditRequestSummary; requester_username: string; history: AuditHistory};

// AuditHistoryModal is the System Admins' window on the audit history:
// every request, searchable and filterable, each with its full timeline,
// and downloads of the whole history or any part of it.
export const AuditHistoryModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isAuditHistoryModalOpen);

    const [search, setSearch] = useState('');
    const [query, setQuery] = useState('');
    const [kind, setKind] = useState('');
    const [status, setStatus] = useState('');
    const [rows, setRows] = useState<AuditRequestSummary[]>([]);
    const [total, setTotal] = useState(0);
    const [page, setPage] = useState(0);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState('');
    const [detail, setDetail] = useState<Detail | null>(null);
    const [forensic, setForensic] = useState<BotForensic | null>(null);
    const [forensicError, setForensicError] = useState('');
    const [forensicLoading, setForensicLoading] = useState(false);

    // detailGeneration drops late openDetail / forensic results after close
    // or "← All requests".
    const detailGeneration = useRef(0);

    // inventoryLayout chooses Security sheet orientation for bot inventory
    // CSV/PDF downloads. JSON is always typed rows.
    const [inventoryLayout, setInventoryLayout] = useState<InventoryLayout>('column');
    const [inventoryVerbose, setInventoryVerbose] = useState(false);

    // Download links show only while direct export is on; otherwise the
    // window offers a request for an export, for another System Admin to
    // approve. null is still loading, when neither shows.
    const [directExport, setDirectExport] = useState<boolean | null>(null);
    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }
        let cancelled = false;
        fetchAuditAccess().then((access) => {
            if (!cancelled) {
                setDirectExport(access.direct_export);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [isOpen]);

    const clearDetail = () => {
        detailGeneration.current += 1;
        setDetail(null);
        setForensic(null);
        setForensicError('');
        setForensicLoading(false);
    };

    const close = () => {
        clearDetail();
        setSearch('');
        setQuery('');
        setKind('');
        setStatus('');
        setError('');
        setInventoryLayout('column');
        setInventoryVerbose(false);

        // Reopening starts again from the first page, so a page loaded
        // before closing is not appended to rows left over from last time.
        setPage(0);
        setRows([]);
        setTotal(0);
        dispatch(closeAuditHistoryModal());
    };
    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    // The search box updates the query once typing pauses.
    useEffect(() => {
        const timer = window.setTimeout(() => setQuery(search.trim()), 300);
        return () => window.clearTimeout(timer);
    }, [search]);

    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }
        let cancelled = false;
        setLoading(true);
        setError('');
        fetchAuditRequests({q: query, kind, status, page, perPage: PAGE_SIZE}).then((res) => {
            if (cancelled) {
                return;
            }
            setTotal(res.total);
            setRows((prev) => (page === 0 ? res.requests : [...prev, ...res.requests]));
        }).catch((err: Error) => {
            if (!cancelled) {
                setError(`Could not load the audit history: ${err.message}`);
            }
        }).finally(() => {
            if (!cancelled) {
                setLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [isOpen, query, kind, status, page]);

    // A new filter starts again from the first page.
    useEffect(() => {
        setPage(0);
    }, [query, kind, status]);

    // Drop detail / forensic state when the modal closes so a late
    // openDetail result cannot start a scan nobody asked for.
    useEffect(() => {
        if (!isOpen) {
            clearDetail();
        }
    }, [isOpen]);

    if (!isOpen) {
        return null;
    }

    const openDetail = async (requestId: string) => {
        const generation = ++detailGeneration.current;
        setError('');
        setForensic(null);
        setForensicError('');
        setForensicLoading(false);
        try {
            const next = await fetchAuditHistory(requestId);
            if (generation !== detailGeneration.current) {
                return;
            }
            setDetail(next);
        } catch (err) {
            if (generation === detailGeneration.current) {
                setError(`Could not load that request's history: ${(err as Error).message}`);
            }
        }
    };

    // Live membership/posts only on demand (same dual-control gate as
    // /audit/export). Avoids auto-scanning 200k posts and writing
    // audit_bot_forensic_viewed when the admin only opened the ticket.
    const loadBotActivity = () => {
        if (!detail || directExport !== true || !isOpen) {
            return;
        }
        const requestKind = detail.summary.kind;
        if (requestKind !== 'bot' && requestKind !== 'bot_transfer') {
            return;
        }
        const botId = botUserIdFromHistory(detail.history);
        if (!botId) {
            setForensic(null);
            setForensicError('This ticket has no bot user ID yet (not approved, or the bot was never created).');
            setForensicLoading(false);
            return;
        }
        const generation = detailGeneration.current;
        const {since, until} = forensicWindow(detail.summary.created_at);
        setForensicLoading(true);
        setForensicError('');
        setForensic(null);
        fetchBotForensic(botId, since, until).then((fx) => {
            if (generation === detailGeneration.current) {
                setForensic(fx);
            }
        }).catch((err: Error) => {
            if (generation === detailGeneration.current) {
                setForensicError(err.message);
            }
        }).finally(() => {
            if (generation === detailGeneration.current) {
                setForensicLoading(false);
            }
        });
    };

    const forensicBotId = detail ? botUserIdFromHistory(detail.history) : undefined;
    const forensicDates = detail ? forensicWindow(detail.summary.created_at) : null;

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
                aria-labelledby='audit-history-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <div style={{display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 12}}>
                    <div>
                        <h3
                            id='audit-history-title'
                            style={{marginTop: 0, marginBottom: 4}}
                        >{'Audit history'}</h3>
                        <p style={{margin: 0, ...mutedStyle}}>
                            {'Everything that happened to every request: who did it and when. Visible to System Admins only.'}
                        </p>
                    </div>
                    <button
                        style={{background: 'none', border: 'none', cursor: 'pointer', fontSize: 20, lineHeight: 1, opacity: 0.6, padding: 0}}
                        onClick={close}
                        aria-label='Close'
                    >{'×'}</button>
                </div>

                {error ? (
                    <div
                        className='alert alert-danger'
                        role='alert'
                        style={{marginTop: 16}}
                    >{error}</div>
                ) : null}

                {detail ? (
                    <div style={{marginTop: 16}}>
                        <button
                            style={linkButtonStyle}
                            onClick={clearDetail}
                        >{'← All requests'}</button>
                        <h4 style={{margin: '12px 0 4px'}}>
                            {`${detail.summary.kind_label} request${detail.summary.title ? `: ${detail.summary.title}` : ''}`}
                        </h4>
                        <p style={{margin: 0, ...mutedStyle}}>
                            {`Status: ${detail.summary.status} · Requested by ${detail.requester_username ? `@${detail.requester_username}` : detail.summary.requester_id || 'unknown'} · ${formatTime(detail.summary.created_at)} · ID ${detail.summary.request_id}`}
                            {detail.summary.exercise ? ' · exercise' : ''}
                        </p>
                        {directExport ? (
                            <div style={{marginTop: 12, display: 'flex', flexDirection: 'column', gap: 8}}>
                                <DownloadLinks
                                    label='This request (ticket events):'
                                    filter={{request: detail.summary.request_id}}
                                />
                                {forensicBotId && forensicDates ? (
                                    <DownloadLinks
                                        label='Bot forensics (membership, drift, posts):'
                                        filter={{
                                            type: 'bot_forensic',
                                            bot: forensicBotId,
                                            since: forensicDates.since,
                                            until: forensicDates.until,
                                        }}
                                        formats={['csv', 'json']}
                                        noun='forensic'
                                    />
                                ) : null}
                            </div>
                        ) : null}
                        <h4 style={{margin: '20px 0 4px'}}>{'Ticket timeline'}</h4>
                        <ol
                            aria-label='Events'
                            style={{listStyle: 'none', padding: 0, margin: '12px 0 0'}}
                        >
                            {detail.history.events.map((ev, i) => (
                                <EventItem
                                    key={`${ev.at}-${i}`}
                                    ev={ev}
                                />
                            ))}
                        </ol>
                        {directExport === false && (detail.summary.kind === 'bot' || detail.summary.kind === 'bot_transfer') ? (
                            <p style={{marginTop: 16, ...mutedStyle}}>
                                {'Bot activity preview and forensic downloads need Allow direct audit export. Request a Bot forensics export instead.'}
                            </p>
                        ) : null}
                        {directExport === true && forensicBotId && !forensic && !forensicLoading && !forensicError ? (
                            <div style={{marginTop: 16}}>
                                <button
                                    type='button'
                                    className='btn btn-tertiary btn-sm'
                                    onClick={loadBotActivity}
                                >{'Load bot activity'}</button>
                                <p style={{margin: '8px 0 0', ...mutedStyle}}>
                                    {'Reads live membership and posts for this bot, and records a viewed audit event.'}
                                </p>
                            </div>
                        ) : null}
                        {forensicLoading ? (
                            <p style={{marginTop: 16, ...mutedStyle}}>{'Loading bot activity…'}</p>
                        ) : null}
                        {forensicError ? (
                            <p style={{marginTop: 16, ...mutedStyle}}>{`Bot activity unavailable: ${forensicError}`}</p>
                        ) : null}
                        {forensic ? <BotForensicPanel fx={forensic}/> : null}
                    </div>
                ) : (
                    <div style={{marginTop: 16}}>
                        <div style={{display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'flex-end'}}>
                            <div style={{flex: '1 1 220px'}}>
                                <label htmlFor='audit-search'>{'Search'}</label>
                                <input
                                    id='audit-search'
                                    className='form-control'
                                    placeholder='Request ID, name or requester'
                                    value={search}
                                    onChange={(e) => setSearch(e.target.value)}
                                />
                            </div>
                            <div>
                                <label htmlFor='audit-kind'>{'Type'}</label>
                                <select
                                    id='audit-kind'
                                    className='form-control'
                                    value={kind}
                                    onChange={(e) => setKind(e.target.value)}
                                >
                                    <option value=''>{'All types'}</option>
                                    {KIND_OPTIONS.map(([value, label]) => (
                                        <option
                                            key={value}
                                            value={value}
                                        >{label}</option>
                                    ))}
                                </select>
                            </div>
                            <div>
                                <label htmlFor='audit-status'>{'Status'}</label>
                                <select
                                    id='audit-status'
                                    className='form-control'
                                    value={status}
                                    onChange={(e) => setStatus(e.target.value)}
                                >
                                    <option value=''>{'Any status'}</option>
                                    {STATUS_OPTIONS.map((s) => (
                                        <option
                                            key={s}
                                            value={s}
                                        >{s}</option>
                                    ))}
                                </select>
                            </div>
                        </div>

                        <div style={{marginTop: 12}}>
                            {directExport === true ? (
                                <div style={{display: 'flex', flexDirection: 'column', gap: 8}}>
                                    <DownloadLinks
                                        label={eventDownloadLabel(kind)}
                                        filter={kind ? {kind} : {}}
                                    />
                                    <div
                                        role='group'
                                        aria-labelledby='audit-inventory-layout-label'
                                        style={{display: 'inline-flex', gap: 8, alignItems: 'center', flexWrap: 'wrap'}}
                                    >
                                        <span
                                            id='audit-inventory-layout-label'
                                            style={mutedStyle}
                                        >{'Bot inventory CSV/PDF layout:'}</span>
                                        <button
                                            type='button'
                                            className={`btn btn-sm ${inventoryLayout === 'column' ? 'btn-primary' : 'btn-tertiary'}`}
                                            aria-pressed={inventoryLayout === 'column'}
                                            onClick={() => setInventoryLayout('column')}
                                        >{'Columns (one bot per column)'}</button>
                                        <button
                                            type='button'
                                            className={`btn btn-sm ${inventoryLayout === 'row' ? 'btn-primary' : 'btn-tertiary'}`}
                                            aria-pressed={inventoryLayout === 'row'}
                                            onClick={() => setInventoryLayout('row')}
                                        >{'Rows (one bot per row)'}</button>
                                    </div>
                                    <label
                                        htmlFor='audit-inventory-verbose'
                                        style={{...mutedStyle, fontWeight: 'normal'}}
                                    >
                                        <input
                                            id='audit-inventory-verbose'
                                            type='checkbox'
                                            checked={inventoryVerbose}
                                            onChange={(e) => setInventoryVerbose(e.target.checked)}
                                            style={{marginRight: 6}}
                                        />
                                        {'Include recommended-extra inventory columns'}
                                    </label>
                                    <DownloadLinks
                                        label='Every bot Request Hub created:'
                                        filter={{type: 'bot_inventory', layout: inventoryLayout, verbose: inventoryVerbose || undefined}}
                                        formats={['pdf', 'csv', 'json']}
                                        noun='inventory'
                                    />
                                    <span style={mutedStyle}>
                                        {'Bot forensics (ZIP of membership, drift and posts): open a bot request above.'}
                                    </span>
                                </div>
                            ) : null}
                            {directExport === false ? (
                                <span style={{display: 'inline-flex', gap: 8, alignItems: 'center', flexWrap: 'wrap'}}>
                                    <span style={mutedStyle}>{'Direct downloads are off. Another System Admin approves each export.'}</span>
                                    <button
                                        className='btn btn-tertiary btn-sm'
                                        onClick={() => {
                                            close();
                                            dispatch(openAuditExportRequestModal());
                                        }}
                                    >{'Request an export'}</button>
                                </span>
                            ) : null}
                        </div>

                        <table style={{width: '100%', borderCollapse: 'collapse', marginTop: 12, fontSize: 14}}>
                            <caption style={{captionSide: 'top', textAlign: 'left', ...mutedStyle}}>
                                {loading && rows.length === 0 ? 'Loading…' : `${total} ${total === 1 ? 'request' : 'requests'}`}
                            </caption>
                            <thead>
                                <tr>
                                    <th style={cellStyle}>{'Request'}</th>
                                    <th style={cellStyle}>{'Type'}</th>
                                    <th style={cellStyle}>{'Requester'}</th>
                                    <th style={cellStyle}>{'Status'}</th>
                                    <th style={cellStyle}>{'Last activity'}</th>
                                </tr>
                            </thead>
                            <tbody>
                                {rows.map((row) => (
                                    <tr key={row.request_id}>
                                        <td style={cellStyle}>
                                            <button
                                                style={linkButtonStyle}
                                                onClick={() => openDetail(row.request_id)}
                                            >{row.title || row.request_id}</button>
                                            <div style={{...mutedStyle, fontSize: 12}}>{row.request_id}</div>
                                        </td>
                                        <td style={cellStyle}>{row.kind_label}</td>
                                        <td style={cellStyle}>{row.requester_username ? `@${row.requester_username}` : row.requester_id}</td>
                                        <td style={cellStyle}>{row.status}</td>
                                        <td style={cellStyle}>
                                            {formatTime(row.updated_at)}
                                            <div style={{...mutedStyle, fontSize: 12}}>{EVENT_LABELS[row.last_event] ?? row.last_event}</div>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                        {!loading && rows.length === 0 && !error ? (
                            <p style={{marginTop: 12, ...mutedStyle}}>{'No requests match.'}</p>
                        ) : null}
                        {rows.length < total ? (
                            <div style={{textAlign: 'center', marginTop: 12}}>
                                <button
                                    className='btn btn-tertiary'
                                    disabled={loading}
                                    onClick={() => setPage((p) => p + 1)}
                                >{loading ? 'Loading…' : 'Load more'}</button>
                            </div>
                        ) : null}
                    </div>
                )}
            </div>
        </div>
    );
};
