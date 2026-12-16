import React, {useEffect, useMemo, useState} from 'react';

import {readSiblingSetting, siblingSettingId} from './adminConsoleSiblings';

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
    name: string;
    display_name: string;
    source: string;
};

type AttrOption = {
    name: string;
    display_name?: string;
};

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
        const response = await fetch('/api/v4/groups?page=0&per_page=200', {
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
            map((g: {name?: string; display_name?: string; source?: string}) => ({
                name: (g.name || '').trim(),
                display_name: (g.display_name || g.name || '').trim(),
                source: (g.source || '').trim() || 'custom',
            })).
            filter((g: GroupOption) => g.name !== '').
            sort((a: GroupOption, b: GroupOption) => a.display_name.localeCompare(b.display_name));
    } catch {
        return [];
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
    const [groups, setGroups] = useState<GroupOption[]>([]);
    const [loading, setLoading] = useState(true);

    useEffect(() => {
        if (mode !== 'usergroup') {
            setLoading(false);
            return undefined;
        }
        let cancelled = false;
        fetchGroups().then((list) => {
            if (!cancelled) {
                setGroups(list);
                setLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [mode]);

    const current = (value || '').trim() || DEFAULT_SECURITY_GROUP;
    const options = useMemo(() => {
        if (groups.some((g) => g.name === current || g.display_name.toLowerCase() === current.toLowerCase())) {
            return groups;
        }
        return [{name: current, display_name: `${current} (not created yet)`, source: 'pending'}, ...groups];
    }, [groups, current]);

    if (mode !== 'usergroup') {
        return null;
    }

    return (
        <div>
            <select
                className='form-control'
                disabled={disabled || loading}
                value={current}
                onChange={(e) => commit(props, e.target.value)}
                aria-label='Security approver user group'
                required={true}
            >
                {options.map((g) => (
                    <option
                        key={`${g.source}:${g.name}`}
                        value={g.name}
                    >
                        {g.display_name === g.name ? g.name : `${g.display_name} (${g.name})`}
                        {g.source && g.source !== 'pending' ? ` · ${g.source}` : ''}
                    </option>
                ))}
            </select>
            {!loading && groups.length === 0 && (
                <p className='help-text'>
                    {`No groups found yet. The default "${DEFAULT_SECURITY_GROUP}" is kept until you create that group (or pick another after it exists).`}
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
