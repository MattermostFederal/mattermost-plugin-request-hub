import React, {useEffect, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {fetchManageableUserGroups, submitUserGroupManageRequest} from './client';
import type {ManageableUserGroup, UserGroupManagePayload} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {MemberPicker, parseUsernames} from './MemberPicker';
import {
    closeUserGroupManageRequestModal,
    getCurrentTeamId,
    isUserGroupManageRequestModalOpen,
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

type Action = 'add' | 'remove' | 'modify';

const ACTIONS: Array<[Action, string]> = [
    ['add', 'Add members'],
    ['remove', 'Remove members'],
    ['modify', 'Edit details'],
];

function groupPlaceholder(loading: boolean, count: number): string {
    if (loading) {
        return 'Loading…';
    }
    if (count) {
        return 'Select a group…';
    }
    return 'No custom groups found';
}

export const RequestUserGroupManageModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isUserGroupManageRequestModalOpen);
    const teamId = useSelector((state: GlobalState) => getCurrentTeamId(state));

    const [groups, setGroups] = useState<ManageableUserGroup[]>([]);

    // Start true so the first paint does not flash "No custom groups found".
    const [groupsLoading, setGroupsLoading] = useState(true);
    const [loadError, setLoadError] = useState('');
    const [groupId, setGroupId] = useState('');
    const [action, setAction] = useState<Action>('add');
    const [membersText, setMembersText] = useState('');
    const [newDisplayName, setNewDisplayName] = useState('');
    const [newDescription, setNewDescription] = useState('');

    // setDescription mirrors the server's set_description flag: the new
    // description (including an empty one, to clear it) is only applied when
    // this is checked. An unchecked box leaves the current description alone.
    const [setDescription, setSetDescription] = useState(false);
    const [reason, setReason] = useState('');
    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const resetForm = () => {
        setGroupId('');
        setAction('add');
        setMembersText('');
        setNewDisplayName('');
        setNewDescription('');
        setSetDescription(false);
        setReason('');
        setError('');
        setSuccess('');
        setSubmitting(false);
    };

    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }
        resetForm();
        let cancelled = false;
        setGroupsLoading(true);
        setLoadError('');
        fetchManageableUserGroups().then((list) => {
            if (cancelled) {
                return;
            }
            setGroups(list);
            setGroupsLoading(false);
            if (list.length === 1) {
                setGroupId(list[0].id);
            }
        }).catch(() => {
            if (!cancelled) {
                setLoadError('Could not load the user groups. Try again.');
                setGroupsLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [isOpen]);

    const close = () => {
        if (submitting) {
            return;
        }
        resetForm();
        dispatch(closeUserGroupManageRequestModal());
    };
    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    if (!isOpen) {
        return null;
    }

    const submit = async () => {
        if (!groupId) {
            setError('Pick a user group.');
            return;
        }

        const payload: UserGroupManagePayload = {
            group_id: groupId,
            action,
            reason: reason.trim() || undefined,
        };

        if (action === 'add' || action === 'remove') {
            const nominees = parseUsernames(membersText);
            if (nominees.length === 0) {
                setError('Pick at least one person.');
                return;
            }
            payload.nominees = nominees;
        } else {
            const displayName = newDisplayName.trim();
            if (!displayName && !setDescription) {
                setError('Provide a new display name and/or description to change.');
                return;
            }
            if (displayName) {
                payload.new_display_name = displayName;
            }
            if (setDescription) {
                payload.set_description = true;
                payload.new_description = newDescription.trim();
            }
        }

        setSubmitting(true);
        setError('');
        try {
            const result = await submitUserGroupManageRequest(payload);
            if (result.error) {
                setError(result.error);
                return;
            }
            setSuccess(result.message || 'Your user group update request has been submitted.');
        } catch {
            setError('Could not reach the server. Please check your connection and try again.');
        } finally {
            setSubmitting(false);
        }
    };

    const isMembers = action === 'add' || action === 'remove';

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
                aria-labelledby='rugm-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <h3
                    id='rugm-title'
                    style={{marginTop: 0}}
                >{'Manage a User Group'}</h3>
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
                            {'Request a change to an existing custom user group. '}
                            {'A System Admin (or approval-team Team Admin when that setting is on) will review the request.'}
                        </p>
                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='rugm-group'
                            >{'User group'}</label>
                            {loadError ? (
                                <p
                                    style={{color: 'var(--error-text, #d24b4e)'}}
                                    role='alert'
                                >{loadError}</p>
                            ) : (
                                <select
                                    id='rugm-group'
                                    className='form-control'
                                    value={groupId}
                                    onChange={(e) => setGroupId(e.target.value)}
                                    disabled={groupsLoading || submitting}
                                >
                                    <option value=''>{groupPlaceholder(groupsLoading, groups.length)}</option>
                                    {groups.map((g) => (
                                        <option
                                            key={g.id}
                                            value={g.id}
                                        >{`${g.display_name} (@${g.name})`}</option>
                                    ))}
                                </select>
                            )}
                        </div>

                        <div style={radioRowStyle}>
                            {ACTIONS.map(([value, label]) => (
                                <label
                                    key={value}
                                    style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}
                                >
                                    <input
                                        type='radio'
                                        name='rugm-action'
                                        checked={action === value}
                                        disabled={submitting}
                                        onChange={() => {
                                            setAction(value);
                                            setError('');
                                        }}
                                    />
                                    {label}
                                </label>
                            ))}
                        </div>

                        {isMembers ? (
                            <div style={fieldStyle}>
                                <label style={labelStyle}>
                                    {action === 'add' ? 'People to add' : 'People to remove'}
                                </label>
                                <MemberPicker
                                    value={membersText}
                                    teamId={teamId}
                                    onChange={setMembersText}
                                    disabled={submitting}
                                    placeholder='Type a username — Tab / Enter to add'
                                />
                            </div>
                        ) : (
                            <>
                                <div style={fieldStyle}>
                                    <label
                                        style={labelStyle}
                                        htmlFor='rugm-display-name'
                                    >{'New display name (optional)'}</label>
                                    <input
                                        id='rugm-display-name'
                                        className='form-control'
                                        value={newDisplayName}
                                        onChange={(e) => setNewDisplayName(e.target.value)}
                                        disabled={submitting}
                                        placeholder='Leave blank to keep the current name'
                                    />
                                </div>
                                <div style={fieldStyle}>
                                    <label style={{...labelStyle, display: 'flex', alignItems: 'center', gap: 8, fontWeight: 400}}>
                                        <input
                                            type='checkbox'
                                            checked={setDescription}
                                            disabled={submitting}
                                            onChange={(e) => setSetDescription(e.target.checked)}
                                        />
                                        {'Change the description'}
                                    </label>
                                    {setDescription ? (
                                        <>
                                            <label
                                                style={{...labelStyle, marginTop: 8}}
                                                htmlFor='rugm-description'
                                            >{'New description'}</label>
                                            <textarea
                                                id='rugm-description'
                                                className='form-control'
                                                rows={2}
                                                value={newDescription}
                                                onChange={(e) => setNewDescription(e.target.value)}
                                                disabled={submitting}
                                            />
                                            <small style={{opacity: 0.7}}>
                                                {'Leave empty to clear the current description.'}
                                            </small>
                                        </>
                                    ) : null}
                                </div>
                            </>
                        )}

                        <div style={fieldStyle}>
                            <label
                                style={labelStyle}
                                htmlFor='rugm-reason'
                            >{'Reason (optional)'}</label>
                            <textarea
                                id='rugm-reason'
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
                                disabled={submitting || !groupId}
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
