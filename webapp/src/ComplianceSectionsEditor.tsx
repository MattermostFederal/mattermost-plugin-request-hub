import manifest from 'manifest';
import React, {useEffect, useMemo, useState} from 'react';

import {readSiblingSetting} from './ApprovalChannelPicker';

// ComplianceSectionsEditor: System Console custom setting for
// BotComplianceSections. Title + body rows with + Add section. Only
// interactive when BotComplianceEnabled is on (sibling bool). Empty value
// shows the built-in default pack so admins see what requesters get.

type Props = {
    id: string;
    label?: string;
    value: string;
    disabled?: boolean;
    onChange: (id: string, value: string) => void;
    setSaveNeeded?: () => void;
    config?: Record<string, unknown>;
    currentState?: Record<string, unknown>;
};

export type ComplianceSectionRow = {
    id: string;
    title: string;
    text: string;
    required: boolean;
};

const MAX_SECTIONS = 15;

/** Built-in pack — keep in sync with server defaultBotComplianceSections(). */
export const DEFAULT_COMPLIANCE_SECTIONS: ComplianceSectionRow[] = [
    {
        id: 'authorized_use',
        title: 'Authorized use only',
        text: 'You will not use this bot, its access tokens, or any associated webhooks for unauthorized, abusive, harmful, deceptive, or illegal activity.',
        required: true,
    },
    {
        id: 'responsibility',
        title: 'Responsibility',
        text: 'You are responsible for all actions taken with this bot account, including posts, API calls, file access, and webhook traffic, whether performed by you or by systems you connect to the bot.',
        required: true,
    },
    {
        id: 'credentials',
        title: 'Credentials',
        text: 'You will protect tokens and webhook URLs, store them in an approved secrets manager where required, and revoke or rotate them if they may have been exposed. Delivery DMs that contain secrets may auto-delete; save secrets before they disappear.',
        required: true,
    },
    {
        id: 'least_privilege',
        title: 'Least privilege',
        text: 'The bot remains a regular Mattermost user (not Team Admin or System Admin). You will not attempt to escalate the bot\'s role outside approved organizational process.',
        required: true,
    },
    {
        id: 'audit_and_review',
        title: 'Audit and review',
        text: 'Activity may be audited. Request Hub may retain declaration fields, compliance acceptance, and related history. Misuse may result in revocation of access and other actions under organizational policy.',
        required: true,
    },
    {
        id: 'accuracy',
        title: 'Accuracy',
        text: 'The purpose, hosting, architecture, and integration details you declare are accurate to the best of your knowledge.',
        required: true,
    },
];

export function parseComplianceSections(raw: string): ComplianceSectionRow[] {
    if (!raw || !raw.trim()) {
        return [];
    }
    try {
        const parsed = JSON.parse(raw);
        if (!Array.isArray(parsed)) {
            return [];
        }
        const out: ComplianceSectionRow[] = [];
        for (const entry of parsed) {
            if (!entry || typeof entry !== 'object') {
                continue;
            }
            const e = entry as Record<string, unknown>;
            const title = typeof e.title === 'string' ? e.title : '';
            const text = typeof e.text === 'string' ? e.text : '';
            if (!title.trim() && !text.trim()) {
                continue;
            }
            out.push({
                id: typeof e.id === 'string' && e.id.trim() ? e.id.trim() : slugSectionID(title, out.length),
                title,
                text,
                required: e.required !== false,
            });
        }
        return out;
    } catch {
        return [];
    }
}

export function serializeComplianceSections(rows: ComplianceSectionRow[]): string {
    const cleaned = rows.
        map((r) => ({
            id: (r.id || slugSectionID(r.title, 0)).trim(),
            title: r.title.trim(),
            text: r.text.trim(),
            required: true,
        })).
        filter((r) => r.title || r.text);
    return JSON.stringify(cleaned);
}

export function slugSectionID(title: string, index: number): string {
    const slug = title.
        toLowerCase().
        trim().
        replace(/[^a-z0-9]+/g, '_').
        replace(/^_+|_+$/g, '').
        slice(0, 40);
    return slug || `section_${index + 1}`;
}

function readSiblingBool(props: Pick<Props, 'config' | 'currentState'>, key: string): boolean {
    const pluginID = manifest.id;
    const readFrom = (source?: Record<string, unknown>): boolean | undefined => {
        if (!source) {
            return undefined;
        }
        const plugins = (source.PluginSettings as {Plugins?: Record<string, Record<string, unknown>>} | undefined)?.Plugins;
        const pluginCfg = plugins?.[pluginID];
        if (!pluginCfg) {
            return undefined;
        }
        const v = pluginCfg[key] ?? pluginCfg[key.toLowerCase()];
        if (typeof v === 'boolean') {
            return v;
        }
        if (typeof v === 'string') {
            return v.toLowerCase() === 'true';
        }
        return undefined;
    };
    return readFrom(props.currentState) ?? readFrom(props.config) ?? false;
}

