import React, {useEffect, useMemo, useRef, useState} from 'react';

import {readSiblingBool} from './adminConsoleSiblings';

// ComplianceSectionsEditor: System Console custom setting for
// BotComplianceSections. Admins pick built-in defaults or Custom
// (editable title/body sections). Rendered in an outlined box under the
// Require bot Terms toggle; hidden entirely when Terms are off and no custom
// pack has been saved, to keep the section uncluttered.

type SaveActionResult = {error?: {message?: string}};
type SaveAction = () => Promise<SaveActionResult>;

type Props = {
    id: string;
    label?: string;
    value: string;
    disabled?: boolean;
    onChange: (id: string, value: string) => void;
    setSaveNeeded?: () => void;
    registerSaveAction?: (saveAction: SaveAction) => void;
    unRegisterSaveAction?: (saveAction: SaveAction) => void;
    config?: Record<string, unknown>;
    currentState?: Record<string, unknown>;
};

export type ComplianceSectionRow = {
    id: string;
    title: string;
    text: string;
    required: boolean;
};

type DraftRow = ComplianceSectionRow & {

    /** Stable React key; never derived from editable title/id. */
    draftKey: string;
};

const MAX_SECTIONS = 15;
const MAX_TITLE = 120;
const MAX_TEXT = 8000;

// Match server len([]byte(s)) / Go string length (UTF-8 bytes), not JS .length.
export function utf8ByteLength(s: string): number {
    return new TextEncoder().encode(s).length;
}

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

let draftKeySeq = 0;
function nextDraftKey(): string {
    draftKeySeq += 1;
    return `draft_${draftKeySeq}`;
}

function toDraftRows(rows: ComplianceSectionRow[]): DraftRow[] {
    return rows.map((r) => ({...r, draftKey: nextDraftKey()}));
}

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

/** Serialize only complete rows. Incomplete drafts stay local. */
export function serializeComplianceSections(rows: ComplianceSectionRow[]): string | null {
    const cleaned = rows.
        map((r) => ({
            id: (r.id || slugSectionID(r.title, 0)).trim(),
            title: r.title.trim(),
            text: r.text.trim(),
            required: true,
        })).
        filter((r) => r.title || r.text);

    if (cleaned.length === 0) {
        return null;
    }
    for (const r of cleaned) {
        if (!r.title || !r.text) {
            return null;
        }
        if (utf8ByteLength(r.title) > MAX_TITLE || utf8ByteLength(r.text) > MAX_TEXT) {
            return null;
        }
    }
    if (cleaned.length > MAX_SECTIONS) {
        return null;
    }
    return JSON.stringify(cleaned);
}

