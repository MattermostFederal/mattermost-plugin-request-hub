import React, {useCallback, useEffect, useMemo, useRef, useState} from 'react';

import {readSavedSiblingBoolOr, readSiblingBoolOr, readSiblingSetting} from './adminConsoleSiblings';
import {getCSRFToken} from './client';
import {siteURL} from './sitePath';

// Mode-gated System Console settings for bot/webhook two-step approval.
// TwoStepApproverMode is a master "require a separate security approver"
// toggle plus a User group / User Attribute (CPA) choice. SecurityApproverGroup
// and SecurityApproverAttribute only render for the matching pool; the system
// step is always System Admins (no setting).

const DEFAULT_SECURITY_GROUP = 'security-approvers';
const DEFAULT_SECURITY_ATTR = 'security_approver';

// Matches server model.GroupNameMaxLength.
const GROUP_NAME_MAX_LENGTH = 64;

// slugifyGroupName mirrors server slugifyGroupName: lowercased, spaces/dashes
// collapsed, invalid chars dropped, capped to GROUP_NAME_MAX_LENGTH.
function slugifyGroupName(name: string): string {
    let out = '';
    let prevDash = false;
    for (const ch of name.trim().toLowerCase()) {
        if ((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch === '.' || ch === '_') {
            out += ch;
            prevDash = false;
        } else if (ch === '-' || ch === ' ') {
            if (out.length > 0 && !prevDash) {
                out += '-';
                prevDash = true;
            }
        }
    }
    let slug = out.replace(/-+$/, '');
    if (slug.length > GROUP_NAME_MAX_LENGTH) {
        slug = slug.slice(0, GROUP_NAME_MAX_LENGTH).replace(/-+$/, '');
    }
    return slug;
}

type Mode = 'attribute' | 'usergroup' | 'system_admin';

type Props = {
    id: string;
    label?: string;
    helpText?: React.ReactNode;
    value: string;
    disabled?: boolean;

    onChange: (id: string, value: string | boolean) => void;
    setSaveNeeded?: () => void;
    config?: Record<string, unknown>;
    currentState?: Record<string, unknown>;
};

type GroupOption = {
    id: string;
    name: string;
    display_name: string;
    source: string;
};

type GroupMember = {
    id: string;
    username: string;
    first_name?: string;
    last_name?: string;
};

type UserHit = {
    id: string;
    username: string;
    first_name?: string;
    last_name?: string;
};

type AttrOption = {
    name: string;
    display_name?: string;
};

function mmHeaders(json = false): HeadersInit {
    const headers: Record<string, string> = {
        'X-Requested-With': 'XMLHttpRequest',
        'X-CSRF-Token': getCSRFToken(),
    };
    if (json) {
        headers['Content-Type'] = 'application/json';
    }
    return headers;
}

function memberLabel(u: {username: string; first_name?: string; last_name?: string}): string {
    const full = [u.first_name, u.last_name].filter(Boolean).join(' ').trim();
    return full ? `${full} (@${u.username})` : `@${u.username}`;
}

function normalizeMode(raw: string): Mode {
    switch ((raw || '').toLowerCase().trim()) {
    case 'usergroup':
    case 'group':
    case 'groups':
    case 'user_group':
    case 'user-group':
        return 'usergroup';
    case 'system_admin':
    case 'system-admin':
    case 'sysadmin':
    case 'admin':
        return 'system_admin';
    case 'attribute':
    case 'abac':
    case 'cpa':
    case 'user_attribute':
    case 'user-attribute':
        return 'attribute';
    default:
        // Empty / unknown: keep attribute for installs that never saved a
        // mode. Fresh installs get usergroup from the schema default.
        return 'attribute';
    }
}

function mapGroup(g: {id?: string; name?: string; display_name?: string; source?: string}): GroupOption | null {
    const id = (g.id || '').trim();
    const name = (g.name || '').trim();
    if (!id || !name) {
        return null;
    }
    return {
        id,
        name,
        display_name: (g.display_name || g.name || '').trim(),
        source: (g.source || '').trim() || 'custom',
    };
}

async function fetchGroupsPage(page: number, perPage: number): Promise<GroupOption[] | null> {
    const response = await fetch(
        siteURL(`/api/v4/groups?page=${page}&per_page=${perPage}&include_member_count=false`),
        {
            credentials: 'same-origin',
            headers: mmHeaders(),
        },
    );
    if (!response.ok) {
        return null;
    }
    const data = await response.json();
    if (!Array.isArray(data)) {
        return null;
    }
    return data.map(mapGroup).filter((g): g is GroupOption => g !== null);
}

async function fetchGroups(): Promise<GroupOption[]> {
    const perPage = 200;
    const maxPages = 20;
    const all: GroupOption[] = [];
    const load = async (page: number): Promise<void> => {
        const batch = await fetchGroupsPage(page, perPage);
        if (!batch) {
            return;
        }
        all.push(...batch);
        if (batch.length >= perPage && page + 1 < maxPages) {
            await load(page + 1);
        }
    };
    try {
        await load(0);
    } catch {
        // Keep whatever pages loaded before the failure.
    }
    return all.sort((a, b) => a.display_name.localeCompare(b.display_name));
}

type GroupMembersResult = {
    members: GroupMember[];
    error?: string;
};

async function fetchGroupMembersPage(groupId: string, page: number, perPage: number): Promise<GroupMembersResult> {
    try {
        const response = await fetch(
            siteURL(`/api/v4/groups/${encodeURIComponent(groupId)}/members?page=${page}&per_page=${perPage}`),
            {
                credentials: 'same-origin',
                headers: mmHeaders(),
            },
        );
        if (!response.ok) {
            return {members: [], error: `Could not load members (${response.status})`};
        }
        const data = await response.json();
        const batch = Array.isArray(data) ? data : data?.members;
        if (!Array.isArray(batch)) {
            return {members: [], error: 'Could not load members'};
        }
        const members = (batch as GroupMember[]).
            filter((u) => Boolean(u?.id && u.username)).
            map((u) => ({
                id: u.id,
                username: u.username || '',
                first_name: u.first_name,
                last_name: u.last_name,
            }));
        return {members};
    } catch {
        return {members: [], error: 'Could not load members'};
    }
}

async function fetchGroupMembers(groupId: string): Promise<GroupMembersResult> {
    const perPage = 200;
    const maxPages = 20;
    const all: GroupMember[] = [];
    const load = async (page: number): Promise<GroupMembersResult> => {
        if (page >= maxPages) {
            all.sort((a, b) => a.username.localeCompare(b.username));
            return {members: all};
        }
        const result = await fetchGroupMembersPage(groupId, page, perPage);
        if (result.error) {
            return result;
        }
        all.push(...result.members);
        if (result.members.length < perPage) {
            all.sort((a, b) => a.username.localeCompare(b.username));
            return {members: all};
        }
        return load(page + 1);
    };
    return load(0);
}

async function searchUsers(term: string): Promise<UserHit[]> {
    const q = term.trim();
    if (q.length < 2) {
        return [];
    }
    try {
        const response = await fetch(siteURL('/api/v4/users/search'), {
            method: 'POST',
            credentials: 'same-origin',
            headers: mmHeaders(true),
            body: JSON.stringify({term: q, allow_inactive: false, limit: 20}),
        });
        if (!response.ok) {
            return [];
        }
        const data = await response.json();
        if (!Array.isArray(data)) {
            return [];
        }
        return data.
            map((u: UserHit) => ({
                id: u.id,
                username: u.username || '',
                first_name: u.first_name,
                last_name: u.last_name,
            })).
            filter((u: UserHit) => Boolean(u.id && u.username));
    } catch {
        return [];
    }
}

async function addGroupMembers(groupId: string, userIds: string[]): Promise<string | null> {
    try {
        const response = await fetch(siteURL(`/api/v4/groups/${encodeURIComponent(groupId)}/members`), {
            method: 'POST',
            credentials: 'same-origin',
            headers: mmHeaders(true),
            body: JSON.stringify({user_ids: userIds}),
        });
        if (!response.ok) {
            const body = await response.json().catch(() => ({}));
            return (body as {message?: string}).message || `Failed to add member (${response.status})`;
        }
        return null;
    } catch {
        return 'Failed to add member';
    }
}

async function removeGroupMembers(groupId: string, userIds: string[]): Promise<string | null> {
    try {
        const response = await fetch(siteURL(`/api/v4/groups/${encodeURIComponent(groupId)}/members`), {
            method: 'DELETE',
            credentials: 'same-origin',
            headers: mmHeaders(true),
            body: JSON.stringify({user_ids: userIds}),
        });
        if (!response.ok) {
            const body = await response.json().catch(() => ({}));
            return (body as {message?: string}).message || `Failed to remove member (${response.status})`;
        }
        return null;
    } catch {
        return 'Failed to remove member';
    }
}

async function fetchAttributeFields(): Promise<AttrOption[]> {
    try {
        const response = await fetch(siteURL('/api/v4/custom_profile_attributes/fields'), {
            credentials: 'same-origin',
            headers: {'X-Requested-With': 'XMLHttpRequest'},
        });
        if (!response.ok) {
            return [];
        }
        const data = await response.json();
        if (!Array.isArray(data)) {
            return [];
        }
        return data.
            map((f: {name?: string; attrs?: {name?: string}; display_name?: string; label?: string}) => {
                const name = (f.name || f.attrs?.name || '').trim();
                return {
                    name,
                    display_name: (f.display_name || f.label || name).trim(),
                };
            }).
            filter((f: AttrOption) => f.name !== '').
            sort((a: AttrOption, b: AttrOption) => (a.display_name || a.name).localeCompare(b.display_name || b.name));
    } catch {
        return [];
    }
}

function commit(props: Props, next: string) {
    props.onChange(props.id, next);
    props.setSaveNeeded?.();
}

export const TwoStepApproverModeSetting: React.FC<Props> = (props) => {
    const {value, disabled} = props;
    const mode = normalizeMode(value);
    const twoStepOn = mode !== 'system_admin';

    // Remember the last attribute/usergroup choice so turning two-step back on
    // restores it instead of always jumping to usergroup.
    const lastPoolMode = useRef<Mode>(mode === 'system_admin' ? 'usergroup' : mode);
    useEffect(() => {
        if (mode === 'usergroup' || mode === 'attribute') {
            lastPoolMode.current = mode;
        }
    }, [mode]);

    const selectMode = (next: Mode) => {
        commit(props, next);
    };

    const labelStyle: React.CSSProperties = {
        display: 'flex',
        alignItems: 'flex-start',
        gap: 8,
        fontWeight: 'normal',
        cursor: disabled ? 'default' : 'pointer',
    };

    return (
        <div>
            <label style={{...labelStyle, marginBottom: twoStepOn ? 10 : 0}}>
                <input
                    type='checkbox'
                    checked={twoStepOn}
                    disabled={disabled}
                    onChange={(e) => selectMode(e.target.checked ? lastPoolMode.current : 'system_admin')}
                    style={{marginTop: 3}}
                />
                <span>
                    <strong>{'Require a separate security approver (two-step review)'}</strong>
                    <br/>
                    <span style={{opacity: 0.75, fontSize: 13}}>
                        {'On (recommended): a security approver signs off, then a System Admin. Off: one System Admin completes both steps - a setup backup, not for production.'}
                    </span>
                </span>
            </label>

            {twoStepOn ? (
                <fieldset style={{border: 'none', margin: 0, padding: '0 0 0 24px'}}>
                    <legend style={{fontSize: 13, fontWeight: 600, opacity: 0.8, padding: 0, border: 'none', marginBottom: 6}}>
                        {'Security approver pool'}
                    </legend>
                    <div
                        role='radiogroup'
                        aria-label='Security approver pool'
                        style={{display: 'flex', flexDirection: 'column', gap: 8}}
                    >
                        <label style={labelStyle}>
                            <input
                                type='radio'
                                name={`${props.id}-pool`}
                                checked={mode === 'usergroup'}
                                disabled={disabled}
                                onChange={() => selectMode('usergroup')}
                                style={{marginTop: 3}}
                            />
                            <span>
                                <strong>{'User group'}</strong>
                                <br/>
                                <span style={{opacity: 0.75, fontSize: 13}}>
                                    {'Members of a Mattermost user group (LDAP, synced, or a custom group). Default for new installs.'}
                                </span>
                            </span>
                        </label>
                        <label style={labelStyle}>
                            <input
                                type='radio'
                                name={`${props.id}-pool`}
                                checked={mode === 'attribute'}
                                disabled={disabled}
                                onChange={() => selectMode('attribute')}
                                style={{marginTop: 3}}
                            />
                            <span>
                                <strong>{'User Attribute (CPA)'}</strong>
                                <br/>
                                <span style={{opacity: 0.75, fontSize: 13}}>
                                    {'Holders of a Custom Profile Attribute. Use when you manage approvers by attribute rather than by group.'}
                                </span>
                            </span>
                        </label>
                    </div>
                </fieldset>
            ) : null}

            <p
                className='help-text'
                style={{marginTop: 10}}
            >
                {'The second approval is always a System Admin, and must be a different person than the security approver - except in the backup mode, where one admin covers both steps.'}
            </p>
        </div>
    );
};

export const SecurityApproverGroupSetting: React.FC<Props> = (props) => {
    const {value, disabled} = props;
    const mode = normalizeMode(readSiblingSetting(props, 'TwoStepApproverMode'));

    // Live value drives messaging about turning the toggle on; membership
    // edits require the saved (persisted) value so unsaved flips do not unlock
    // add/remove before Save.
    const allowCustomLive = readSiblingBoolOr(props, 'AllowCustomApproverGroups', false);
    const allowCustomSaved = readSavedSiblingBoolOr(props, 'AllowCustomApproverGroups', false);
    const [groups, setGroups] = useState<GroupOption[]>([]);
    const [loading, setLoading] = useState(true);
    const [draft, setDraft] = useState((value || '').trim() || DEFAULT_SECURITY_GROUP);
    const [members, setMembers] = useState<GroupMember[]>([]);
    const [membersLoading, setMembersLoading] = useState(false);
    const [membersError, setMembersError] = useState('');
    const [userQuery, setUserQuery] = useState('');
    const [userHits, setUserHits] = useState<UserHit[]>([]);
    const [userSearching, setUserSearching] = useState(false);
    const [memberBusy, setMemberBusy] = useState(false);
    const memberBusyRef = useRef(false);
    const searchTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
    const searchSeq = useRef(0);
    const membersSeq = useRef(0);
    const groupsSeq = useRef(0);
    const membersRef = useRef<GroupMember[]>([]);
    membersRef.current = members;

    // Track the selected group id for mutation refresh so a mid-flight
    // selection change does not apply add/remove results to the wrong group.
    const selectedGroupIdRef = useRef<string | undefined>(undefined);
    const listId = `${props.id}-group-options`;

    const reloadGroups = useCallback(async (seq: number) => {
        const list = await fetchGroups();

        // Drop stale catalog responses when a newer reload started.
        if (seq !== groupsSeq.current) {
            return list;
        }
        setGroups(list);
        return list;
    }, []);

    useEffect(() => {
        setDraft((value || '').trim() || DEFAULT_SECURITY_GROUP);
    }, [value]);

    // Reload after Save: Mattermost 11.3 keeps this component mounted, so
    // value / allowCustomSaved changing means the catalog may have a new
    // custom group to resolve and edit.
    useEffect(() => {
        if (mode !== 'usergroup') {
            setLoading(false);
            return undefined;
        }
        let cancelled = false;
        const seq = ++groupsSeq.current;
        setLoading(true);
        reloadGroups(seq).then(() => {
            if (!cancelled && seq === groupsSeq.current) {
                setLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [mode, reloadGroups, value, allowCustomSaved]);

    const current = (value || '').trim() || DEFAULT_SECURITY_GROUP;

    // Prefer exact handle (name) or the slugified Name custom groups get on
    // create (same as server lookupApproverGroup). Custom groups match Name
    // only so a DisplayName lookalike cannot become the member-editor target.
    // LDAP/synced groups may still resolve by display_name when no name matches.
    const matched = useMemo(() => {
        const want = draft.trim().toLowerCase() || current.toLowerCase();
        const wantSlug = slugifyGroupName(want);
        const byName = groups.find((g) => {
            const name = g.name.toLowerCase();
            return name === want || name === wantSlug;
        });
        if (byName) {
            return byName;
        }
        return groups.find((g) => g.source !== 'custom' && g.display_name.toLowerCase() === want);
    }, [groups, draft, current]);

    selectedGroupIdRef.current = matched?.id;

    const isCustom = matched?.source === 'custom';
    const canEditMembers = Boolean(matched && isCustom && allowCustomSaved && !disabled);

    const loadMembers = useCallback(async (groupId: string) => {
        const seq = ++membersSeq.current;
        setMembersLoading(true);
        setMembersError('');
        const result = await fetchGroupMembers(groupId);

        // Drop stale responses: a newer load started, or the selected group changed.
        if (seq !== membersSeq.current || selectedGroupIdRef.current !== groupId) {
            return;
        }
        if (result.error) {
            setMembers([]);
            setMembersError(result.error);
            setMembersLoading(false);
            return;
        }
        setMembers(result.members);
        setMembersLoading(false);
    }, []);

    useEffect(() => {
        if (mode !== 'usergroup' || !matched?.id) {
            membersSeq.current += 1;
            setMembers([]);
            setMembersLoading(false);
            setMembersError('');
            return;
        }
        loadMembers(matched.id);
    }, [mode, matched?.id, loadMembers]);

    // Drop stale hits when the selected group changes; results were filtered
    // against the previous group's membership.
    useEffect(() => {
        if (searchTimer.current) {
            clearTimeout(searchTimer.current);
            searchTimer.current = null;
        }
        searchSeq.current += 1;
        setUserQuery('');
        setUserHits([]);
        setUserSearching(false);
    }, [matched?.id]);

    useEffect(() => () => {
        if (searchTimer.current) {
            clearTimeout(searchTimer.current);
        }
    }, []);

    if (mode !== 'usergroup') {
        return null;
    }

    const applyGroupName = (next: string) => {
        const cleaned = next.trim().replace(/^@/, '') || DEFAULT_SECURITY_GROUP;
        setDraft(cleaned);
        if (cleaned === current) {
            return;
        }
        commit(props, cleaned);
    };

    const onUserQueryChange = (term: string) => {
        setUserQuery(term);
        if (searchTimer.current) {
            clearTimeout(searchTimer.current);
        }

        // Members list for the newly selected group is still loading; searching
        // against the previous group's members would hide eligible users.
        if (membersLoading || term.trim().length < 2) {
            searchSeq.current += 1;
            setUserHits([]);
            setUserSearching(false);
            return;
        }
        setUserSearching(true);
        const seq = ++searchSeq.current;
        const groupId = selectedGroupIdRef.current;
        searchTimer.current = setTimeout(() => {
            searchUsers(term).then((hits) => {
                if (seq !== searchSeq.current || selectedGroupIdRef.current !== groupId) {
                    return;
                }
                setUserHits(hits.filter((h) => !membersRef.current.some((m) => m.id === h.id)));
                setUserSearching(false);
            });
        }, 250);
    };

    const setBusy = (busy: boolean) => {
        memberBusyRef.current = busy;
        setMemberBusy(busy);
    };

    const addUser = async (user: UserHit) => {
        const groupId = matched?.id;
        if (!groupId || memberBusyRef.current) {
            return;
        }
        setBusy(true);
        setMembersError('');
        const err = await addGroupMembers(groupId, [user.id]);
        if (err) {
            setMembersError(err);
            setBusy(false);
            return;
        }
        setUserQuery('');
        setUserHits([]);
        if (selectedGroupIdRef.current !== groupId) {
            setBusy(false);
            return;
        }
        await loadMembers(groupId);
        setBusy(false);
    };

    const removeUser = async (userId: string) => {
        const groupId = matched?.id;
        if (!groupId || memberBusyRef.current) {
            return;
        }
        setBusy(true);
        setMembersError('');
        const err = await removeGroupMembers(groupId, [userId]);
        if (err) {
            setMembersError(err);
            setBusy(false);
            return;
        }
        if (selectedGroupIdRef.current !== groupId) {
            setBusy(false);
            return;
        }
        await loadMembers(groupId);
        setBusy(false);
    };

    return (
        <div>
            <div style={{display: 'flex', flexDirection: 'column', gap: 8}}>
                <input
                    className='form-control'
                    list={listId}
                    disabled={disabled}
                    value={draft}
                    onChange={(e) => setDraft(e.target.value)}
                    onBlur={() => applyGroupName(draft)}
                    onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                            e.preventDefault();
                            applyGroupName(draft);
                        }
                    }}
                    placeholder={DEFAULT_SECURITY_GROUP}
                    aria-label='Security approver user group'
                    required={true}
                    autoComplete='off'
                />
                <datalist id={listId}>
                    {groups.map((g) => (
                        <option
                            key={g.id}
                            value={g.name}
                            label={g.display_name === g.name ? `${g.name} · ${g.source}` : `${g.display_name} (${g.name}) · ${g.source}`}
                        />
                    ))}
                </datalist>
                <select
                    className='form-control'
                    disabled={disabled}
                    value={matched?.name || ''}
                    onChange={(e) => {
                        if (e.target.value) {
                            applyGroupName(e.target.value);
                        }
                    }}
                    aria-label='Select existing user group'
                >
                    <option value=''>
                        {loading ? 'Loading groups…' : 'Or select an existing group…'}
                    </option>
                    {groups.map((g) => (
                        <option
                            key={`select-${g.id}`}
                            value={g.name}
                        >
                            {g.display_name === g.name ? g.name : `${g.display_name} (${g.name})`}
                            {` · ${g.source}`}
                        </option>
                    ))}
                </select>
            </div>

            {!loading && groups.length === 0 && (
                <p className='help-text'>
                    {`No groups found yet. Type a name (default "${DEFAULT_SECURITY_GROUP}"); with custom groups allowed, the plugin creates it on save if it does not exist.`}
                </p>
            )}

            {matched ? (
                <div style={{marginTop: 14, paddingTop: 12, borderTop: '1px solid rgba(0,0,0,0.08)'}}>
                    <div style={{fontWeight: 600, marginBottom: 6}}>
                        {'Group members'}
                        <span style={{fontWeight: 400, opacity: 0.7, marginLeft: 8, fontSize: 13}}>
                            {`${matched.display_name} · ${matched.source}`}
                        </span>
                    </div>

                    {!isCustom && (
                        <p
                            className='help-text'
                            style={{marginTop: 0}}
                        >
                            {'Membership for LDAP/plugin-synced groups is managed outside this console. Listed below for reference.'}
                        </p>
                    )}
                    {isCustom && !allowCustomSaved && (
                        <p
                            className='help-text'
                            style={{marginTop: 0}}
                        >
                            {allowCustomLive ?
                                'Save plugin settings to apply Allow custom approver groups, then manage members here.' :
                                'Turn on Allow custom approver groups and save to use this custom group as the security pool and manage its members here.'}
                        </p>
                    )}
                    {canEditMembers ? (
                        <p
                            className='help-text'
                            style={{marginTop: 0}}
                        >
                            {'Member changes apply immediately; they do not wait for Save on this page.'}
                        </p>
                    ) : null}

                    {(() => {
                        if (membersLoading) {
                            return <p className='help-text'>{'Loading members…'}</p>;
                        }
                        if (members.length === 0) {
                            return (
                                <p
                                    className='help-text'
                                    style={{marginTop: 0}}
                                >
                                    {canEditMembers ? 'No members yet. Search below to add security approvers.' : 'No members found.'}
                                </p>
                            );
                        }
                        return (
                            <ul style={{listStyle: 'none', margin: '0 0 10px', padding: 0}}>
                                {members.map((m) => (
                                    <li
                                        key={m.id}
                                        style={{
                                            display: 'flex',
                                            alignItems: 'center',
                                            justifyContent: 'space-between',
                                            gap: 8,
                                            padding: '4px 0',
                                            borderBottom: '1px solid rgba(0,0,0,0.04)',
                                        }}
                                    >
                                        <span>{memberLabel(m)}</span>
                                        {canEditMembers ? (
                                            <button
                                                type='button'
                                                className='btn btn-link'
                                                disabled={memberBusy}
                                                onClick={() => removeUser(m.id)}
                                                style={{padding: 0, fontSize: 13}}
                                            >
                                                {'Remove'}
                                            </button>
                                        ) : null}
                                    </li>
                                ))}
                            </ul>
                        );
                    })()}

                    {canEditMembers ? (
                        <div>
                            <label style={{display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4}}>
                                {'Add user to group'}
                            </label>
                            <input
                                className='form-control'
                                disabled={memberBusy || membersLoading}
                                value={userQuery}
                                onChange={(e) => onUserQueryChange(e.target.value)}
                                placeholder='Search by username or name'
                                aria-label='Search users to add to security approver group'
                                autoComplete='off'
                            />
                            {userSearching && (
                                <p
                                    className='help-text'
                                    style={{marginTop: 4}}
                                >
                                    {'Searching…'}
                                </p>
                            )}
                            {userHits.length > 0 && (
                                <ul style={{listStyle: 'none', margin: '6px 0 0', padding: 0, border: '1px solid rgba(0,0,0,0.1)', borderRadius: 4}}>
                                    {userHits.map((u) => (
                                        <li key={u.id}>
                                            <button
                                                type='button'
                                                disabled={memberBusy}
                                                onClick={() => addUser(u)}
                                                style={{
                                                    display: 'block',
                                                    width: '100%',
                                                    textAlign: 'left',
                                                    padding: '8px 10px',
                                                    border: 'none',
                                                    background: 'transparent',
                                                    cursor: 'pointer',
                                                }}
                                            >
                                                {memberLabel(u)}
                                            </button>
                                        </li>
                                    ))}
                                </ul>
                            )}
                        </div>
                    ) : null}

                    {membersError ? (
                        <p
                            className='help-text'
                            style={{color: 'var(--error-text, #d24b4e)', marginTop: 8}}
                        >
                            {membersError}
                        </p>
                    ) : null}
                </div>
            ) : (
                <p
                    className='help-text'
                    style={{marginTop: 10}}
                >
                    {allowCustomLive || allowCustomSaved ?
                        'No matching group yet. Save plugin settings to create this custom group, then add members here.' :
                        'No matching group yet. Create an LDAP/plugin-synced group with this name, or turn on Allow custom approver groups.'}
                </p>
            )}
        </div>
    );
};

export const SecurityApproverAttributeSetting: React.FC<Props> = (props) => {
    const {value, disabled} = props;
    const mode = normalizeMode(readSiblingSetting(props, 'TwoStepApproverMode'));
    const [fields, setFields] = useState<AttrOption[]>([]);
    const [loading, setLoading] = useState(true);

    useEffect(() => {
        if (mode !== 'attribute') {
            setLoading(false);
            return undefined;
        }
        let cancelled = false;
        fetchAttributeFields().then((list) => {
            if (!cancelled) {
                setFields(list);
                setLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [mode]);

    const current = (value || '').trim() || DEFAULT_SECURITY_ATTR;
    const options = useMemo(() => {
        if (fields.some((f) => f.name === current)) {
            return fields;
        }
        return [{name: current, display_name: `${current} (not created yet)`}, ...fields];
    }, [fields, current]);

    if (mode !== 'attribute') {
        return null;
    }

    return (
        <div>
            <select
                className='form-control'
                disabled={disabled || loading}
                value={current}
                onChange={(e) => commit(props, e.target.value)}
                aria-label='Security approver attribute'
                required={true}
            >
                {options.map((f) => (
                    <option
                        key={f.name}
                        value={f.name}
                    >
                        {f.display_name && f.display_name !== f.name ? `${f.display_name} (${f.name})` : f.name}
                    </option>
                ))}
            </select>
            {!loading && fields.length === 0 && (
                <p className='help-text'>
                    {`No user attributes found yet. The default "${DEFAULT_SECURITY_ATTR}" is kept until you create that attribute (or pick another after it exists).`}
                </p>
            )}
        </div>
    );
};
