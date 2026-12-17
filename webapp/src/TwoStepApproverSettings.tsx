import React, {useCallback, useEffect, useMemo, useRef, useState} from 'react';

import {readSiblingBoolOr, readSiblingSetting, siblingSettingId} from './adminConsoleSiblings';
import {getCSRFToken} from './client';

// Mode-gated System Console settings for bot/webhook two-step approval.
// TwoStepApproverMode is a master "require a separate security approver"
// toggle plus a User group / User Attribute (CPA) choice. SecurityApproverGroup
// and SecurityApproverAttribute only render for the matching pool; the system
// step is always System Admins (no setting).

const DEFAULT_SECURITY_GROUP = 'security-approvers';
const DEFAULT_SECURITY_ATTR = 'security_approver';

type Mode = 'attribute' | 'usergroup' | 'system_admin';

type Props = {
    id: string;
    label?: string;
    helpText?: React.ReactNode;
    value: string;
    disabled?: boolean;

    // string for this setting; boolean when defaulting the sibling
    // AllowCustomApproverGroups toggle on entry to user-group mode.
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

async function fetchGroups(): Promise<GroupOption[]> {
    try {
        const response = await fetch('/api/v4/groups?page=0&per_page=200&include_member_count=false', {
            credentials: 'same-origin',
            headers: mmHeaders(),
        });
        if (!response.ok) {
            return [];
        }
        const data = await response.json();
        if (!Array.isArray(data)) {
            return [];
        }
        return data.
            map((g: {id?: string; name?: string; display_name?: string; source?: string}) => ({
                id: (g.id || '').trim(),
                name: (g.name || '').trim(),
                display_name: (g.display_name || g.name || '').trim(),
                source: (g.source || '').trim() || 'custom',
            })).
            filter((g: GroupOption) => g.name !== '' && g.id !== '').
            sort((a: GroupOption, b: GroupOption) => a.display_name.localeCompare(b.display_name));
    } catch {
        return [];
    }
}

async function fetchGroupMembers(groupId: string): Promise<GroupMember[]> {
    try {
        const response = await fetch(`/api/v4/groups/${encodeURIComponent(groupId)}/members?page=0&per_page=200`, {
            credentials: 'same-origin',
            headers: mmHeaders(),
        });
        if (!response.ok) {
            return [];
        }
        const data = await response.json();
        const members = Array.isArray(data) ? data : data?.members;
        if (!Array.isArray(members)) {
            return [];
        }
        return members.
            map((u: GroupMember) => ({
                id: u.id,
                username: u.username || '',
                first_name: u.first_name,
                last_name: u.last_name,
            })).
            filter((u: GroupMember) => Boolean(u.id && u.username)).
            sort((a: GroupMember, b: GroupMember) => a.username.localeCompare(b.username));
    } catch {
        return [];
    }
}

async function searchUsers(term: string): Promise<UserHit[]> {
    const q = term.trim();
    if (q.length < 2) {
        return [];
    }
    try {
        const response = await fetch('/api/v4/users/search', {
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
        const response = await fetch(`/api/v4/groups/${encodeURIComponent(groupId)}/members`, {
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
        const response = await fetch(`/api/v4/groups/${encodeURIComponent(groupId)}/members`, {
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
        const response = await fetch('/api/v4/custom_profile_attributes/fields', {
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

    const selectMode = (next: Mode) => {
        commit(props, next);

        // Entering user-group mode defaults Allow custom approver groups on so
        // the plugin can auto-create the named security group. Only on the
        // transition, so the admin can still turn it off afterward.
        if (next === 'usergroup' && mode !== 'usergroup') {
            props.onChange(siblingSettingId(props.id, 'AllowCustomApproverGroups'), true);
            props.setSaveNeeded?.();
        }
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
                    onChange={(e) => selectMode(e.target.checked ? 'usergroup' : 'system_admin')}
                    style={{marginTop: 3}}
                />
                <span>
                    <strong>{'Require a separate security approver (two-step review)'}</strong>
                    <br/>
                    <span style={{opacity: 0.75, fontSize: 13}}>
                        {'On (recommended): a security approver signs off, then a System Admin. Off: one System Admin completes both steps — a setup backup, not for production.'}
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
                {'The second approval is always a System Admin, and must be a different person than the security approver — except in the backup mode, where one admin covers both steps.'}
            </p>
        </div>
    );
};

export const SecurityApproverGroupSetting: React.FC<Props> = (props) => {
    const {value, disabled} = props;
    const mode = normalizeMode(readSiblingSetting(props, 'TwoStepApproverMode'));

    // Schema default is true; treat an unset sibling as on so member editing
    // is available before the admin has ever toggled the setting.
    const allowCustom = readSiblingBoolOr(props, 'AllowCustomApproverGroups', true);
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
    const searchTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
    const searchSeq = useRef(0);
    const membersSeq = useRef(0);
    const listId = `${props.id}-group-options`;

    const reloadGroups = useCallback(async () => {
        const list = await fetchGroups();
        setGroups(list);
        setLoading(false);
        return list;
    }, []);

    useEffect(() => {
        setDraft((value || '').trim() || DEFAULT_SECURITY_GROUP);
    }, [value]);

    useEffect(() => {
        if (mode !== 'usergroup') {
            setLoading(false);
            return undefined;
        }
        let cancelled = false;
        setLoading(true);
        reloadGroups().then(() => {
            if (cancelled) {
                // Ignore late responses after unmount / mode change.
            }
        });
        return () => {
            cancelled = true;
        };
    }, [mode, reloadGroups]);

    const current = (value || '').trim() || DEFAULT_SECURITY_GROUP;
    const matched = useMemo(() => {
        const want = draft.trim().toLowerCase() || current.toLowerCase();
        return groups.find((g) =>
            g.name.toLowerCase() === want || g.display_name.toLowerCase() === want,
        );
    }, [groups, draft, current]);

    const isCustom = matched?.source === 'custom';
    const canEditMembers = Boolean(matched && isCustom && allowCustom && !disabled);

    const loadMembers = useCallback(async (groupId: string) => {
        const seq = ++membersSeq.current;
        setMembersLoading(true);
        setMembersError('');
        const list = await fetchGroupMembers(groupId);
        if (seq !== membersSeq.current) {
            return;
        }
        setMembers(list);
        setMembersLoading(false);
    }, []);

    useEffect(() => {
        if (mode !== 'usergroup' || !matched?.id) {
            membersSeq.current += 1;
            setMembers([]);
            setMembersLoading(false);
            return;
        }
        loadMembers(matched.id);
    }, [mode, matched?.id, loadMembers]);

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
        if (term.trim().length < 2) {
            searchSeq.current += 1;
            setUserHits([]);
            setUserSearching(false);
            return;
        }
        setUserSearching(true);
        const seq = ++searchSeq.current;
        searchTimer.current = setTimeout(() => {
            searchUsers(term).then((hits) => {
                if (seq !== searchSeq.current) {
                    return;
                }
                setUserHits(hits.filter((h) => !members.some((m) => m.id === h.id)));
                setUserSearching(false);
            });
        }, 250);
    };

    const addUser = async (user: UserHit) => {
        if (!matched?.id || memberBusy) {
            return;
        }
        setMemberBusy(true);
        setMembersError('');
        const err = await addGroupMembers(matched.id, [user.id]);
        if (err) {
            setMembersError(err);
            setMemberBusy(false);
            return;
        }
        setUserQuery('');
        setUserHits([]);
        await loadMembers(matched.id);
        setMemberBusy(false);
    };

    const removeUser = async (userId: string) => {
        if (!matched?.id || memberBusy) {
            return;
        }
        setMemberBusy(true);
        setMembersError('');
        const err = await removeGroupMembers(matched.id, [userId]);
        if (err) {
            setMembersError(err);
            setMemberBusy(false);
            return;
        }
        await loadMembers(matched.id);
        setMemberBusy(false);
    };

    return (
        <div>
            <div style={{display: 'flex', flexDirection: 'column', gap: 8}}>
                <input
                    className='form-control'
                    list={listId}
                    disabled={disabled || loading}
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
                    disabled={disabled || loading || groups.length === 0}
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
                    {isCustom && !allowCustom && (
                        <p
                            className='help-text'
                            style={{marginTop: 0}}
                        >
                            {'Turn on Allow custom approver groups to use this custom group as the security pool and manage its members here.'}
                        </p>
                    )}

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
                                disabled={memberBusy}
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
                    {allowCustom ?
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
