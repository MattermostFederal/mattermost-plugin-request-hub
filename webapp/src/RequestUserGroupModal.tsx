import React, {useEffect, useRef, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {
    fetchManageableUserGroups,
    submitUserGroupManageRequest,
    submitUserGroupRequest,
} from './client';
import type {ManageableUserGroup} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {MemberPicker, parseUsernames} from './MemberPicker';
import type {MemberPickerHandle} from './MemberPicker';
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
type ManageAction = 'add' | 'remove';

export const RequestUserGroupModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isUserGroupRequestModalOpen);
    const teamId = useSelector((state: GlobalState) => getCurrentTeamId(state));
    const membersPickerRef = useRef<MemberPickerHandle>(null);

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

    const flushedMembers = (): string[] => {
        const raw = membersPickerRef.current?.flush() ?? membersText;
        setMembersText(raw);
        return parseUsernames(raw);
    };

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
        const members = flushedMembers();
        if (members.length === 0) {
            setError('Add at least one member. A user group needs people in it.');
            return;
        }

        setSubmitting(true);
        setError('');
        try {
            const result = await submitUserGroupRequest({
                display_name: displayName.trim(),
                name,
                members,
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
        const members = flushedMembers();
        if (members.length === 0) {
            setError('Pick at least one person.');
            return;
        }

        setSubmitting(true);
        setError('');
        try {
            const result = await submitUserGroupManageRequest({
                group_id: groupId,
                action,
                nominees: members,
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
    };

    const reasonField = (id: string, label: string) => (
        <div style={fieldStyle}>
            <label
                style={labelStyle}
                htmlFor={id}
            >{label}</label>
            <textarea
                id={id}
                className='form-control'
                rows={3}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                disabled={submitting}
            />
        </div>
    );

    const footer = (disabled: boolean) => (
        <div style={{textAlign: 'right'}}>
            <button
                type='button'
                className='btn btn-tertiary'
                style={{marginRight: 8}}
                onClick={close}
                disabled={submitting}
            >{'Cancel'}</button>
            <button
                type='submit'
                className='btn btn-primary'
                disabled={submitting || disabled}
            >
                {submitting ? 'Submitting…' : 'Submit request'}
            </button>
        </div>
    );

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
            <form
                onSubmit={(e) => {
                    e.preventDefault();
                    submitCreate();
                }}
            >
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
                        onChange={(e) => {
                            setDisplayName(e.target.value);
                            setError('');
                        }}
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
                        onChange={(e) => {
                            setHandle(e.target.value);
                            setError('');
                        }}
                        disabled={submitting}
                        placeholder='dev-team'
                    />
                    <small style={{opacity: 0.7}}>
                        {'Lowercase letters, numbers, dots, dashes and underscores.'}
                    </small>
                </div>
                <div style={fieldStyle}>
                    <label
                        style={labelStyle}
                        htmlFor='rug-members'
                    >{'Members'}</label>
                    <MemberPicker
                        ref={membersPickerRef}
                        inputId='rug-members'
                        value={membersText}
                        teamId={teamId}
                        onChange={(v) => {
                            setMembersText(v);
                            setError('');
                        }}
                        disabled={submitting}
                        placeholder='Type a username — Tab / Enter to add'
                    />
                </div>
                {reasonField('rug-reason', 'Reason for creation (optional)')}
                {error ? (
                    <div
                        className='alert alert-danger'
                        role='alert'
                        style={{marginBottom: 16}}
                    >{error}</div>
                ) : null}
                {footer(false)}
            </form>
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
                            onChange={(e) => {
                                setGroupId(e.target.value);
                                setError('');
                            }}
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
                        {(['add', 'remove'] as ManageAction[]).map((a) => (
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
                                {actionLabels[a]}
                            </label>
                        ))}
                    </div>
                    <div style={fieldStyle}>
                        <label
                            style={labelStyle}
                            htmlFor='rug-manage-members'
                        >
                            {action === 'add' ? 'Members to add' : 'Members to remove'}
                        </label>
                        <MemberPicker
                            ref={membersPickerRef}
                            inputId='rug-manage-members'
                            value={membersText}
                            teamId={teamId}
                            onChange={(v) => {
                                setMembersText(v);
                                setError('');
                            }}
                            disabled={submitting}
                            placeholder='Type a username — Tab / Enter to add'
                        />
                    </div>
                    {reasonField('rug-manage-reason', 'Reason (optional)')}
                </>
            );
        }

        body = (
            <form
                onSubmit={(e) => {
                    e.preventDefault();
                    submitManage();
                }}
            >
                <p style={{opacity: 0.8}}>
                    {'Add or remove members on a custom user group. '}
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
                {footer(groupsLoading || Boolean(loadError) || groups.length === 0)}
            </form>
        );
    }

    const modeRadio = (value: Mode, label: string) => (
        <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
            <input
                type='radio'
                name='user-group-mode'
                checked={mode === value}
                disabled={submitting}
                onChange={() => {
                    setMode(value);
                    setError('');
                    setMembersText('');
                    setGroupId('');
                }}
            />
            {label}
        </label>
    );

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
                        {modeRadio('create', 'Request a new group')}
                        {modeRadio('manage', 'Update an existing group')}
                    </div>
                )}

                {body}
            </div>
        </div>
    );
};
