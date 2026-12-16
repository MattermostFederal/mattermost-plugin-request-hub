import React, {useEffect, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {submitIncomingWebhookRequest, submitOutgoingWebhookRequest} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {IntegrationIconField} from './IntegrationIconField';
import {
    closeIncomingWebhookModal,
    closeOutgoingWebhookModal,
    getChannelType,
    getCurrentChannelId,
    getCurrentTeamDisplayName,
    getChannelDisplayName,
    isIncomingWebhookModalOpen,
    isOutgoingWebhookModalOpen,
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
const helpStyle: React.CSSProperties = {display: 'block', opacity: 0.6, marginTop: 4};
const radioRowStyle: React.CSSProperties = {display: 'flex', gap: 16, flexWrap: 'wrap', marginBottom: 16};

type Kind = 'incoming' | 'outgoing';

// RequestWebhookModal collects an incoming or outgoing webhook request. One
// hub tile opens it; radios pick the kind (incoming default). Channel-header
// menu items still open a specific door so the matching kind is pre-selected.
export const RequestWebhookModal = () => {
    const dispatch = useDispatch();
    const incomingOpen = useSelector(isIncomingWebhookModalOpen);
    const outgoingOpen = useSelector(isOutgoingWebhookModalOpen);
    const isOpen = incomingOpen || outgoingOpen;

    const channelId = useSelector((state: GlobalState) => getCurrentChannelId(state));
    const channelName = useSelector((state: GlobalState) => getChannelDisplayName(state, channelId));
    const channelType = useSelector((state: GlobalState) => getChannelType(state, channelId));
    const teamName = useSelector((state: GlobalState) => getCurrentTeamDisplayName(state));
    const inTeamChannel = channelType === 'O' || channelType === 'P';
    const inPublicChannel = channelType === 'O';

    const [kind, setKind] = useState<Kind>('incoming');
    const [displayName, setDisplayName] = useState('');
    const [callbackUrl, setCallbackUrl] = useState('');
    const [description, setDescription] = useState('');
    const [username, setUsername] = useState('');
    const [icon, setIcon] = useState('');
    const [iconBusy, setIconBusy] = useState(false);
    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const isIncoming = kind === 'incoming';

    const resetForm = () => {
        setDisplayName('');
        setCallbackUrl('');
        setDescription('');
        setUsername('');
        setIcon('');
        setIconBusy(false);
        setError('');
        setSuccess('');
        setSubmitting(false);
    };

    useEffect(() => {
        if (!isOpen) {
            return;
        }

        // Prefer the door that opened this modal; otherwise incoming.
        const next: Kind = outgoingOpen && !incomingOpen ? 'outgoing' : 'incoming';
        setKind(next);
        resetForm();
    }, [isOpen, incomingOpen, outgoingOpen]);

    const close = () => {
        if (submitting) {
            return;
        }
        resetForm();
        dispatch(closeIncomingWebhookModal());
        dispatch(closeOutgoingWebhookModal());
    };

    const switchKind = (next: Kind) => {
        if (next === kind || submitting) {
            return;
        }
        setKind(next);
        resetForm();
    };

    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    if (!isOpen) {
        return null;
    }

    const submit = async () => {
        if (!displayName.trim()) {
            setError('A title is required.');
            return;
        }
        if (!isIncoming) {
            if (!callbackUrl.trim()) {
                setError('A callback URL is required.');
                return;
            }
            if (!callbackUrl.trim().startsWith('http://') && !callbackUrl.trim().startsWith('https://')) {
                setError('Callback URL must start with http:// or https://');
                return;
            }
        }
        if (iconBusy) {
            setError('Wait for the profile picture to finish preparing.');
            return;
        }
        if (isIncoming && !inTeamChannel) {
            setError('Open a public or private channel on this team first, then submit. Webhooks cannot target DMs or group messages.');
            return;
        }
        if (!isIncoming && !inPublicChannel) {
            setError('Open a public channel on this team first, then submit. Outgoing webhooks can only use public channels.');
            return;
        }

        setSubmitting(true);
        setError('');
        try {
            const result = isIncoming ? await submitIncomingWebhookRequest({
                channel_id: channelId,
                display_name: displayName.trim(),
                description: description.trim() || undefined,
                username: username.trim() || undefined,
                icon: icon || undefined,
            }) : await submitOutgoingWebhookRequest({
                channel_id: channelId,
                display_name: displayName.trim(),
                callback_url: callbackUrl.trim(),
                description: description.trim() || undefined,
                username: username.trim() || undefined,
                icon: icon || undefined,
            });
            if (result.error) {
                setError(result.error);
                return;
            }
            setSuccess(result.message || (isIncoming ?
                'Your incoming webhook request has been submitted.' :
                'Your outgoing webhook request has been submitted.'));
        } catch {
            setError('Could not reach the server. Please check your connection and try again.');
        } finally {
            setSubmitting(false);
        }
    };

    const title = isIncoming ? 'Request an Incoming Webhook' : 'Request an Outgoing Webhook';
    const blurb = isIncoming ?
        'Incoming webhook requests are reviewed by System Admins.' :
        'Outgoing webhook requests are reviewed by System Admins.';

    let channelHelp: string;
    if (isIncoming) {
        channelHelp = inTeamChannel ?
            'Default public or private channel that receives payloads. Switch channels before opening the form to target a different one.' :
            'Open a public or private channel on this team before submitting — DMs and group messages cannot be webhook targets.';
    } else {
        channelHelp = inPublicChannel ?
            'Public channel whose messages trigger the outgoing webhook. Switch channels before opening the form to change the source.' :
            'Open a public channel on this team before submitting. Outgoing webhooks can only use public channels.';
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
                aria-labelledby='webhook-request-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <div style={{display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start'}}>
                    <h3
                        id='webhook-request-title'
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
                <p style={{marginTop: 0, marginBottom: 16, opacity: 0.72}}>{blurb}</p>

                {success ? null : (
                    <div style={radioRowStyle}>
                        <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
                            <input
                                type='radio'
                                name='webhook-kind'
                                checked={kind === 'incoming'}
                                disabled={submitting}
                                onChange={() => switchKind('incoming')}
                            />
                            {'Incoming Webhook'}
                        </label>
                        <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
                            <input
                                type='radio'
                                name='webhook-kind'
                                checked={kind === 'outgoing'}
                                disabled={submitting}
                                onChange={() => switchKind('outgoing')}
                            />
                            {'Outgoing Webhook'}
                        </label>
                    </div>
                )}

                {success ? (
                    <div>
                        <div
                            className='alert alert-success'
                            style={{marginBottom: 16}}
                        >{success}</div>
                        <div style={{textAlign: 'right'}}>
                            <button
                                className='btn btn-primary'
                                onClick={close}
                            >{'Close'}</button>
                        </div>
                    </div>
                ) : (
                    <div>
                        <div style={fieldStyle}>
                            <label htmlFor='wh-display-name'>{'Title'}</label>
                            <input
                                id='wh-display-name'
                                className='form-control'
                                value={displayName}
                                maxLength={64}
                                placeholder={isIncoming ? 'e.g. GitHub Notifications' : 'e.g. Alerting Bridge'}
                                onChange={(e) => setDisplayName(e.target.value)}
                            />
                            <small style={helpStyle}>{'Name shown on the webhook settings page (up to 64 characters).'}</small>
                        </div>
                        <div style={fieldStyle}>
                            <label htmlFor='wh-description'>{'Description (optional)'}</label>
                            <textarea
                                id='wh-description'
                                className='form-control'
                                value={description}
                                maxLength={500}
                                rows={2}
                                placeholder={isIncoming ?
                                    'What will this webhook post? What system sends it?' :
                                    'What does this webhook do? What system receives events?'}
                                onChange={(e) => setDescription(e.target.value)}
                            />
                            <small style={helpStyle}>{'Short note for admins about what this webhook does.'}</small>
                        </div>
                        <div style={fieldStyle}>
                            <label>{isIncoming ? 'Channel' : 'Source channel'}</label>
                            <div
                                style={{
                                    padding: '6px 12px',
                                    background: 'var(--center-channel-bg)',
                                    border: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
                                    borderRadius: 4,
                                    opacity: 0.7,
                                }}
                            >
                                {channelName || channelId}
                                {teamName ? <span style={{marginLeft: 6, fontSize: 12}}>{`(Team: ${teamName})`}</span> : null}
                            </div>
                            <small style={helpStyle}>{channelHelp}</small>
                        </div>
                        {isIncoming ? (
                            <div style={fieldStyle}>
                                <label>{'Lock to this channel'}</label>
                                <small style={helpStyle}>{'Always on for Request Hub webhooks — the hook can post only to the selected channel.'}</small>
                            </div>
                        ) : (
                            <div style={fieldStyle}>
                                <label htmlFor='wh-callback-url'>{'Callback URL'}</label>
                                <input
                                    id='wh-callback-url'
                                    className='form-control'
                                    value={callbackUrl}
                                    maxLength={1024}
                                    placeholder='https://example.com/webhook'
                                    onChange={(e) => setCallbackUrl(e.target.value)}
                                />
                                <small style={helpStyle}>{'HTTPS endpoint that receives POST requests from Mattermost.'}</small>
                            </div>
                        )}
                        <div style={fieldStyle}>
                            <label htmlFor='wh-username'>{'Username (optional)'}</label>
                            <input
                                id='wh-username'
                                className='form-control'
                                value={username}
                                maxLength={64}
                                placeholder='posts-as username'
                                onChange={(e) => setUsername(e.target.value)}
                            />
                            <small style={helpStyle}>
                                {isIncoming ?
                                    'Username this integration posts as. If blank, Mattermost uses the webhook creator’s name.' :
                                    'Username this integration posts as when Mattermost relays the event.'}
                            </small>
                        </div>
                        <div style={fieldStyle}>
                            <IntegrationIconField
                                mode='upload'
                                id='wh-icon'
                                disabled={submitting}
                                value={icon}
                                onChange={setIcon}
                                onBusyChange={setIconBusy}
                                onError={setError}
                            />
                        </div>
                        {error ? <div
                            className='alert alert-danger'
                            role='alert'
                            style={{marginBottom: 16}}
                                 >{error}</div> : null}
                        <div style={{textAlign: 'right'}}>
                            <button
                                className='btn btn-tertiary'
                                style={{marginRight: 8}}
                                onClick={close}
                                disabled={submitting}
                            >{'Cancel'}</button>
                            <button
                                className='btn btn-primary'
                                onClick={submit}
                                disabled={submitting || iconBusy}
                            >
                                {submitting ? 'Submitting…' : 'Submit request'}
                            </button>
                        </div>
                    </div>
                )}
            </div>
        </div>
    );
};

// Named wrappers so existing tests stay stable. Only one RequestWebhookModal
// should be registered as a root component.
export const RequestIncomingWebhookModal = RequestWebhookModal;
export const RequestOutgoingWebhookModal = RequestWebhookModal;
