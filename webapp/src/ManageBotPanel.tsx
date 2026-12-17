import React, {useEffect, useRef, useState} from 'react';

import {ChipMultiSelect} from './ChipMultiSelect';
import {
    fetchBotHomeChannels,
    fetchBotHomeTeams,
    fetchBotMembershipChannels,
    fetchOwnedBots,
    submitBotManageRequest,
} from './client';
import type {BotHomeChannel, BotHomeTeam, BotManagePayload, BotWebhookSpec, OwnedBot} from './client';
import {channelLabel, MAX_BOT_WEBHOOKS, validateWebhookDrafts, WebhookBuilder} from './WebhookBuilder';
import type {WebhookDraft} from './WebhookBuilder';

// Matches server maxBotJoinTeams / maxBotJoinChannels (extras beyond home).
const MAX_BOT_JOIN_TEAMS = 20;
const MAX_BOT_JOIN_CHANNELS = 20;

const fieldStyle: React.CSSProperties = {marginBottom: 16};
const sectionStyle: React.CSSProperties = {
    borderTop: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
    paddingTop: 16,
    marginTop: 8,
    marginBottom: 16,
};
const subFieldStyle: React.CSSProperties = {marginTop: 12};
const checkLabelStyle: React.CSSProperties = {display: 'flex', alignItems: 'center', gap: 8, cursor: 'pointer', fontWeight: 600};

function ownedBotsPlaceholder(loading: boolean, count: number): string {
    if (loading) {
        return 'Loading…';
    }
    if (count) {
        return 'Select a bot…';
    }
    return 'You do not own any Request Hub bots';
}

function addChannelPlaceholder(hasTeams: boolean, loading: boolean): string {
    if (!hasTeams) {
        return 'Add a team first…';
    }
    if (loading) {
        return 'Loading channels…';
    }
    return 'Add a channel…';
}

type Props = {
    onClose: () => void;

    // Fired once the update request is accepted so the parent can drop the
    // create/manage mode radios and leave only Close.
    onSubmitted?: () => void;
};