export function validateComplianceDrafts(rows: ComplianceSectionRow[]): string | null {
    if (rows.length === 0) {
        return 'Add at least one Terms section.';
    }
    if (rows.length > MAX_SECTIONS) {
        return `At most ${MAX_SECTIONS} sections are allowed.`;
    }
    for (let i = 0; i < rows.length; i++) {
        const title = rows[i].title.trim();
        const text = rows[i].text.trim();
        if (!title && !text) {
            return `Section ${i + 1} is empty. Remove it or fill it in.`;
        }
        if (!title) {
            return `Section ${i + 1} needs a title.`;
        }
        if (!text) {
            return `Section ${i + 1} needs a body.`;
        }
        if (utf8ByteLength(title) > MAX_TITLE) {
            return `Section ${i + 1} title is too long (max ${MAX_TITLE} bytes).`;
        }
        if (utf8ByteLength(text) > MAX_TEXT) {
            return `Section ${i + 1} body is too long (max ${MAX_TEXT} bytes).`;
        }
    }
    return null;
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

type TermsMode = 'builtin' | 'custom';

export const ComplianceSectionsEditor: React.FC<Props> = (props) => {
    const storedRows = useMemo(() => parseComplianceSections(props.value || ''), [props.value]);
    const mode: TermsMode = (props.value || '').trim() ? 'custom' : 'builtin';

    const [rows, setRows] = useState<DraftRow[]>(() =>
        toDraftRows(storedRows.length > 0 ? storedRows : DEFAULT_COMPLIANCE_SECTIONS.map((r) => ({...r}))),
    );
    const [validationError, setValidationError] = useState<string | null>(null);

    // Last value we pushed via onChange. Host echoes must not wipe local drafts.
    const lastCommittedRef = useRef(props.value || '');
    const validationErrorRef = useRef<string | null>(null);
    const modeRef = useRef<TermsMode>(mode);

    useEffect(() => {
        validationErrorRef.current = validationError;
    }, [validationError]);

    useEffect(() => {
        modeRef.current = mode;
    }, [mode]);

    useEffect(() => {
        const incoming = props.value || '';
        if (incoming === lastCommittedRef.current) {
            return;
        }
        lastCommittedRef.current = incoming;
        const parsed = parseComplianceSections(incoming);
        setRows(toDraftRows(parsed.length > 0 ? parsed : DEFAULT_COMPLIANCE_SECTIONS.map((r) => ({...r}))));
        setValidationError(null);
    }, [props.value]);

    // Block System Console Save while a custom draft is invalid so the host
    // cannot persist the previous valid pack while the admin still sees edits.
    useEffect(() => {
        const register = props.registerSaveAction;
        const unregister = props.unRegisterSaveAction;
        if (!register) {
            return undefined;
        }
        const saveAction: SaveAction = async () => {
            if (modeRef.current === 'custom' && validationErrorRef.current) {
                return {error: {message: validationErrorRef.current}};
            }
            return {};
        };
        register(saveAction);
        return () => {
            unregister?.(saveAction);
        };
    }, [props.registerSaveAction, props.unRegisterSaveAction]);

    const commitIfValid = (next: DraftRow[], forceEmptyBuiltin = false) => {
        setRows(next);
        if (forceEmptyBuiltin) {
            lastCommittedRef.current = '';
            props.onChange(props.id, '');
            props.setSaveNeeded?.();
            setValidationError(null);
            return;
        }
        const err = validateComplianceDrafts(next);
        setValidationError(err);
        if (err) {
            // Keep drafts local; do not push incomplete JSON. Save is blocked
            // via registerSaveAction until the draft validates.
            props.setSaveNeeded?.();
            return;
        }
        const serialized = serializeComplianceSections(next);
        if (serialized === null) {
            setValidationError('Custom Terms are incomplete.');
            props.setSaveNeeded?.();
            return;
        }
        lastCommittedRef.current = serialized;
        props.onChange(props.id, serialized);
        props.setSaveNeeded?.();
    };

    const useBuiltIn = () => {
        commitIfValid(toDraftRows(DEFAULT_COMPLIANCE_SECTIONS.map((r) => ({...r}))), true);
    };

    const useCustom = () => {
        const starter = storedRows.length > 0 ?
            toDraftRows(storedRows) :
            toDraftRows(DEFAULT_COMPLIANCE_SECTIONS.map((r) => ({...r})));
        commitIfValid(starter);
    };

    const updateRow = (idx: number, patch: Partial<ComplianceSectionRow>) => {
        const next = rows.map((r, i) => {
            if (i !== idx) {
                return r;
            }
            const merged = {...r, ...patch};

            // Keep section id stable while editing title (avoids focus loss + hash churn).
            if (patch.title !== undefined && (!merged.id || merged.id.startsWith('section_'))) {
                merged.id = slugSectionID(patch.title, idx);
            }
            return merged;
        });
        commitIfValid(next);
    };

    const addRow = () => {
        if (rows.length >= MAX_SECTIONS) {
            return;
        }
        const id = `section_${rows.length + 1}`;
        commitIfValid([...rows, {id, title: '', text: '', required: true, draftKey: nextDraftKey()}]);
    };

    const removeRow = (idx: number) => {
        commitIfValid(rows.filter((_, i) => i !== idx));
    };

    const moveRow = (idx: number, direction: -1 | 1) => {
        const target = idx + direction;
        if (target < 0 || target >= rows.length) {
            return;
        }
        const next = rows.slice();
        [next[idx], next[target]] = [next[target], next[idx]];
        commitIfValid(next);
    };

    const termsRequired = readSiblingBool(props, 'BotComplianceEnabled');
    const hasCustom = Boolean((props.value || '').trim());

    // Keep the section uncluttered when Terms are not in use. A saved custom
    // pack still shows so it is never silently hidden.
    if (!termsRequired && !hasCustom) {
        return null;
    }

    return (
        <div
            style={{
                border: '1px solid rgba(63, 67, 80, 0.16)',
                borderRadius: 4,
                padding: 16,
                background: 'rgba(255, 255, 255, 0.2)',
            }}
        >
            <div style={{fontWeight: 600, fontSize: 14, marginBottom: 4}}>{'Bot Terms'}</div>
            <p style={{margin: '0 0 12px', fontSize: 13, opacity: 0.8}}>
                {termsRequired ?
                    'Shown to bot requesters, who must accept before submitting.' :
                    'Require bot Terms acceptance is off, so these are not shown yet. They are kept ready for when you turn it on.'}
            </p>
            <div
                role='radiogroup'
                aria-label='Bot Terms source'
                style={{display: 'flex', flexDirection: 'column', gap: 8, marginBottom: 14}}
            >
                <label style={{display: 'flex', alignItems: 'flex-start', gap: 8, fontWeight: 'normal', cursor: props.disabled ? 'default' : 'pointer'}}>
                    <input
                        type='radio'
                        name={`${props.id}-terms-mode`}
                        checked={mode === 'builtin'}
                        disabled={props.disabled}
                        onChange={useBuiltIn}
                        style={{marginTop: 3}}
                    />
                    <span>
                        <strong>{'Use built-in defaults'}</strong>
                        <br/>
                        <span style={{opacity: 0.75, fontSize: 13}}>
                            {'Authorized use, responsibility, credentials, least privilege, audit, and accuracy. Requesters see them in one scrollable Terms page.'}
                        </span>
                    </span>
                </label>
                <label style={{display: 'flex', alignItems: 'flex-start', gap: 8, fontWeight: 'normal', cursor: props.disabled ? 'default' : 'pointer'}}>
                    <input
                        type='radio'
                        name={`${props.id}-terms-mode`}
                        checked={mode === 'custom'}
                        disabled={props.disabled}
                        onChange={useCustom}
                        style={{marginTop: 3}}
                    />
                    <span>
                        <strong>{'Custom Terms'}</strong>
                        <br/>
                        <span style={{opacity: 0.75, fontSize: 13}}>
                            {'Edit section titles and bodies below. Still shown as one scrollable document on submit.'}
                        </span>
                    </span>
                </label>
            </div>

            {mode === 'builtin' ? (
                <div
                    style={{
                        border: '1px solid rgba(63, 67, 80, 0.16)',
                        borderRadius: 4,
                        padding: 12,
                        maxHeight: 280,
                        overflowY: 'auto',
                        background: 'rgba(255,255,255,0.35)',
                        fontSize: 13,
                        lineHeight: 1.45,
                    }}
                >
                    {DEFAULT_COMPLIANCE_SECTIONS.map((row) => (
                        <div
                            key={row.id}
                            style={{marginBottom: 12}}
                        >
                            <strong>{row.title}</strong>
                            <div style={{whiteSpace: 'pre-wrap', opacity: 0.9, marginTop: 4}}>{row.text}</div>
                        </div>
                    ))}
                </div>
            ) : (
                <>
                    {validationError ? (
                        <div
                            role='alert'
                            style={{
                                marginBottom: 10,
                                padding: '8px 10px',
                                borderRadius: 4,
                                background: 'rgba(210, 75, 75, 0.12)',
                                color: '#a32020',
                                fontSize: 13,
                            }}
                        >
                            {validationError}
                            {' System Console Save is blocked until the draft is valid.'}
                        </div>
                    ) : null}
                    {rows.map((row, idx) => (
                        <div
                            key={row.draftKey}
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
                                    onChange={(e) => updateRow(idx, {title: e.target.value})}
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
                                placeholder='Section body'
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
                            onClick={() => commitIfValid(toDraftRows(DEFAULT_COMPLIANCE_SECTIONS.map((r) => ({...r}))))}
                        >
                            {'Reset from built-in pack'}
                        </button>
                        {rows.length >= MAX_SECTIONS ? (
                            <span style={{alignSelf: 'center', fontSize: 12, opacity: 0.7}}>{`Max ${MAX_SECTIONS} sections`}</span>
                        ) : null}
                    </div>
                </>
            )}
        </div>
    );
};
