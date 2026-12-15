import React, {useEffect, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {
    fetchEnabledRequestTypes,
    fetchTransferableAssets,
    submitBotTransferRequest,
    submitWebhookTransferRequest,
} from './client';
import type {TransferableAsset} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {MemberPicker} from './MemberPicker';
import {
    closeBotTransferModal,
    closeWebhookTransferModal,
    getCurrentTeamId,
    isBotTransferModalOpen,
    isWebhookTransferModalOpen,
} from './store';
import type {GlobalState} from './store';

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
const radioRowStyle: React.CSSProperties = {display: 'flex', gap: 16, flexWrap: 'wrap', marginBottom: 16};

type Kind = 'bot' | 'webhook';

const BOT_ACTIONS: Array<[string, string]> = [
    ['transfer', 'Transfer to a new owner'],
    ['retire', 'Retire (disable + revoke tokens)'],
];
const WEBHOOK_ACTIONS: Array<[string, string]> = [
    ['reassign', 'Reassign to a new owner'],
    ['retire_recreate', 'Retire & recreate under a new owner'],
    ['retire_only', 'Retire (delete)'],
];

// actionNeedsOwner reports whether the chosen action needs a new owner.
function actionNeedsOwner(action: string): boolean {
    return action === 'transfer' || action === 'reassign' || action === 'retire_recreate';
}

function assetPlaceholder(loading: boolean, count: number): string {
    if (loading) {
        return 'Loading…';
    }
    if (count) {
        return 'Select…';
    }
    return 'Nothing you can transfer or retire';
}

function defaultAction(kind: Kind): string {
    return kind === 'bot' ? 'transfer' : 'reassign';
}

// TransferModal collects a transfer/retire request for a bot or a standalone
// webhook. One hub tile opens it; when both bot and webhook product areas (and
// their transfer toggles) are on, radios pick the kind (bot default).
export const TransferModal = () => {
    const dispatch = useDispatch();
    const botOpen = useSelector(isBotTransferModalOpen);
    const webhookOpen = useSelector(isWebhookTransferModalOpen);
    const isOpen = botOpen || webhookOpen;
    const teamId = useSelector((state: GlobalState) => getCurrentTeamId(state));

    const [kind, setKind] = useState<Kind>('bot');
    const [allowBot, setAllowBot] = useState(false);
    const [allowWebhook, setAllowWebhook] = useState(false);

    const [assets, setAssets] = useState<TransferableAsset[]>([]);

    // Start true so the first paint does not flash "Nothing you can transfer".
    const [assetsLoading, setAssetsLoading] = useState(true);
    const [loadError, setLoadError] = useState('');
    const [assetId, setAssetId] = useState('');
    const [action, setAction] = useState('transfer');
    const [newOwner, setNewOwner] = useState('');

    // The checkbox value is always sent for a bot transfer, so the box the
    // requester sees is what the server does. It starts checked for a bot
    // whose owner is deactivated.
    const [rotate, setRotate] = useState(false);
    const [note, setNote] = useState('');
    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const isBot = kind === 'bot';
    const showKindPicker = allowBot && allowWebhook;

    const resetForm = (nextKind: Kind) => {
        setAssets([]);
        setAssetsLoading(true);
        setLoadError('');
        setAssetId('');
        setAction(defaultAction(nextKind));
        setNewOwner('');
        setRotate(false);
        setNote('');
        setError('');
        setSuccess('');
        setSubmitting(false);
    };

    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }

        // Prefer the door that opened this modal; otherwise bot when both.
        // Reset once here so a late /config response does not wipe a load
        // error (or a successful asset list) unless the kind actually changes.
        const provisional: Kind = webhookOpen && !botOpen ? 'webhook' : 'bot';
        setKind(provisional);
        resetForm(provisional);

        let cancelled = false;
        fetchEnabledRequestTypes().then((types) => {
            if (cancelled) {
                return;
            }
            const botOK = types.bot && types.botTransfer;
            const webhookOK = types.webhook && types.webhookTransfer;
            setAllowBot(botOK);
            setAllowWebhook(webhookOK);

            let next = provisional;
            if (botOpen && botOK) {
                next = 'bot';
            } else if (webhookOpen && webhookOK) {
                next = 'webhook';
            } else if (botOK) {
                next = 'bot';
            } else if (webhookOK) {
                next = 'webhook';
            }
            if (next !== provisional) {
                setKind(next);
                resetForm(next);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [isOpen, botOpen, webhookOpen]);

    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }
        let cancelled = false;
        setAssetsLoading(true);
        fetchTransferableAssets().then((all) => {
            if (cancelled) {
                return;
            }
            const list = kind === 'bot' ? all.bots : all.webhooks;
            setAssets(list);
            setLoadError('');
            setAssetsLoading(false);
            if (list.length === 1) {
                setAssetId(list[0].asset_id);
            }
        }).catch(() => {
            if (!cancelled) {
                setLoadError('Could not load the assets you can transfer. Try again.');
                setAssetsLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [isOpen, kind]);

    const selectedOrphaned = Boolean(
        isBot && assetId && assets.find((a) => a.asset_id === assetId)?.orphaned,
    );

    useEffect(() => {
        if (!isBot || !assetId) {
            return;
        }

        setRotate(selectedOrphaned);
    }, [assetId, isBot, selectedOrphaned]);

    useEffect(() => {
        if (isBot || !assetId) {
            return;
        }
        const selected = assets.find((a) => a.asset_id === assetId);
        const allowed = selected?.allowed_actions;
        if (allowed && allowed.length > 0 && !allowed.includes(action)) {
            setAction(allowed[0]);
        }
    }, [assetId, assets, action, isBot]);

    const close = () => {
        // A submit still in flight would land on the next open's state.
        if (submitting) {
            return;
        }
        resetForm(kind);
        dispatch(closeBotTransferModal());
        dispatch(closeWebhookTransferModal());
    };

    const switchKind = (next: Kind) => {
        if (next === kind || submitting) {
            return;
        }
        setKind(next);
        resetForm(next);
    };

    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    if (!isOpen) {
        return null;
    }

    const ownerUsername = newOwner.split(',')[0]?.trim().replace(/^@/, '') ?? '';

    const submit = async () => {
        if (submitting) {
            return;
        }
        if (!assetId) {
            setError(`Pick the ${kind} to act on.`);
            return;
        }
        if (actionNeedsOwner(action) && !ownerUsername) {
            setError('Pick the new owner.');
            return;
        }
        setSubmitting(true);
        setError('');
        try {
            const botPayload: Parameters<typeof submitBotTransferRequest>[0] = {
                bot_user_id: assetId,
                action: action as 'transfer' | 'retire',
                new_owner_username: ownerUsername,
                note: note.trim(),
            };
            if (action === 'transfer') {
                botPayload.rotate_token = rotate;
            }
            const result = isBot ? await submitBotTransferRequest(botPayload) : await submitWebhookTransferRequest({
                hook_id: assetId,
                action: action as 'reassign' | 'retire_recreate' | 'retire_only',
                new_owner_username: ownerUsername,
                note: note.trim(),
            });
            if (result.error) {
                setError(result.error);
                return;
            }
            setSuccess(result.message || 'Your request was submitted for approval.');
        } catch {
            setError('Could not reach the server. Please check your connection and try again.');
        } finally {
            setSubmitting(false);
        }
    };

    const title = isBot ? 'Transfer or retire a bot' : 'Transfer or retire a webhook';
    const selectedAsset = assets.find((a) => a.asset_id === assetId);
    const actions = (() => {
        const base = isBot ? BOT_ACTIONS : WEBHOOK_ACTIONS;
        const allowed = selectedAsset?.allowed_actions;
        if (!allowed || allowed.length === 0) {
            return base;
        }
        const filtered = base.filter(([value]) => allowed.includes(value));
        return filtered.length ? filtered : base;
    })();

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
                aria-labelledby='transfer-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <div style={{display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start'}}>
                    <h3
                        id='transfer-title'
                        style={{marginTop: 0, marginBottom: 4}}
                    >{title}</h3>
                    <button
                        style={{background: 'none', border: 'none', cursor: 'pointer', fontSize: 20, lineHeight: 1, opacity: 0.6, padding: 0}}
                        onClick={close}
                        aria-label='Close'
                    >
                        {'×'}
                    </button>
                </div>
                <p style={{marginTop: 0, marginBottom: 16, opacity: 0.72, fontSize: 14}}>
                    {'Needs a security approval and a system approval. Secrets only reach the new owner after approval.'}
                </p>

                {showKindPicker && !success ? (
                    <div style={radioRowStyle}>
                        <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
                            <input
                                type='radio'
                                name='transfer-kind'
                                checked={kind === 'bot'}
                                disabled={submitting}
                                onChange={() => switchKind('bot')}
                            />
                            {'Transfer or Retire a Bot'}
                        </label>
                        <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
                            <input
                                type='radio'
                                name='transfer-kind'
                                checked={kind === 'webhook'}
                                disabled={submitting}
                                onChange={() => switchKind('webhook')}
                            />
                            {'Transfer or Retire a Webhook'}
                        </label>
                    </div>
                ) : null}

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
                                htmlFor='transfer-asset'
                            >{isBot ? 'Bot' : 'Webhook'}</label>
                            {loadError ? (
                                <p
                                    style={{color: 'var(--error-text, #d24b4e)'}}
                                    role='alert'
                                >{loadError}</p>
                            ) : (
                                <select
                                    id='transfer-asset'
                                    className='form-control'
                                    value={assetId}
                                    onChange={(e) => setAssetId(e.target.value)}
                                    disabled={assetsLoading}
                                >
                                    <option value=''>{assetPlaceholder(assetsLoading, assets.length)}</option>
                                    {assets.map((a) => (
                                        <option
                                            key={a.asset_id}
                                            value={a.asset_id}
                                        >{`${a.display_name}${a.orphaned ? ' (owner deactivated)' : ''}`}</option>
                                    ))}
                                </select>
                            )}
                        </div>

                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='transfer-action'
                            >{'Action'}</label>
                            <select
                                id='transfer-action'
                                className='form-control'
                                value={action}
                                onChange={(e) => {
                                    const next = e.target.value;
                                    setAction(next);
                                    setRotate(next === 'transfer' && selectedOrphaned);
                                }}
                            >
                                {actions.map(([value, label]) => (
                                    <option
                                        key={value}
                                        value={value}
                                    >{label}</option>
                                ))}
                            </select>
                        </div>

                        {actionNeedsOwner(action) ? (
                            <div style={fieldStyle}>
                                <label
                                    style={labelStyle}
                                    htmlFor='transfer-new-owner'
                                >{'New owner'}</label>
                                <MemberPicker
                                    inputId='transfer-new-owner'
                                    value={newOwner}
                                    onChange={setNewOwner}
                                    teamId={teamId}
                                    single={true}
                                    placeholder='Type a name…'
                                />
                            </div>
                        ) : null}

                        {isBot && action === 'transfer' ? (
                            <div style={fieldStyle}>
                                <label style={{...labelStyle, display: 'flex', alignItems: 'center', gap: 8, fontWeight: 400}}>
                                    <input
                                        type='checkbox'
                                        checked={rotate}
                                        onChange={(e) => setRotate(e.target.checked)}
                                    />
                                    {'Rotate the access token (revoke the old one, issue a fresh one to the new owner)'}
                                </label>
                            </div>
                        ) : null}

                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='transfer-note'
                            >{'Note'}</label>
                            <textarea
                                id='transfer-note'
                                className='form-control'
                                rows={3}
                                value={note}
                                onChange={(e) => setNote(e.target.value)}
                                placeholder='Optional reason or context for the approvers'
                                maxLength={500}
                            />
                        </div>

                        {error ? (
                            <p
                                style={{color: 'var(--error-text, #d24b4e)', marginBottom: 12}}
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
                                disabled={submitting}
                            >{submitting ? 'Submitting…' : 'Submit request'}</button>
                        </div>
                    </>
                )}
            </div>
        </div>
    );
};

// Named wrappers so existing tests and registry names stay stable. Only one
// TransferModal should be registered as a root component.
export const BotTransferModal = TransferModal;
export const WebhookTransferModal = TransferModal;
