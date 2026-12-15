import React, {useEffect, useRef, useState} from 'react';

import {
    fetchQuestionnaireTemplate,
    questionnaireTemplateURL,
    resetQuestionnaireTemplate,
    uploadQuestionnaireTemplate,
} from './questionnaireTemplateClient';
import type {QuestionnaireTemplatePreview} from './questionnaireTemplateClient';

// BotQuestionnaireTemplateSetting: System Console custom setting for the
// bot questionnaire template, the fillable PDF bot requesters download and
// attach. The PDF is its own schema: each field's tooltip is the question
// and its Required flag whether it must be answered. This shows what the
// plugin read from the active template, uploads a replacement, resets to
// the built-in one and lists every change, each version downloadable by
// its hash for the audit trail.
//
// The template lives in the plugin's KV store, not the config, so this
// setting never calls onChange: an upload takes effect at once and is
// audited by the server.
//
// Registered via registry.registerAdminConsoleCustomSetting.

// Mattermost also passes id, label, value and onChange; this setting needs
// none of them.
type Props = {
    disabled?: boolean;
};

const muted: React.CSSProperties = {opacity: 0.7};

function shortHash(h: string): string {
    return h.slice(0, 12);
}

function when(ms: number): string {
    return ms ? new Date(ms).toLocaleString() : '';
}

function ResetControl({confirming, disabled, onAsk, onCancel, onReset}: {
    confirming: boolean;
    disabled: boolean;
    onAsk: () => void;
    onCancel: () => void;
    onReset: () => void;
}) {
    if (!confirming) {
        return (
            <button
                type='button'
                className='btn btn-link'
                disabled={disabled}
                onClick={onAsk}
            >{'Reset to built-in'}</button>
        );
    }
    return (
        <span>
            {'Go back to the built-in template? '}
            <button
                type='button'
                className='btn btn-danger btn-sm'
                disabled={disabled}
                onClick={onReset}
            >{'Reset'}</button>
            {' '}
            <button
                type='button'
                className='btn btn-link btn-sm'
                onClick={onCancel}
            >{'Cancel'}</button>
        </span>
    );
}