// ManageBotPanel is the "Update a bot I own" body of the bot request modal. The
// picker lists only bots the caller owns (server-enforced, owner-only). Each
// action — issue/rotate token, add webhooks, add/remove channels, change home,
// disable — is optional; the server requires at least one and runs the same
// two-step approval as a new bot. Hooks can only target channels the bot is (or
// will be) a member of, so the eligible set is its live membership plus any
// channels added on this ticket, minus any removed.
export const ManageBotPanel: React.FC<Props> = ({onClose, onSubmitted}) => {
    const [ownedBots, setOwnedBots] = useState<OwnedBot[]>([]);
    const [ownedLoading, setOwnedLoading] = useState(true);
    const [ownedError, setOwnedError] = useState('');
    const [botId, setBotId] = useState('');

    const [membership, setMembership] = useState<BotHomeChannel[]>([]);
    const [membershipLoading, setMembershipLoading] = useState(false);
    const [membershipError, setMembershipError] = useState('');

    const [teams, setTeams] = useState<BotHomeTeam[]>([]);
    const [loadingTeams, setLoadingTeams] = useState(false);
    const [addTeamIds, setAddTeamIds] = useState<string[]>([]);
    const [addChannels, setAddChannels] = useState<BotHomeChannel[]>([]);
    const [loadingAddChannels, setLoadingAddChannels] = useState(false);
    const [addChannelIds, setAddChannelIds] = useState<string[]>([]);
    const [removeChannelIds, setRemoveChannelIds] = useState<string[]>([]);

    const [issueToken, setIssueToken] = useState(false);
    const [membershipOpen, setMembershipOpen] = useState(false);
    const [webhooks, setWebhooks] = useState<WebhookDraft[]>([]);
    const [changeHome, setChangeHome] = useState(false);
    const [homeChannelId, setHomeChannelId] = useState('');
    const [disableBot, setDisableBot] = useState(false);

    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    // The panel unmounts when the mode toggles back to "new bot" or the modal
    // closes; a submit in flight must not setState on the unmounted component.
    const mountedRef = useRef(true);
    useEffect(() => () => {
        mountedRef.current = false;
    }, []);

    useEffect(() => {
        let cancelled = false;
        setOwnedLoading(true);
        fetchOwnedBots().then((list) => {
            if (cancelled) {
                return;
            }
            setOwnedBots(list);
            setOwnedError('');
            if (list.length === 1) {
                setBotId(list[0].bot_user_id);
            }
        }).catch(() => {
            if (!cancelled) {
                setOwnedError('Could not load your bots. Try again.');
            }
        }).finally(() => {
            if (!cancelled) {
                setOwnedLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, []);

    useEffect(() => {
        let cancelled = false;
        setLoadingTeams(true);
        fetchBotHomeTeams().then((list) => {
            if (!cancelled) {
                setTeams(list);
            }
        }).catch(() => {
            // Add-membership is optional; a teams failure just leaves it empty.
        }).finally(() => {
            if (!cancelled) {
                setLoadingTeams(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, []);

    // Picking a different bot clears every per-bot choice and reloads its live
    // membership.
    useEffect(() => {
        setIssueToken(false);
        setMembershipOpen(false);
        setWebhooks([]);
        setAddTeamIds([]);
        setAddChannelIds([]);
        setRemoveChannelIds([]);
        setChangeHome(false);
        setHomeChannelId('');
        setDisableBot(false);
        setError('');
        if (!botId) {
            setMembership([]);
            setMembershipError('');
            setMembershipLoading(false);
            return undefined;
        }
        let cancelled = false;
        setMembershipLoading(true);
        setMembershipError('');
        fetchBotMembershipChannels(botId).then((list) => {
            if (!cancelled) {
                setMembership(list);
            }
        }).catch(() => {
            if (!cancelled) {
                setMembershipError('Could not load the bot\u2019s channels. Webhooks and removals may be unavailable.');
            }
        }).finally(() => {
            if (!cancelled) {
                setMembershipLoading(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [botId]);

    useEffect(() => {
        if (addTeamIds.length === 0) {
            setAddChannels([]);
            setAddChannelIds([]);
            setLoadingAddChannels(false);
            return undefined;
        }
        let cancelled = false;
        setLoadingAddChannels(true);
        Promise.allSettled(addTeamIds.map((id) => fetchBotHomeChannels(id))).then((results) => {
            if (cancelled) {
                return;
            }
            const merged: BotHomeChannel[] = [];
            const seen = new Set<string>();
            results.forEach((result, i) => {
                if (result.status !== 'fulfilled') {
                    return;
                }
                const teamId = addTeamIds[i];
                result.value.forEach((ch) => {
                    if (seen.has(ch.id)) {
                        return;
                    }
                    seen.add(ch.id);
                    merged.push({...ch, team_id: ch.team_id || teamId});
                });
            });
            setAddChannels(merged);
            setAddChannelIds((prev) => prev.filter((id) => seen.has(id)));
        }).finally(() => {
            if (!cancelled) {
                setLoadingAddChannels(false);
            }
        });
        return () => {
            cancelled = true;
        };
    }, [addTeamIds.join(',')]);

    const selectedBot = ownedBots.find((b) => b.bot_user_id === botId);

    // Eligible hook / home channels: live membership plus channels added on this
    // ticket, minus any being removed. Deduped by id, keeping membership first.
    const addedChannels = addChannels.filter((c) => addChannelIds.includes(c.id));
    const eligibleById = new Map<string, BotHomeChannel>();
    for (const c of membership) {
        eligibleById.set(c.id, c);
    }
    for (const c of addedChannels) {
        if (!eligibleById.has(c.id)) {
            eligibleById.set(c.id, c);
        }
    }
    for (const id of removeChannelIds) {
        eligibleById.delete(id);
    }
    const eligibleChannels = [...eligibleById.values()];

    const send = async (payload: BotManagePayload) => {
        setSubmitting(true);
        setError('');
        try {
            const result = await submitBotManageRequest(payload);
            if (!mountedRef.current) {
                return;
            }
            if (result.error) {
                setError(result.error);
                return;
            }
            setSuccess(result.message || 'Your bot update request has been submitted for approval.');
            onSubmitted?.();
        } catch {
            if (mountedRef.current) {
                setError('Could not reach the server. Please check your connection and try again.');
            }
        } finally {
            if (mountedRef.current) {
                setSubmitting(false);
            }
        }
    };

    const submit = async () => {
        if (submitting) {
            return;
        }
        if (!botId) {
            setError('Pick the bot to update.');
            return;
        }

        // Disabling is destructive and exclusive; other actions are ignored.
        if (disableBot) {
            await send({bot_user_id: botId, disable_bot: true});
            return;
        }

        const whErr = validateWebhookDrafts(webhooks, eligibleChannels);
        if (whErr) {
            setError(whErr);
            return;
        }

        let homeTeamId = '';
        if (changeHome) {
            if (!homeChannelId) {
                setError('Pick the new home channel.');
                return;
            }
            homeTeamId = eligibleChannels.find((c) => c.id === homeChannelId)?.team_id || '';
        }

        const webhookSpecs: BotWebhookSpec[] = webhooks.map((row) => ({
            type: row.type,
            channel_id: row.channelId,
            display_name: row.displayName.trim() || undefined,
            description: row.description.trim() || undefined,
            username: row.username.trim() || undefined,
            callback_url: row.type === 'outgoing' ? row.callbackURL.trim() : undefined,
        }));

        const payload: BotManagePayload = {
            bot_user_id: botId,
            issue_token: issueToken || undefined,
            webhooks: webhookSpecs.length ? webhookSpecs : undefined,
            join_team_ids: addTeamIds.length ? addTeamIds : undefined,
            join_channel_ids: addChannelIds.length ? addChannelIds : undefined,
            remove_channel_ids: removeChannelIds.length ? removeChannelIds : undefined,
            home_team_id: changeHome ? homeTeamId : undefined,
            home_channel_id: changeHome ? homeChannelId : undefined,
        };

        const hasAction = Boolean(
            payload.issue_token || payload.webhooks || payload.join_team_ids ||
            payload.join_channel_ids || payload.remove_channel_ids || payload.home_channel_id,
        );
        if (!hasAction) {
            setError('Pick at least one change to request.');
            return;
        }

        await send(payload);
    };

    if (success) {
        return (
            <div>
                <div
                    className='alert alert-success'
                    style={{marginBottom: 16}}
                >{success}</div>
                <div style={{textAlign: 'right'}}>
                    <button
                        className='btn btn-primary'
                        onClick={onClose}
                    >{'Close'}</button>
                </div>
            </div>
        );
    }

    return (
        <div>
            <p style={{opacity: 0.72, marginTop: 0}}>
                {'Updating a bot you own needs a security approval and a system approval from two different people. New tokens and webhook secrets are delivered to you by DM after approval.'}
            </p>

            <div style={fieldStyle}>
                <label htmlFor='manage-bot'>{'Bot'}</label>
                {ownedError ? (
                    <div
                        className='alert alert-danger'
                        role='alert'
                    >{ownedError}</div>
                ) : (
                    <select
                        id='manage-bot'
                        className='form-control'
                        value={botId}
                        disabled={ownedLoading}
                        onChange={(e) => setBotId(e.target.value)}
                    >
                        <option value=''>{ownedBotsPlaceholder(ownedLoading, ownedBots.length)}</option>
                        {ownedBots.map((b) => (
                            <option
                                key={b.bot_user_id}
                                value={b.bot_user_id}
                            >{`${b.display_name} (@${b.username})`}</option>
                        ))}
                    </select>
                )}
                <small style={{opacity: 0.6}}>{'Only bots you own and that Request Hub manages are listed.'}</small>
            </div>

            {botId ? (
                <>
                    {membershipError ? <div
                        className='alert alert-danger'
                        style={{marginBottom: 16}}
                                       >{membershipError}</div> : null}

                    <div style={sectionStyle}>
                        <label style={checkLabelStyle}>
                            <input
                                type='checkbox'
                                checked={disableBot}
                                disabled={submitting}
                                onChange={(e) => setDisableBot(e.target.checked)}
                            />
                            {'Disable this bot'}
                        </label>
                        <small style={{display: 'block', opacity: 0.6, marginTop: 6}}>
                            {'Deactivates the bot on approval; anything using its tokens stops working. The other changes below are ignored while this is checked.'}
                        </small>
                    </div>

                    {disableBot ? null : (
                        <>
                            <div style={sectionStyle}>
                                <label style={checkLabelStyle}>
                                    <input
                                        type='checkbox'
                                        checked={issueToken}
                                        disabled={submitting}
                                        onChange={(e) => setIssueToken(e.target.checked)}
                                    />
                                    {'Issue / rotate access token'}
                                </label>
                                {issueToken ? (
                                    <small style={{display: 'block', opacity: 0.6, marginTop: 6}}>
                                        {'Creates a new token with the configured bot token lifetime and the usual expiry reminders. Your previous token stays valid until you revoke it.'}
                                    </small>
                                ) : null}
                            </div>

                            <div style={sectionStyle}>
                                <div style={{fontWeight: 600, marginBottom: 6}}>{'Channel membership (optional)'}</div>
                                <small style={{display: 'block', opacity: 0.6, marginBottom: 10}}>
                                    {'Add the bot to more teams and channels, or remove it from channels it is in. Channels you add become eligible webhook targets below.'}
                                </small>
                                {membershipOpen ? (
                                    <>
                                        <ChipMultiSelect
                                            id='manage-add-teams'
                                            label='Add to teams'
                                            options={teams.map((t) => ({id: t.id, label: t.display_name || t.name}))}
                                            selectedIds={addTeamIds}
                                            onChange={(ids) => setAddTeamIds(ids.slice(0, MAX_BOT_JOIN_TEAMS))}
                                            disabled={submitting}
                                            loading={loadingTeams}
                                            placeholder={loadingTeams ? 'Loading teams…' : 'Add a team…'}
                                            help='Teams you belong to. The bot joins each on approval.'
                                        />
                                        <ChipMultiSelect
                                            id='manage-add-channels'
                                            label='Add to channels'
                                            options={addChannels.map((c) => {
                                                const teamName = teams.find((t) => t.id === c.team_id)?.display_name ||
                                                    teams.find((t) => t.id === c.team_id)?.name;
                                                return {id: c.id, label: `~${c.name}`, menuLabel: channelLabel(c, teamName)};
                                            })}
                                            selectedIds={addChannelIds}
                                            onChange={(ids) => setAddChannelIds(ids.slice(0, MAX_BOT_JOIN_CHANNELS))}
                                            disabled={submitting || addTeamIds.length === 0}
                                            loading={loadingAddChannels}
                                            placeholder={addChannelPlaceholder(addTeamIds.length > 0, loadingAddChannels)}
                                            help='Channels on the teams above for the bot to join.'
                                        />
                                        <ChipMultiSelect
                                            id='manage-remove-channels'
                                            label='Remove from channels'
                                            options={membership.map((c) => ({id: c.id, label: `~${c.name}`, menuLabel: channelLabel(c)}))}
                                            selectedIds={removeChannelIds}
                                            onChange={setRemoveChannelIds}
                                            disabled={submitting || membershipLoading || membership.length === 0}
                                            loading={membershipLoading}
                                            placeholder={membership.length ? 'Remove a channel…' : 'No current channels'}
                                            help='Channels the bot is in now. Removing one also drops it as a webhook target.'
                                        />
                                        <button
                                            type='button'
                                            className='btn btn-tertiary btn-sm'
                                            style={{marginTop: 8}}
                                            disabled={submitting}
                                            onClick={() => {
                                                setMembershipOpen(false);
                                                setAddTeamIds([]);
                                                setAddChannelIds([]);
                                                setRemoveChannelIds([]);
                                            }}
                                        >{'Remove channel membership changes'}</button>
                                    </>
                                ) : (
                                    <button
                                        type='button'
                                        className='btn btn-tertiary btn-sm'
                                        disabled={submitting}
                                        onClick={() => setMembershipOpen(true)}
                                    >{'Add channel membership…'}</button>
                                )}
                            </div>

                            <WebhookBuilder
                                webhooks={webhooks}
                                onChange={setWebhooks}
                                channelOptions={eligibleChannels}
                                disabled={submitting}
                                usernameForPlaceholder={selectedBot?.username || ''}
                                wrapperStyle={sectionStyle}
                                helpText={`Add up to ${MAX_BOT_WEBHOOKS} webhooks. Each channel must be one the bot is a member of — its current channels, plus any you add above. Outgoing hooks need a public channel and callback URL.`}
                                emptyChannelText='The bot is not in an eligible channel yet'
                            />

                            <div style={sectionStyle}>
                                <label style={checkLabelStyle}>
                                    <input
                                        type='checkbox'
                                        checked={changeHome}
                                        disabled={submitting}
                                        onChange={(e) => {
                                            setChangeHome(e.target.checked);
                                            if (!e.target.checked) {
                                                setHomeChannelId('');
                                            }
                                        }}
                                    />
                                    {'Change home channel'}
                                </label>
                                {changeHome ? (
                                    <div style={subFieldStyle}>
                                        <label htmlFor='manage-home'>{'New home channel'}</label>
                                        <select
                                            id='manage-home'
                                            className='form-control'
                                            value={homeChannelId}
                                            disabled={submitting || eligibleChannels.length === 0}
                                            onChange={(e) => setHomeChannelId(e.target.value)}
                                        >
                                            <option value=''>{eligibleChannels.length ? 'Pick a channel…' : 'Add or keep a channel first'}</option>
                                            {eligibleChannels.map((c) => (
                                                <option
                                                    key={c.id}
                                                    value={c.id}
                                                >{channelLabel(c)}</option>
                                            ))}
                                        </select>
                                        <small style={{opacity: 0.6}}>{'The new home must be a channel the bot will be a member of.'}</small>
                                    </div>
                                ) : null}
                            </div>
                        </>
                    )}
                </>
            ) : null}

            {error ? <div
                className='alert alert-danger'
                role='alert'
                style={{marginBottom: 16}}
                     >{error}</div> : null}
            <div style={{textAlign: 'right'}}>
                <button
                    className='btn btn-tertiary'
                    style={{marginRight: 8}}
                    onClick={onClose}
                    disabled={submitting}
                >{'Cancel'}</button>
                <button
                    className='btn btn-primary'
                    onClick={submit}
                    disabled={submitting || !botId || ownedLoading}
                >{submitting ? 'Submitting…' : 'Submit request'}</button>
            </div>
        </div>
    );
};
