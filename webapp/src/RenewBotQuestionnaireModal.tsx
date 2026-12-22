import React, {useEffect, useRef, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {
    botRenewalQuestionnaireURL,
    fetchBotRenewals,
    submitBotRenewal,
    uploadBotQuestionnaire,
} from './client';
import type {BotRenewal} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {closeBotRenewalModal, isBotRenewalModalOpen} from './store';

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
    width: 512,
    maxWidth: '90vw',
    maxHeight: '90vh',
    overflowY: 'auto',
    padding: 24,
    boxShadow: '0 8px 24px rgba(0, 0, 0, 0.24)',
};
const fieldStyle: React.CSSProperties = {marginBottom: 16};
const labelStyle: React.CSSProperties = {display: 'block', fontWeight: 600, marginBottom: 4, fontSize: 14};
const errorStyle: React.CSSProperties = {color: 'var(--error-text, #d24b4e)', marginBottom: 12};

// renewalDate is a deadline as the server's messages show it.
function renewalDate(millis: number): string {
    return new Date(millis).toLocaleDateString(undefined, {year: 'numeric', month: 'long', day: 'numeric', timeZone: 'UTC'}) + ' (UTC)';
}

// renewalStatus says where a bot's renewal stands.
export function renewalStatus(bot: BotRenewal): string {
    if (bot.pending) {
        return 'A renewal is waiting for review.';
    }
    if (bot.deactivated) {
        return 'Deactivated until a renewal is approved.';
    }
    if (bot.deadline) {
        return `Deactivated on ${renewalDate(bot.deadline)} unless renewed.`;
    }
    return 'Not renewed yet.';
}

function botLabel(bot: BotRenewal): string {
    const name = bot.display_name ? `${bot.display_name} (@${bot.username})` : `@${bot.username}`;
    if (bot.pending) {
        return `${name}, under review`;
    }
    if (bot.deactivated) {
        return `${name}, deactivated`;
    }
    return name;
}