export const ComplianceSectionsEditor: React.FC<Props> = (props) => {
    const enabled = readSiblingBool(props, 'BotComplianceEnabled');

    // Legacy single statement — surface as one section if sections JSON empty.
    const legacyStatement = readSiblingSetting(props, 'BotComplianceStatement');

    const storedRows = useMemo(() => parseComplianceSections(props.value || ''), [props.value]);
    const displayRows = useMemo(() => {
        if (storedRows.length > 0) {
            return storedRows;
        }
        if (legacyStatement.trim()) {
            return [{
                id: 'statement',
                title: 'Terms and Conditions',
                text: legacyStatement.trim(),
                required: true,
            }];
        }
        return DEFAULT_COMPLIANCE_SECTIONS;
    }, [storedRows, legacyStatement]);

    const [rows, setRows] = useState<ComplianceSectionRow[]>(displayRows);
    const usingBuiltIn = storedRows.length === 0 && !legacyStatement.trim();

    useEffect(() => {
        setRows(displayRows);
    }, [displayRows]);

    const commit = (next: ComplianceSectionRow[]) => {
        setRows(next);
        props.onChange(props.id, serializeComplianceSections(next));
        props.setSaveNeeded?.();
    };

    if (!enabled) {
        return (
            <div style={{padding: '8px 0', opacity: 0.75}}>
                <p style={{margin: 0}}>
                    {'Turn on Require bot compliance acceptance above to configure Terms sections. The + Add section control stays hidden while Terms are off.'}
                </p>
            </div>
        );
    }

    const updateRow = (idx: number, patch: Partial<ComplianceSectionRow>) => {
        const next = rows.map((r, i) => (i === idx ? {...r, ...patch} : r));
        commit(next);
    };

    const addRow = () => {
        if (rows.length >= MAX_SECTIONS) {
            return;
        }
        const id = `section_${rows.length + 1}`;
        commit([...rows, {id, title: '', text: '', required: true}]);
    };

    const removeRow = (idx: number) => {
        commit(rows.filter((_, i) => i !== idx));
    };

    const moveRow = (idx: number, direction: -1 | 1) => {
        const target = idx + direction;
        if (target < 0 || target >= rows.length) {
            return;
        }
        const next = rows.slice();
        [next[idx], next[target]] = [next[target], next[idx]];
        commit(next);
    };

    const loadBuiltIn = () => {
        commit(DEFAULT_COMPLIANCE_SECTIONS.map((r) => ({...r})));
    };

    return (
        <div style={{padding: '8px 0'}}>
            <div style={{marginBottom: 12, fontSize: 14, opacity: 0.85}}>
                {'Each row is one Terms step. Requesters accept every section in order when they submit a bot request. '}
                {usingBuiltIn ? (
                    <strong>{'Showing built-in defaults (not saved yet). Edit or click Load built-in pack, then Save.'}</strong>
                ) : null}
            </div>

            {rows.map((row, idx) => (
                <div
                    key={`${row.id}-${idx}`}
                    style={{
                        border: '1px solid rgba(63, 67, 80, 0.16)',
                        borderRadius: 4,
                        padding: 12,
                        marginBottom: 10,
                        background: 'rgba(255,255,255,0.4)',
                    }}
                >
                    <div style={{display: 'flex', gap: 8, marginBottom: 8, alignItems: 'center'}}>
                        <span style={{opacity: 0.65, fontSize: 12, minWidth: 52}}>{`§ ${idx + 1}`}</span>
                        <input
                            className='form-control'
                            value={row.title}
                            placeholder='Section title'
                            disabled={props.disabled}
                            onChange={(e) => updateRow(idx, {
                                title: e.target.value,
                                id: row.id.startsWith('section_') || !row.id ? slugSectionID(e.target.value, idx) : row.id,
                            })}
                            style={{flex: 1}}
                        />
                        <button
                            type='button'
                            className='btn btn-sm btn-tertiary'
                            disabled={props.disabled || idx === 0}
                            onClick={() => moveRow(idx, -1)}
                            aria-label='Move section up'
                        >{'↑'}</button>
                        <button
                            type='button'
                            className='btn btn-sm btn-tertiary'
                            disabled={props.disabled || idx === rows.length - 1}
                            onClick={() => moveRow(idx, 1)}
                            aria-label='Move section down'
                        >{'↓'}</button>
                        <button
                            type='button'
                            className='btn btn-sm btn-danger'
                            disabled={props.disabled || rows.length <= 1}
                            onClick={() => removeRow(idx)}
                        >{'Remove'}</button>
                    </div>
                    <textarea
                        className='form-control'
                        value={row.text}
                        placeholder='Section body requesters must accept'
                        disabled={props.disabled}
                        rows={4}
                        onChange={(e) => updateRow(idx, {text: e.target.value})}
                    />
                </div>
            ))}

            <div style={{display: 'flex', gap: 8, flexWrap: 'wrap'}}>
                <button
                    type='button'
                    className='btn btn-primary'
                    disabled={props.disabled || rows.length >= MAX_SECTIONS}
                    onClick={addRow}
                >
                    {'+ Add section'}
                </button>
                <button
                    type='button'
                    className='btn btn-tertiary'
                    disabled={props.disabled}
                    onClick={loadBuiltIn}
                >
                    {'Load built-in pack'}
                </button>
                {rows.length >= MAX_SECTIONS ? (
                    <span style={{alignSelf: 'center', fontSize: 12, opacity: 0.7}}>{`Max ${MAX_SECTIONS} sections`}</span>
                ) : null}
            </div>
        </div>
    );
};
