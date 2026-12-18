import React, {useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {submitUserGroupRequest} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {MemberPicker, parseUsernames} from './MemberPicker';
import {
    closeUserGroupRequestModal,
    getCurrentTeamId,
    isUserGroupRequestModalOpen,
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

// Mirrors the server's normalizeUserGroupName rule so the requester sees a
// bad handle before submit instead of after a round-trip.
const validHandle = /^[a-z0-9.\-_]+$/;

export const RequestUserGroupModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isUserGroupRequestModalOpen);

    // Autocomplete is scoped to the current team's members; the server
    // resolves the usernames and groups are instance-wide regardless.
    const teamId = useSelector((state: GlobalState) => getCurrentTeamId(state));

    const [displayName, setDisplayName] = useState('');
    const [handle, setHandle] = useState('');
    const [description, setDescription] = useState('');
    const [membersText, setMembersText] = useState('');
    const [reason, setReason] = useState('');
    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const reset = () => {
        setDisplayName('');
        setHandle('');
        setDescription('');
        setMembersText('');
        setReason('');
        setError('');
        setSuccess('');
        setSubmitting(false);
    };

    const close = () => {
        if (submitting) {
            return;
        }
        reset();
        dispatch(closeUserGroupRequestModal());
    };
    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    if (!isOpen) {
        return null;
    }

    const submit = async () => {
        const name = handle.trim().toLowerCase();
        if (!displayName.trim()) {
            setError('Enter a display name for the group.');
            return;
        }
        if (!name) {
            setError('Enter a handle (the @mention name) for the group.');
            return;
        }
        if (!validHandle.test(name)) {
            setError('The handle can only use lowercase letters, numbers, dots, dashes and underscores.');
            return;
        }

        setSubmitting(true);
        setError('');
        try {
            const result = await submitUserGroupRequest({
                display_name: displayName.trim(),
                name,
                description: description.trim() || undefined,
                members: parseUsernames(membersText),
                reason: reason.trim() || undefined,
            });
            if (result.error) {
                setError(result.error);
                return;
            }
            setSuccess(result.message || 'Your user group request has been submitted.');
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
                aria-labelledby='rug-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <h3
                    id='rug-title'
                    style={{marginTop: 0}}
                >{'Request a User Group'}</h3>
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
                        <p style={{opacity: 0.8}}>
                            {'Ask for a new custom user group to be created. '}
                            {'A System Admin (or approval-team Team Admin when that setting is on) will review the request.'}
                        </p>
                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='rug-display-name'
                            >{'Display name'}</label>
                            <input
                                id='rug-display-name'
                                className='form-control'
                                value={displayName}
                                onChange={(e) => setDisplayName(e.target.value)}
                                disabled={submitting}
                                placeholder='Security Reviewers'
                            />
                        </div>
                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='rug-handle'
                            >{'Handle (@mention name)'}</label>
                            <input
                                id='rug-handle'
                                className='form-control'
                                value={handle}
                                onChange={(e) => setHandle(e.target.value)}
                                disabled={submitting}
                                placeholder='security-reviewers'
                            />
                            <small style={{opacity: 0.7}}>
                                {'Lowercase letters, numbers, dots, dashes and underscores.'}
                            </small>
                        </div>
                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='rug-description'
                            >{'Description (optional)'}</label>
                            <textarea
                                id='rug-description'
                                className='form-control'
                                rows={2}
                                value={description}
                                onChange={(e) => setDescription(e.target.value)}
                                disabled={submitting}
                            />
                        </div>
                        <div style={fieldStyle}>
                            <label style={labelStyle}>{'Initial members (optional)'}</label>
                            <MemberPicker
                                value={membersText}
                                teamId={teamId}
                                onChange={setMembersText}
                                disabled={submitting}
                                placeholder='Type a username — Tab / Enter to add'
                            />
                        </div>
                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='rug-reason'
                            >{'Reason (optional)'}</label>
                            <textarea
                                id='rug-reason'
                                className='form-control'
                                rows={3}
                                value={reason}
                                onChange={(e) => setReason(e.target.value)}
                                disabled={submitting}
                            />
                        </div>
                        {error ? (
                            <div
                                className='alert alert-danger'
                                role='alert'
                                style={{marginBottom: 16}}
                            >{error}</div>
                        ) : null}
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
                                disabled={submitting}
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