// RenewBotQuestionnaireModal renews a bot's questionnaire: the owner picks
// the bot, downloads the current questionnaire prefilled for it, attaches
// the completed copy and sends it for the same two-step approval as a new
// bot.
export const RenewBotQuestionnaireModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isBotRenewalModalOpen);

    // Start true so the first paint does not flash "Nothing to renew".
    const [bots, setBots] = useState<BotRenewal[]>([]);
    const [loading, setLoading] = useState(true);
    const [loadError, setLoadError] = useState('');
    const [botId, setBotId] = useState('');
    const [questionnaireId, setQuestionnaireId] = useState('');
    const [summary, setSummary] = useState('');
    const [uploadError, setUploadError] = useState('');
    const [missing, setMissing] = useState<string[]>([]);
    const [uploading, setUploading] = useState(false);
    const [inputKey, setInputKey] = useState(0);
    const upload = useRef(0);
    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }
        let cancelled = false;
        setLoading(true);
        fetchBotRenewals().then((list) => {
            if (cancelled) {
                return;
            }
            setBots(list);
            setLoadError('');
            setLoading(false);
            const open = list.filter((b) => !b.pending);
            if (open.length === 1) {
                setBotId(open[0].bot_user_id);
            }
        }).catch(() => {
            if (!cancelled) {
                setLoadError('Could not load your bots. Try again.');
                setLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [isOpen]);

    const clearAttachment = () => {
        upload.current++;
        setQuestionnaireId('');
        setSummary('');
        setUploadError('');
        setMissing([]);
        setUploading(false);
        setInputKey((k) => k + 1);
    };

    const reset = () => {
        clearAttachment();
        setBots([]);
        setLoading(false);
        setLoadError('');
        setBotId('');
        setError('');
        setSuccess('');
        setSubmitting(false);
    };

    const close = () => {
        // A submit still in flight would land on the next open's state.
        if (submitting) {
            return;
        }
        reset();
        dispatch(closeBotRenewalModal());
    };

    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    if (!isOpen) {
        return null;
    }

    const selected = bots.find((b) => b.bot_user_id === botId);

    const attach = async (file: File | undefined) => {
        clearAttachment();
        setError('');
        if (!file) {
            return;
        }
        const mine = upload.current;
        setUploading(true);
        const result = await uploadBotQuestionnaire(file);
        if (mine !== upload.current) {
            return;
        }
        setUploading(false);
        if (result.error || !result.id) {
            setUploadError(result.error || 'Could not read the questionnaire. Try again.');
            setMissing(result.missing ?? []);
            setInputKey((k) => k + 1);
            return;
        }
        setError('');
        setQuestionnaireId(result.id);
        setSummary(`Attached: ${result.answered} of ${result.total} questions answered.`);
    };

    const submit = async () => {
        if (submitting) {
            return;
        }
        if (!selected) {
            setError('Pick the bot to renew.');
            return;
        }
        if (selected.pending) {
            setError(`@${selected.username} already has a renewal waiting for review.`);
            return;
        }
        if (uploading) {
            setError('Wait for the questionnaire to finish uploading.');
            return;
        }
        if (!questionnaireId) {
            setError('Attach the completed bot questionnaire.');
            return;
        }
        setSubmitting(true);
        setError('');
        try {
            const result = await submitBotRenewal({bot_user_id: selected.bot_user_id, questionnaire_id: questionnaireId});
            if (result.error) {
                setError(result.error);
                return;
            }
            setSuccess(result.message || 'Your renewal was submitted for approval.');
        } catch {
            setError('Could not reach the server. Please check your connection and try again.');
        } finally {
            setSubmitting(false);
        }
    };

    let placeholder = 'Select…';
    if (loading) {
        placeholder = 'Loading…';
    } else if (!bots.length) {
        placeholder = 'No bots need a renewal';
    }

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
                aria-labelledby='renewal-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <div style={{display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start'}}>
                    <h3
                        id='renewal-title'
                        style={{marginTop: 0, marginBottom: 4}}
                    >{'Renew bot questionnaire'}</h3>
                    <button
                        style={{background: 'none', border: 'none', cursor: 'pointer', fontSize: 20, lineHeight: 1, opacity: 0.6, padding: 0}}
                        onClick={close}
                        aria-label='Close'
                    >
                        {'×'}
                    </button>
                </div>
                <p style={{marginTop: 0, marginBottom: 16, opacity: 0.72, fontSize: 14}}>
                    {'The bot questionnaire changed, or your bot has none on file. Answer the current one to keep the bot running. It needs a security approval and a system approval, like a new bot.'}
                </p>

                {success ? (
                    <div>
                        <p>{success}</p>
                        <button
                            className='btn btn-primary'
                            onClick={close}
                        >{'Done'}</button>
                    </div>
                ) : (
                    <>
                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='renewal-bot'
                            >{'Bot'}</label>
                            {loadError ? (
                                <p
                                    style={errorStyle}
                                    role='alert'
                                >{loadError}</p>
                            ) : (
                                <select
                                    id='renewal-bot'
                                    className='form-control'
                                    value={botId}
                                    onChange={(e) => {
                                        setBotId(e.target.value);
                                        clearAttachment();
                                        setError('');
                                    }}
                                    disabled={loading || submitting || uploading}
                                >
                                    <option value=''>{placeholder}</option>
                                    {bots.map((b) => (
                                        <option
                                            key={b.bot_user_id}
                                            value={b.bot_user_id}
                                        >{botLabel(b)}</option>
                                    ))}
                                </select>
                            )}
                            {selected ? (
                                <div style={{marginTop: 8, fontSize: 13}}>
                                    <div>{selected.reason}</div>
                                    <div style={{opacity: 0.72}}>{renewalStatus(selected)}</div>
                                </div>
                            ) : null}
                        </div>

                        {selected && !selected.pending ? (
                            <div style={fieldStyle}>
                                <span style={labelStyle}>{'Bot questionnaire'}</span>
                                <p style={{marginTop: 0, fontSize: 13, opacity: 0.72}}>
                                    {'Download the questionnaire, answer it in a PDF reader and attach it here. What Request Hub knows about the bot is filled in for you.'}
                                </p>
                                <a
                                    className='btn btn-tertiary'
                                    href={botRenewalQuestionnaireURL(selected.bot_user_id)}
                                    download={true}
                                >{'Download questionnaire'}</a>
                                <div style={{marginTop: 12}}>
                                    <label
                                        style={{...labelStyle, fontWeight: 400}}
                                        htmlFor='renewal-questionnaire'
                                    >{'Attach the completed questionnaire'}</label>
                                    <input
                                        key={inputKey}
                                        id='renewal-questionnaire'
                                        type='file'
                                        accept='application/pdf,.pdf'
                                        className='form-control'
                                        onChange={(e) => attach(e.target.files?.[0])}
                                        disabled={submitting}
                                    />
                                </div>
                                {uploading ? <small>{'Reading the questionnaire…'}</small> : null}
                                {summary ? <small>{summary}</small> : null}
                                {uploadError ? (
                                    <div
                                        style={errorStyle}
                                        role='alert'
                                    >
                                        {uploadError}
                                        {missing.length ? (
                                            <ul style={{margin: '4px 0 0 16px', padding: 0}}>
                                                {missing.map((m) => <li key={m}>{m}</li>)}
                                            </ul>
                                        ) : null}
                                    </div>
                                ) : null}
                            </div>
                        ) : null}

                        {error ? (
                            <p
                                style={errorStyle}
                                role='alert'
                            >{error}</p>
                        ) : null}
                        <div style={{display: 'flex', justifyContent: 'flex-end', gap: 8}}>
                            <button
                                className='btn btn-tertiary'
                                onClick={close}
                                disabled={submitting}
                            >{'Cancel'}</button>
                            <button
                                className='btn btn-primary'
                                onClick={submit}
                                disabled={submitting || !selected || Boolean(selected?.pending)}
                            >{submitting ? 'Submitting…' : 'Submit renewal'}</button>
                        </div>
                    </>
                )}
            </div>
        </div>
    );
};
