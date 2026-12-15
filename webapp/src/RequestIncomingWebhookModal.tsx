import React, {useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {submitIncomingWebhookRequest} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {IntegrationIconField} from './IntegrationIconField';
import {
    closeIncomingWebhookModal,
    getChannelType,
    getCurrentChannelId,
    getCurrentTeamDisplayName,
    getChannelDisplayName,
    isIncomingWebhookModalOpen,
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

export const RequestIncomingWebhookModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isIncomingWebhookModalOpen);
    const channelId = useSelector((state: GlobalState) => getCurrentChannelId(state));
    const channelName = useSelector((state: GlobalState) => getChannelDisplayName(state, channelId));
    const channelType = useSelector((state: GlobalState) => getChannelType(state, channelId));
    const teamName = useSelector((state: GlobalState) => getCurrentTeamDisplayName(state));
    const inTeamChannel = channelType === 'O' || channelType === 'P';

    const [displayName, setDisplayName] = useState('');
    const [description, setDescription] = useState('');
    const [username, setUsername] = useState('');
    const [icon, setIcon] = useState('');
    const [iconBusy, setIconBusy] = useState(false);
    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const reset = () => {
        setDisplayName('');
        setDescription('');
        setUsername('');
        setIcon('');
        setIconBusy(false);
        setError('');
        setSuccess('');
        setSubmitting(false);
    };
    const close = () => {
        reset();
        dispatch(closeIncomingWebhookModal());
    };

    // Must run unconditionally — never after `if (!isOpen) return null`.
    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    if (!isOpen) {
        return null;
    }

    const submit = async () => {
        if (!displayName.trim()) {
            setError('A title is required.');
            return;
        }
        if (iconBusy) {
            setError('Wait for the profile picture to finish preparing.');
            return;
        }
        if (!inTeamChannel) {
            setError('Open a public or private channel on this team first, then submit. Webhooks cannot target DMs or group messages.');
            return;
        }
        setSubmitting(true);
        setError('');
        try {
            const result = await submitIncomingWebhookRequest({
                channel_id: channelId,
                display_name: displayName.trim(),
                description: description.trim() || undefined,
                username: username.trim() || undefined,
                icon: icon || undefined,
            });
            if (result.error) {
                setError(result.error);
                return;
            }
            setSuccess(result.message || 'Your incoming webhook request has been submitted.');
        } catch {
            setError('Could not reach the server. Please check your connection and try again.');
        } finally {
            setSubmitting(false);
        }
    };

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
                aria-labelledby='riw-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <h3
                    id='riw-title'
                    style={{marginTop: 0}}
                >{'Request an Incoming Webhook'}</h3>
                <p style={{opacity: 0.72}}>{'Incoming webhook requests are reviewed by System Admins.'}</p>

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
                            <label htmlFor='iwh-display-name'>{'Title'}</label>
                            <input
                                id='iwh-display-name'
                                className='form-control'
                                value={displayName}
                                maxLength={64}
                                placeholder='e.g. GitHub Notifications'
                                onChange={(e) => setDisplayName(e.target.value)}
                            />
                            <small style={helpStyle}>{'Name shown on the webhook settings page (up to 64 characters).'}</small>
                        </div>
                        <div style={fieldStyle}>
                            <label htmlFor='iwh-description'>{'Description (optional)'}</label>
                            <textarea
                                id='iwh-description'
                                className='form-control'
                                value={description}
                                maxLength={500}
                                rows={2}
                                placeholder='What will this webhook post? What system sends it?'
                                onChange={(e) => setDescription(e.target.value)}
                            />
                            <small style={helpStyle}>{'Short note for admins about what this webhook does.'}</small>
                        </div>
                        <div style={fieldStyle}>
                            <label>{'Channel'}</label>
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
                            <small style={helpStyle}>
                                {inTeamChannel ?
                                    'Default public or private channel that receives payloads. Switch channels before opening the form to target a different one.' :
                                    'Open a public or private channel on this team before submitting — DMs and group messages cannot be webhook targets.'}
                            </small>
                        </div>
                        <div style={fieldStyle}>
                            <label>{'Lock to this channel'}</label>
                            <small style={helpStyle}>{'Always on for Request Hub webhooks — the hook can post only to the selected channel.'}</small>
                        </div>
                        <div style={fieldStyle}>
                            <label htmlFor='iwh-username'>{'Username (optional)'}</label>
                            <input
                                id='iwh-username'
                                className='form-control'
                                value={username}
                                maxLength={64}
                                placeholder='posts-as username'
                                onChange={(e) => setUsername(e.target.value)}
                            />
                            <small style={helpStyle}>{'Username this integration posts as. If blank, Mattermost uses the webhook creator’s name.'}</small>
                        </div>
                        <div style={fieldStyle}>
                            <IntegrationIconField
                                mode='upload'
                                id='iwh-icon'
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