export default function BotQuestionnaireTemplateSetting({disabled}: Props) {
    const [preview, setPreview] = useState<QuestionnaireTemplatePreview | null>(null);
    const [error, setError] = useState('');
    const [notice, setNotice] = useState('');
    const [busy, setBusy] = useState(false);
    const [inputKey, setInputKey] = useState(0);
    const fileInput = useRef<HTMLInputElement>(null);
    const [confirmReset, setConfirmReset] = useState(false);

    // Uploads and resets wait for the first load, so its late answer can't
    // replace the result of a newer change.
    const [loaded, setLoaded] = useState(false);

    const apply = (result: QuestionnaireTemplatePreview | {error: string}, success: string) => {
        if ('name' in result && !result.error) {
            setPreview(result);
            setError('');
            setNotice(success);
            return;
        }
        setError(result.error || 'Something went wrong. Try again.');
        setNotice('');
    };

    useEffect(() => {
        let live = true;
        fetchQuestionnaireTemplate().then((result) => {
            if (live) {
                apply(result, '');
            }
        }).finally(() => {
            if (live) {
                setLoaded(true);
            }
        });
        return () => {
            live = false;
        };
    }, []);

    const upload = async (file: File | undefined) => {
        if (!file) {
            return;
        }
        setBusy(true);
        const result = await uploadQuestionnaireTemplate(file);
        setBusy(false);
        setInputKey((k) => k + 1);
        apply(result, 'Template uploaded. New bot requests use it now; copies downloaded before this are refused and must be downloaded again.');
    };

    const reset = async () => {
        setConfirmReset(false);
        setBusy(true);
        const result = await resetQuestionnaireTemplate();
        setBusy(false);
        apply(result, 'Back to the built-in template.');
    };

    const off = disabled || busy || !loaded;

    return (
        <div data-testid='bot-questionnaire-template'>
            {preview ? (
                <div>
                    <div>
                        <strong>{preview.name}</strong>
                        {' '}
                        <span style={muted}>
                            {preview.custom ? `(uploaded ${when(preview.uploaded_at ?? 0)})` : '(built-in)'}
                            {' · SHA-256 '}
                            <code title={preview.sha256}>{shortHash(preview.sha256)}</code>
                        </span>
                    </div>
                    <div style={{marginTop: 8}}>
                        {`${preview.questions.length} questions (${preview.questions.filter((q) => q.required).length} required). `}
                        {`Prefilled from the bot form: ${preview.prefilled.length ? preview.prefilled.join(', ') : 'none'}.`}
                    </div>
                    <ol
                        aria-label='Questions'
                        style={{marginTop: 8, paddingLeft: 20}}
                    >
                        {preview.questions.map((q) => (
                            <li key={q.name}>
                                {q.label}
                                {q.required ? <strong>{' (required)'}</strong> : null}
                                {' '}
                                <code style={muted}>{q.name}</code>
                            </li>
                        ))}
                    </ol>
                    {preview.warnings.length ? (
                        <div
                            className='alert alert-warning'
                            role='alert'
                            aria-label='Template warnings'
                        >
                            <ul style={{margin: 0, paddingLeft: 20}}>
                                {preview.warnings.map((w) => <li key={w}>{w}</li>)}
                            </ul>
                        </div>
                    ) : null}
                </div>
            ) : null}

            <div style={{display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center', marginTop: 12}}>
                {/* A real button opens the hidden file input, so the picker
                    works from the keyboard as well as the mouse. */}
                <button
                    type='button'
                    className='btn btn-primary'
                    disabled={off}
                    onClick={() => fileInput.current?.click()}
                >
                    {busy ? 'Working…' : 'Upload template (PDF)'}
                </button>
                <input
                    key={inputKey}
                    ref={fileInput}
                    type='file'
                    accept='application/pdf,.pdf'
                    aria-label='Template PDF file'
                    tabIndex={-1}
                    disabled={off}
                    style={{display: 'none'}}
                    onChange={(e) => upload(e.target.files?.[0])}
                />
                <a href={questionnaireTemplateURL()}>{'Download current template'}</a>
                <a href={questionnaireTemplateURL({builtin: true})}>{'Download built-in template'}</a>
                {preview?.custom ? (
                    <ResetControl
                        confirming={confirmReset}
                        disabled={off}
                        onAsk={() => setConfirmReset(true)}
                        onCancel={() => setConfirmReset(false)}
                        onReset={reset}
                    />
                ) : null}
            </div>

            {notice ? (
                <div
                    role='status'
                    className='alert alert-success'
                    style={{marginTop: 8}}
                >{notice}</div>
            ) : null}
            {error ? (
                <div
                    role='alert'
                    className='alert alert-danger'
                    style={{marginTop: 8}}
                >{error}</div>
            ) : null}

            {preview?.history.length ? (
                <details style={{marginTop: 12}}>
                    <summary>{`Change history (${preview.history.length})`}</summary>
                    <table
                        className='table'
                        aria-label='Template change history'
                    >
                        <thead>
                            <tr>
                                <th>{'When'}</th>
                                <th>{'Who'}</th>
                                <th>{'Change'}</th>
                                <th>{'Template'}</th>
                            </tr>
                        </thead>
                        <tbody>
                            {[...preview.history].reverse().map((h) => (
                                <tr key={`${h.at}-${h.sha256}`}>
                                    <td>{when(h.at)}</td>
                                    <td>{h.actor_name ? `@${h.actor_name}` : ''}</td>
                                    <td>{h.action === 'reset' ? 'Reset to built-in' : `Uploaded (${h.questions} questions)`}</td>
                                    <td>
                                        <a
                                            href={questionnaireTemplateURL({sha256: h.sha256})}
                                            title={h.sha256}
                                        >{`${h.name} (${shortHash(h.sha256)})`}</a>
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </details>
            ) : null}
        </div>
    );
}
