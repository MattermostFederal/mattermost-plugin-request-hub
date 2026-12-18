import React, {useEffect, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {
    fetchManageableUserGroups,
    submitUserGroupManageRequest,
    submitUserGroupRequest,
} from './client';
import type {ManageableUserGroup} from './client';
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

type Mode = 'create' | 'manage';
type ManageAction = 'add' | 'remove' | 'modify';

export const RequestUserGroupModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isUserGroupRequestModalOpen);
    const teamId = useSelector((state: GlobalState) => getCurrentTeamId(state));

    const [mode, setMode] = useState<Mode>('create');

    // Create fields
    const [displayName, setDisplayName] = useState('');
    const [handle, setHandle] = useState('');
    const [membersText, setMembersText] = useState('');
    const [reason, setReason] = useState('');

    // Manage fields
    const [groups, setGroups] = useState<ManageableUserGroup[]>([]);
    const [groupsLoading, setGroupsLoading] = useState(true);
    const [loadError, setLoadError] = useState('');
    const [groupId, setGroupId] = useState('');
    const [action, setAction] = useState<ManageAction>('add');
    const [newDisplayName, setNewDisplayName] = useState('');
    const [newDescription, setNewDescription] = useState('');
    const [setDescription, setSetDescription] = useState(false);

    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const reset = () => {
        setMode('create');
        setDisplayName('');
        setHandle('');
        setMembersText('');
        setReason('');
        setGroups([]);
        setGroupsLoading(true);
        setLoadError('');
        setGroupId('');
        setAction('add');
        setNewDisplayName('');
        setNewDescription('');
        setSetDescription(false);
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

    useEffect(() => {
        if (!isOpen || mode !== 'manage') {
            return undefined;
        }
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
    }, [isOpen, mode]);

    if (!isOpen) {
        return null;
    }

    const submitCreate = async () => {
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

    const submitManage = async () => {
        if (!groupId) {
            setError('Pick a user group.');
            return;
        }
        if ((action === 'add' || action === 'remove') && parseUsernames(membersText).length === 0) {
            setError('Pick at least one person.');
            return;
        }
        if (action === 'modify' && !newDisplayName.trim() && !setDescription) {
            setError('Provide a new display name and/or check “Change the description”.');
            return;
        }

        setSubmitting(true);
        setError('');
        try {
            const result = await submitUserGroupManageRequest({
                group_id: groupId,
                action,
                nominees: (action === 'add' || action === 'remove') ? parseUsernames(membersText) : undefined,
                new_display_name: action === 'modify' && newDisplayName.trim() ? newDisplayName.trim() : undefined,
                new_description: action === 'modify' && setDescription ? newDescription : undefined,
                set_description: action === 'modify' ? setDescription : undefined,
                reason: reason.trim() || undefined,
            });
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

    const title = mode === 'manage' ? 'Update a User Group' : 'Request a User Group';

    const actionLabels: Record<ManageAction, string> = {
        add: 'Add members',
        remove: 'Remove members',
        modify: 'Edit details',
    };
    const actionLabel = (a: ManageAction): string => actionLabels[a];

    let body: React.ReactNode;
    if (success) {
        body = (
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
        );
    } else if (mode === 'create') {
        body = (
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
                        placeholder='Development Team'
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
                        placeholder='dev-team'
                    />
                    <small style={{opacity: 0.7}}>
                        {'Lowercase letters, numbers, dots, dashes and underscores.'}
                    </small>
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
                    >{'Reason for creation (optional)'}</label>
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
                        onClick={submitCreate}
                        disabled={submitting}
                    >
                        {submitting ? 'Submitting…' : 'Submit request'}
                    </button>
                </div>
            </div>
        );
    } else {
        let manageContent: React.ReactNode;
        if (groupsLoading) {
            manageContent = <p style={{opacity: 0.7}}>{'Loading groups…'}</p>;
        } else if (loadError) {
            manageContent = (
                <div
                    className='alert alert-danger'
                    role='alert'
                >{loadError}</div>
            );
        } else if (groups.length === 0) {
            manageContent = (
                <p style={{opacity: 0.8}}>
                    {'No custom groups are available to manage. Request a new group first, or ask a System Admin.'}
                </p>
            );
        } else {
            manageContent = (
                <>
                    <div style={fieldStyle}>
                        <label
                            style={labelStyle}
                            htmlFor='rug-group'
                        >{'User group'}</label>
                        <select
                            id='rug-group'
                            className='form-control'
                            value={groupId}
                            onChange={(e) => setGroupId(e.target.value)}
                            disabled={submitting}
                        >
                            <option value=''>{'Select a group…'}</option>
                            {groups.map((g) => (
                                <option
                                    key={g.id}
                                    value={g.id}
                                >
                                    {`${g.display_name} (@${g.name})`}
                                </option>
                            ))}
                        </select>
                    </div>
                    <div style={fieldStyle}>
                        <span style={labelStyle}>{'What to change'}</span>
                        {(['add', 'remove', 'modify'] as ManageAction[]).map((a) => (
                            <label
                                key={a}
                                style={{display: 'flex', alignItems: 'center', gap: 8, marginBottom: 6, fontWeight: 400, cursor: 'pointer'}}
                            >
                                <input
                                    type='radio'
                                    name='rug-action'
                                    checked={action === a}
                                    disabled={submitting}
                                    onChange={() => {
                                        setAction(a);
                                        setError('');
                                    }}
                                />
                                {actionLabel(a)}
                            </label>
                        ))}
                    </div>
                    {(action === 'add' || action === 'remove') && (
                        <div style={fieldStyle}>
                            <label style={labelStyle}>
                                {action === 'add' ? 'Members to add' : 'Members to remove'}
                            </label>
                            <MemberPicker
                                value={membersText}
                                teamId={teamId}
                                onChange={setMembersText}
                                disabled={submitting}
                                placeholder='Type a username — Tab / Enter to add'
                            />
                        </div>
                    )}
                    {action === 'modify' && (
                        <>
                            <div style={fieldStyle}>
                                <label
                                    style={labelStyle}
                                    htmlFor='rug-new-display-name'
                                >{'New display name (optional)'}</label>
                                <input
                                    id='rug-new-display-name'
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
                                            htmlFor='rug-new-description'
                                        >{'New description'}</label>
                                        <textarea
                                            id='rug-new-description'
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
                            htmlFor='rug-manage-reason'
                        >{'Reason (optional)'}</label>
                        <textarea
                            id='rug-manage-reason'
                            className='form-control'
                            rows={3}
                            value={reason}
                            onChange={(e) => setReason(e.target.value)}
                            disabled={submitting}
                        />
                    </div>
                </>
            );
        }

        body = (
            <div>
                <p style={{opacity: 0.8}}>
                    {'Add or remove members, or edit the display name and description. '}
                    {'A System Admin (or approval-team Team Admin when that setting is on) will review the request.'}
                </p>
                {manageContent}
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
                        onClick={submitManage}
                        disabled={submitting || groupsLoading || Boolean(loadError) || groups.length === 0}
                    >
                        {submitting ? 'Submitting…' : 'Submit request'}
                    </button>
                </div>
            </div>
        );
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
                aria-labelledby='rug-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <h3
                    id='rug-title'
                    style={{marginTop: 0}}
                >{title}</h3>

                {!success && (
                    <div style={{display: 'flex', gap: 16, flexWrap: 'wrap', marginBottom: 16}}>
                        <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
                            <input
                                type='radio'
                                name='user-group-mode'
                                checked={mode === 'create'}
                                disabled={submitting}
                                onChange={() => {
                                    setMode('create');
                                    setError('');
                                }}
                            />
                            {'Request a new group'}
                        </label>
                        <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
                            <input
                                type='radio'
                                name='user-group-mode'
                                checked={mode === 'manage'}
                                disabled={submitting}
                                onChange={() => {
                                    setMode('manage');
                                    setError('');
                                }}
                            />
                            {'Update an existing group'}
                        </label>
                    </div>
                )}

                {body}
            </div>
        </div>
    );
};
