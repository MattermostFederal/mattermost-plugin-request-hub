import React, {useEffect, useRef, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {
    botQuestionnaireURL,
    fetchBotForm,
    fetchBotHomeChannels,
    fetchBotHomeTeams,
    submitBotRequest,
    uploadBotQuestionnaire,
} from './client';
import type {BotForm, BotHomeChannel, BotHomeTeam} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {MemberPicker} from './MemberPicker';
import {
    closeBotRequestModal,
    getCurrentChannelId,
    getCurrentTeamId,
    isBotRequestModalOpen,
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
    width: 560,
    maxWidth: '90vw',
    maxHeight: '90vh',
    overflowY: 'auto',
    padding: 24,
    boxShadow: '0 8px 24px rgba(0, 0, 0, 0.24)',
};
const nestedOverlayStyle: React.CSSProperties = {
    ...overlayStyle,
    zIndex: 1060,
    background: 'rgba(0, 0, 0, 0.55)',
};
const termsDialogStyle: React.CSSProperties = {
    ...dialogStyle,
    width: 720,
    maxWidth: '94vw',
    maxHeight: '92vh',
    display: 'flex',
    flexDirection: 'column',
};
const statementStyle: React.CSSProperties = {
    flex: '1 1 auto',
    minHeight: 360,
    maxHeight: 'calc(92vh - 220px)',
    overflowY: 'auto',
    whiteSpace: 'pre-wrap',
    padding: '12px 16px',
    marginBottom: 16,
    border: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
    borderRadius: 4,
    fontSize: 14,
    lineHeight: 1.45,
};
const fieldStyle: React.CSSProperties = {marginBottom: 16};
const sectionStyle: React.CSSProperties = {
    borderTop: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
    paddingTop: 16,
    marginTop: 8,
    marginBottom: 16,
};
const readOnlyFieldStyle: React.CSSProperties = {
    padding: '6px 12px',
    background: 'var(--center-channel-bg)',
    border: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
    borderRadius: 4,
    opacity: 0.7,
};
const subFieldStyle: React.CSSProperties = {marginTop: 12};

const channelLabel = (ch: BotHomeChannel) => {
    const kind = ch.type === 'P' ? 'private' : 'public';
    return `${ch.display_name || ch.name} (~${ch.name}, ${kind})`;
};

const botFormLoading = 'loading';

export const RequestBotModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isBotRequestModalOpen);
    const currentChannelId = useSelector((state: GlobalState) => getCurrentChannelId(state));
    const currentTeamId = useSelector((state: GlobalState) => getCurrentTeamId(state));

    const [username, setUsername] = useState('');
    const [displayName, setDisplayName] = useState('');
    const [purpose, setPurpose] = useState('');
    const [backupOwner, setBackupOwner] = useState('');

    const [teams, setTeams] = useState<BotHomeTeam[]>([]);
    const [channels, setChannels] = useState<BotHomeChannel[]>([]);
    const [homeTeamId, setHomeTeamId] = useState('');
    const [homeChannelId, setHomeChannelId] = useState('');
    const [loadingTeams, setLoadingTeams] = useState(false);
    const [loadingChannels, setLoadingChannels] = useState(false);
    const [homeLoadError, setHomeLoadError] = useState('');

    const [requestToken, setRequestToken] = useState(true);

    const [requestIncomingWebhook, setRequestIncomingWebhook] = useState(false);
    const [incomingWebhookName, setIncomingWebhookName] = useState('');

    const [requestOutgoingWebhook, setRequestOutgoingWebhook] = useState(false);
    const [outgoingWebhookName, setOutgoingWebhookName] = useState('');
    const [outgoingCallbackURL, setOutgoingCallbackURL] = useState('');

    const [botForm, setBotForm] = useState<BotForm | null | typeof botFormLoading>(botFormLoading);
    const [termsOpen, setTermsOpen] = useState(false);
    const [termsAccepted, setTermsAccepted] = useState(false);

    // The bot questionnaire: the form values it was downloaded with, and
    // the staged upload the request will carry.
    const [questionnaireFor, setQuestionnaireFor] = useState('');
    const [questionnaireId, setQuestionnaireId] = useState('');
    const [questionnaireSummary, setQuestionnaireSummary] = useState('');
    const [questionnaireError, setQuestionnaireError] = useState('');
    const [questionnaireUploading, setQuestionnaireUploading] = useState(false);
    const [questionnaireInputKey, setQuestionnaireInputKey] = useState(0);
    const questionnaireUpload = useRef(0);

    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const reset = () => {
        setUsername('');
        setDisplayName('');
        setPurpose('');
        setBackupOwner('');
        setTeams([]);
        setChannels([]);
        setHomeTeamId('');
        setHomeChannelId('');
        setHomeLoadError('');
        setRequestToken(true);
        setRequestIncomingWebhook(false);
        setIncomingWebhookName('');
        setRequestOutgoingWebhook(false);
        setOutgoingWebhookName('');
        setOutgoingCallbackURL('');
        setTermsOpen(false);
        setTermsAccepted(false);
        setQuestionnaireFor('');
        setQuestionnaireId('');
        setQuestionnaireSummary('');
        setQuestionnaireError('');
        setQuestionnaireUploading(false);
        setQuestionnaireInputKey((k) => k + 1);
        questionnaireUpload.current++;
        setError('');
        setSuccess('');
        setSubmitting(false);
    };

    const attachQuestionnaire = async (file: File | undefined) => {
        // A reset (closing the form) or a newer file makes this upload's
        // answer stale: it must not land in the next form.
        const upload = ++questionnaireUpload.current;
        setError('');
        setQuestionnaireId('');
        setQuestionnaireSummary('');
        setQuestionnaireError('');
        if (!file) {
            return;
        }
        setQuestionnaireUploading(true);
        const result = await uploadBotQuestionnaire(file);
        if (upload !== questionnaireUpload.current) {
            return;
        }
        setQuestionnaireUploading(false);
        if (result.error || !result.id) {
            setQuestionnaireError(result.error || 'Could not read the questionnaire. Try again.');
            setQuestionnaireInputKey((k) => k + 1);
            return;
        }
        setQuestionnaireId(result.id);
        setQuestionnaireSummary(`Attached: ${result.answered} of ${result.total} questions answered.`);
    };

    const close = () => {
        reset();
        dispatch(closeBotRequestModal());
    };

    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    // The Terms trap focus while open. They render inside the main dialog,
    // so its trap leaves focus with them and Escape closes only the Terms.
    const termsVisible = termsOpen && botForm !== botFormLoading && Boolean(botForm?.compliance.enabled);
    const cancelTerms = () => {
        setTermsOpen(false);
        setTermsAccepted(false);
    };
    const termsTrap = useDialogFocusTrap(() => {
        if (!submitting) {
            cancelTerms();
        }
    }, termsVisible);

    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }
        let live = true;
        setBotForm(botFormLoading);
        fetchBotForm().then((form) => {
            if (live) {
                setBotForm(form);
            }
        });
        return () => {
            live = false;
        };
    }, [isOpen]);

    useEffect(() => {
        if (!isOpen) {
            return undefined;
        }
        let cancelled = false;
        setLoadingTeams(true);
        setHomeLoadError('');
        fetchBotHomeTeams().
            then((list) => {
                if (cancelled) {
                    return;
                }
                setTeams(list);
                const preferred = list.find((t) => t.id === currentTeamId)?.id || list[0]?.id || '';
                setHomeTeamId(preferred);
            }).
            catch(() => {
                if (!cancelled) {
                    setHomeLoadError('Could not load teams.');
                }
            }).
            finally(() => {
                if (!cancelled) {
                    setLoadingTeams(false);
                }
            });
        return () => {
            cancelled = true;
        };
    }, [isOpen, currentTeamId]);

    useEffect(() => {
        if (!isOpen || !homeTeamId) {
            setChannels([]);
            setHomeChannelId('');
            return undefined;
        }
        let cancelled = false;
        setLoadingChannels(true);
        setHomeChannelId('');
        fetchBotHomeChannels(homeTeamId).
            then((list) => {
                if (cancelled) {
                    return;
                }
                setChannels(list);
                const preferred = list.find((c) => c.id === currentChannelId)?.id || list[0]?.id || '';
                setHomeChannelId(preferred);
            }).
            catch(() => {
                if (!cancelled) {
                    setChannels([]);
                    setHomeLoadError('Could not load channels for that team.');
                }
            }).
            finally(() => {
                if (!cancelled) {
                    setLoadingChannels(false);
                }
            });
        return () => {
            cancelled = true;
        };
    }, [isOpen, homeTeamId, currentChannelId]);

    if (!isOpen) {
        return null;
    }

    const selectedChannel = channels.find((c) => c.id === homeChannelId);
    const homeLabel = selectedChannel ? channelLabel(selectedChannel) : (homeChannelId || 'Select a channel');

    // What the questionnaire is prefilled with. Changing any of it after
    // downloading means the copy no longer matches the request.
    const questionnaireValues = {
        username: username.trim(),
        display_name: displayName.trim(),
        purpose: purpose.trim(),
        team_id: homeTeamId,
        channel_id: homeChannelId,
        backup_owner: backupOwner.trim(),
        token: requestToken,
        incoming: requestIncomingWebhook,
        outgoing: requestOutgoingWebhook,
    };
    const questionnaireKey = JSON.stringify(questionnaireValues);
    const questionnaireReady = Boolean(username.trim() && purpose.trim() && homeTeamId && homeChannelId && backupOwner.trim());

    const handleIncomingWebhookToggle = (checked: boolean) => {
        setRequestIncomingWebhook(checked);
        if (checked && !incomingWebhookName) {
            setIncomingWebhookName(username.trim() ? username.trim() + ' incoming' : '');
        }
    };

    const handleOutgoingWebhookToggle = (checked: boolean) => {
        setRequestOutgoingWebhook(checked);
        if (checked && !outgoingWebhookName) {
            setOutgoingWebhookName(username.trim() ? username.trim() + ' outgoing' : '');
        }
    };

    const validateForm = (): string | null => {
        const u = username.trim().toLowerCase();
        if (!u) {
            return 'A bot username is required.';
        }
        if (u.length < 3 || u.length > 22) {
            return 'Bot username must be 3-22 characters.';
        }
        if (!displayName.trim()) {
            return 'A display name is required.';
        }
        if (botForm === botFormLoading) {
            return 'The form is still loading. Try again in a moment.';
        }
        if (botForm === null) {
            return 'Could not load the Terms and Conditions. Close the form and try again.';
        }
        if (!purpose.trim()) {
            return 'A purpose is required: describe what the bot does and why.';
        }
        if (!homeTeamId || !homeChannelId) {
            return 'Pick a home team and channel.';
        }
        if (!backupOwner.trim()) {
            return 'Pick a backup owner: someone who can look after the bot when you can’t.';
        }
        if (botForm.questionnaire.enabled) {
            if (questionnaireUploading) {
                return 'Wait for the questionnaire to finish uploading.';
            }
            if (botForm.questionnaire.required && !questionnaireId) {
                return 'Attach the completed bot questionnaire.';
            }
        }
        if (requestOutgoingWebhook) {
            if (!outgoingCallbackURL.trim()) {
                return 'A callback URL is required for the outgoing webhook.';
            }
            if (!outgoingCallbackURL.trim().startsWith('http://') && !outgoingCallbackURL.trim().startsWith('https://')) {
                return 'Callback URL must start with http:// or https://.';
            }
        }
        return null;
    };

    const sendRequest = async () => {
        if (botForm === botFormLoading || botForm === null) {
            return;
        }
        setSubmitting(true);
        setError('');
        try {
            const result = await submitBotRequest({
                username: username.trim(),
                display_name: displayName.trim(),
                request_token: requestToken,
                incoming_webhook_channel_id: requestIncomingWebhook ? homeChannelId : undefined,
                incoming_webhook_display_name: requestIncomingWebhook ? incomingWebhookName.trim() : undefined,
                outgoing_webhook_channel_id: requestOutgoingWebhook ? homeChannelId : undefined,
                outgoing_webhook_display_name: requestOutgoingWebhook ? outgoingWebhookName.trim() : undefined,
                outgoing_webhook_callback_url: requestOutgoingWebhook ? outgoingCallbackURL.trim() : undefined,
                purpose: purpose.trim(),
                backup_owner: backupOwner.trim(),
                home_team_id: homeTeamId,
                home_channel_id: homeChannelId,
                ...(botForm.compliance.enabled ? {compliance_accepted: true, compliance_text_hash: botForm.compliance.sha256} : {}),
                ...(questionnaireId ? {questionnaire_id: questionnaireId} : {}),
            });
            if (result.error) {
                setError(result.error);
                return;
            }
            setSuccess(result.message || 'Your bot account request has been submitted.');
        } catch {
            setError('Could not reach the server. Please check your connection and try again.');
        } finally {
            setSubmitting(false);
            setTermsOpen(false);
            setTermsAccepted(false);
        }
    };

    const beginSubmit = () => {
        const validationError = validateForm();
        if (validationError) {
            setError(validationError);
            return;
        }
        setError('');
        if (botForm !== botFormLoading && botForm?.compliance.enabled) {
            setTermsAccepted(false);
            setTermsOpen(true);
            return;
        }
        sendRequest();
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
                aria-labelledby='rb-title'
                tabIndex={-1}
                onKeyDown={onDialogKeyDown}
                onClick={(e) => e.stopPropagation()}
            >
                <h3
                    id='rb-title'
                    style={{marginTop: 0}}
                >{'Request a Bot Account'}</h3>
                <p style={{opacity: 0.72}}>
                    {'Bot account requests need a security approval and a system approval from two different people. The bot is always a regular Mattermost user (never Team Admin or System Admin). On approval it is joined to the home team and channel you pick.'}
                </p>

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
                            <label htmlFor='bot-username'>{'Bot username'}</label>
                            <input
                                id='bot-username'
                                className='form-control'
                                value={username}
                                maxLength={22}
                                placeholder='my-integration-bot'
                                onChange={(e) => setUsername(e.target.value)}
                            />
                            <small style={{opacity: 0.6}}>{'Lowercase letters, numbers, and hyphens only. 3–22 characters.'}</small>
                        </div>
                        <div style={fieldStyle}>
                            <label htmlFor='bot-display-name'>{'Display name'}</label>
                            <input
                                id='bot-display-name'
                                className='form-control'
                                value={displayName}
                                maxLength={64}
                                placeholder='My Integration Bot'
                                onChange={(e) => setDisplayName(e.target.value)}
                            />
                        </div>
                        <div style={fieldStyle}>
                            <label htmlFor='bot-purpose'>{'Purpose'}</label>
                            <textarea
                                id='bot-purpose'
                                className='form-control'
                                value={purpose}
                                maxLength={500}
                                rows={3}
                                placeholder='What the bot does and why'
                                onChange={(e) => setPurpose(e.target.value)}
                            />
                            <small style={{opacity: 0.6}}>{'Required. This also becomes the bot’s Mattermost profile description.'}</small>
                        </div>

                        <div style={fieldStyle}>
                            <label htmlFor='bot-home-team'>{'Home team'}</label>
                            <select
                                id='bot-home-team'
                                className='form-control'
                                value={homeTeamId}
                                disabled={loadingTeams || submitting}
                                onChange={(e) => setHomeTeamId(e.target.value)}
                            >
                                <option value=''>{loadingTeams ? 'Loading teams…' : 'Select a team'}</option>
                                {teams.map((t) => (
                                    <option
                                        key={t.id}
                                        value={t.id}
                                    >{t.display_name || t.name}</option>
                                ))}
                            </select>
                        </div>
                        <div style={fieldStyle}>
                            <label htmlFor='bot-home-channel'>{'Home channel'}</label>
                            <select
                                id='bot-home-channel'
                                className='form-control'
                                value={homeChannelId}
                                disabled={!homeTeamId || loadingChannels || submitting}
                                onChange={(e) => setHomeChannelId(e.target.value)}
                            >
                                <option value=''>{loadingChannels ? 'Loading channels…' : 'Select a channel'}</option>
                                {channels.map((c) => (
                                    <option
                                        key={c.id}
                                        value={c.id}
                                    >{channelLabel(c)}</option>
                                ))}
                            </select>
                            <small style={{opacity: 0.6}}>{'Only teams and channels you belong to. The bot is auto-joined here on approval.'}</small>
                            {homeLoadError ? <div
                                className='alert alert-danger'
                                style={{marginTop: 8}}
                                             >{homeLoadError}</div> : null}
                        </div>
                        <div style={fieldStyle}>
                            <label htmlFor='bot-backup-owner'>{'Backup owner'}</label>
                            <MemberPicker
                                inputId='bot-backup-owner'
                                value={backupOwner}
                                onChange={setBackupOwner}
                                teamId={homeTeamId || undefined}
                                single={true}
                                noBots={true}
                                disabled={!homeTeamId || submitting}
                                placeholder='Type a username'
                            />
                            <small style={{opacity: 0.6}}>{'Someone on the home team, other than you, who can look after the bot when you can’t.'}</small>
                        </div>
                        <div
                            style={fieldStyle}
                            data-testid='bot-mattermost-role'
                        >
                            <div style={{fontWeight: 600, marginBottom: 4}}>{'Mattermost role'}</div>
                            <div>{'Regular user (member)'}</div>
                            <small style={{opacity: 0.6}}>{'Fixed for every bot: never Team Admin or System Admin. Ask for more access separately once the bot exists.'}</small>
                        </div>

                        <div style={sectionStyle}>
                            <label style={{display: 'flex', alignItems: 'center', gap: 8, cursor: 'pointer', fontWeight: 600}}>
                                <input
                                    type='checkbox'
                                    checked={requestToken}
                                    onChange={(e) => setRequestToken(e.target.checked)}
                                />
                                {'Request an access token'}
                            </label>
                            {requestToken && (
                                <small style={{display: 'block', opacity: 0.6, marginTop: 6}}>
                                    {'An access token lets external systems authenticate as this bot. The token is delivered via DM and auto-deletes in ~72 hours.'}
                                </small>
                            )}
                        </div>

                        <div style={sectionStyle}>
                            <label style={{display: 'flex', alignItems: 'center', gap: 8, cursor: 'pointer', fontWeight: 600}}>
                                <input
                                    type='checkbox'
                                    checked={requestIncomingWebhook}
                                    onChange={(e) => handleIncomingWebhookToggle(e.target.checked)}
                                />
                                {'Request an incoming webhook'}
                            </label>
                            {!requestIncomingWebhook && (
                                <small style={{display: 'block', opacity: 0.6, marginTop: 6}}>
                                    {'Posts messages into a channel from an external system via this bot.'}
                                </small>
                            )}
                            {requestIncomingWebhook && (
                                <div style={{marginTop: 12}}>
                                    <div style={subFieldStyle}>
                                        <label htmlFor='iwh-name'>{'Webhook display name'}</label>
                                        <input
                                            id='iwh-name'
                                            className='form-control'
                                            value={incomingWebhookName}
                                            maxLength={64}
                                            placeholder={username.trim() ? username.trim() + ' incoming' : 'my-bot incoming'}
                                            onChange={(e) => setIncomingWebhookName(e.target.value)}
                                        />
                                    </div>
                                    <div style={subFieldStyle}>
                                        <label>{'Target channel'}</label>
                                        <div style={readOnlyFieldStyle}>{homeLabel}</div>
                                    </div>
                                </div>
                            )}
                        </div>

                        <div style={sectionStyle}>
                            <label style={{display: 'flex', alignItems: 'center', gap: 8, cursor: 'pointer', fontWeight: 600}}>
                                <input
                                    type='checkbox'
                                    checked={requestOutgoingWebhook}
                                    onChange={(e) => handleOutgoingWebhookToggle(e.target.checked)}
                                />
                                {'Request an outgoing webhook'}
                            </label>
                            {!requestOutgoingWebhook && (
                                <small style={{display: 'block', opacity: 0.6, marginTop: 6}}>
                                    {'Sends channel messages to an external URL for this bot to process.'}
                                </small>
                            )}
                            {requestOutgoingWebhook && (
                                <div style={{marginTop: 12}}>
                                    <div style={subFieldStyle}>
                                        <label htmlFor='owh-name'>{'Webhook display name'}</label>
                                        <input
                                            id='owh-name'
                                            className='form-control'
                                            value={outgoingWebhookName}
                                            maxLength={64}
                                            placeholder={username.trim() ? username.trim() + ' outgoing' : 'my-bot outgoing'}
                                            onChange={(e) => setOutgoingWebhookName(e.target.value)}
                                        />
                                    </div>
                                    <div style={subFieldStyle}>
                                        <label>{'Source channel'}</label>
                                        <div style={readOnlyFieldStyle}>{homeLabel}</div>
                                    </div>
                                    <div style={subFieldStyle}>
                                        <label htmlFor='owh-callback'>{'Callback URL'}</label>
                                        <input
                                            id='owh-callback'
                                            className='form-control'
                                            value={outgoingCallbackURL}
                                            placeholder='https://your-service.example.com/webhook'
                                            onChange={(e) => setOutgoingCallbackURL(e.target.value)}
                                        />
                                    </div>
                                </div>
                            )}
                        </div>

                        {botForm !== botFormLoading && botForm?.questionnaire.enabled ? (
                            <div style={sectionStyle}>
                                <div style={{fontWeight: 600, marginBottom: 8}}>
                                    {botForm.questionnaire.required ? 'Bot questionnaire' : 'Bot questionnaire (optional)'}
                                </div>
                                <p style={{marginTop: 0}}>
                                    {'Download the questionnaire, answer it in a PDF reader and attach it here. Everything above is filled in for you.'}
                                </p>
                                <div style={fieldStyle}>
                                    {questionnaireReady ? (
                                        <a
                                            className='btn btn-tertiary'
                                            href={botQuestionnaireURL(questionnaireValues)}
                                            download={true}
                                            onClick={() => setQuestionnaireFor(questionnaireKey)}
                                        >{'Download questionnaire'}</a>
                                    ) : (
                                        <small style={{opacity: 0.6}}>{'Fill in the bot username, purpose, home team and channel, and backup owner to download the questionnaire.'}</small>
                                    )}
                                    {questionnaireFor && questionnaireFor !== questionnaireKey ? (
                                        <div
                                            className='alert alert-warning'
                                            style={{marginTop: 8}}
                                        >{'You changed the form after downloading. Download the questionnaire again so it matches.'}</div>
                                    ) : null}
                                </div>
                                <div style={fieldStyle}>
                                    <label htmlFor='bot-questionnaire'>{'Completed questionnaire (PDF)'}</label>
                                    <input
                                        key={questionnaireInputKey}
                                        id='bot-questionnaire'
                                        type='file'
                                        accept='application/pdf,.pdf'
                                        className='form-control'
                                        disabled={questionnaireUploading || submitting}
                                        onChange={(e) => attachQuestionnaire(e.target.files?.[0])}
                                    />
                                    {questionnaireUploading ? <small>{'Reading the questionnaire…'}</small> : null}
                                    {questionnaireSummary ? (
                                        <div
                                            className='alert alert-success'
                                            role='status'
                                            style={{marginTop: 8}}
                                        >{questionnaireSummary}</div>
                                    ) : null}
                                    {questionnaireError ? (
                                        <div
                                            className='alert alert-danger'
                                            role='alert'
                                            style={{marginTop: 8}}
                                        >{questionnaireError}</div>
                                    ) : null}
                                </div>
                            </div>
                        ) : null}

                        {botForm !== botFormLoading && botForm?.compliance.enabled ? (
                            <p style={{opacity: 0.72, marginBottom: 16}}>
                                {'Submitting opens the Terms and Conditions for you to review and agree.'}
                            </p>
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
                                onClick={close}
                                disabled={submitting}
                            >{'Cancel'}</button>
                            <button
                                className='btn btn-primary'
                                onClick={beginSubmit}
                                disabled={submitting}
                            >
                                {submitting ? 'Submitting…' : 'Submit request'}
                            </button>
                        </div>
                    </div>
                )}

                {termsVisible && botForm ? (
                    <div
                        style={nestedOverlayStyle}
                        onClick={(e) => e.stopPropagation()}
                        data-testid='bot-terms-popup'
                    >
                        <div
                            ref={termsTrap.dialogRef}
                            style={termsDialogStyle}
                            role='dialog'
                            aria-modal={true}
                            aria-labelledby='rb-terms-title'
                            tabIndex={-1}
                            onKeyDown={termsTrap.onKeyDown}
                            onClick={(e) => e.stopPropagation()}
                        >
                            <h3
                                id='rb-terms-title'
                                style={{marginTop: 0, marginBottom: 12}}
                            >{'Terms and Conditions'}</h3>
                            <div
                                style={statementStyle}
                                data-testid='bot-compliance-text'
                            >{botForm.compliance.text}</div>
                            <label
                                htmlFor='bot-terms-accept'
                                style={{display: 'flex', alignItems: 'flex-start', gap: 10, marginBottom: 16, fontWeight: 'normal', cursor: 'pointer'}}
                            >
                                <input
                                    id='bot-terms-accept'
                                    type='checkbox'
                                    checked={termsAccepted}
                                    onChange={(e) => setTermsAccepted(e.target.checked)}
                                    disabled={submitting}
                                    style={{marginTop: 3}}
                                    data-testid='bot-terms-checkbox'
                                />
                                <span>{'I have read and agree to the Terms and Conditions above.'}</span>
                            </label>
                            <div style={{textAlign: 'right'}}>
                                <button
                                    className='btn btn-tertiary'
                                    style={{marginRight: 8}}
                                    onClick={cancelTerms}
                                    disabled={submitting}
                                >{'Cancel'}</button>
                                <button
                                    className='btn btn-primary'
                                    onClick={() => {
                                        if (!termsAccepted) {
                                            setError('Check the box to agree to the Terms and Conditions.');
                                            return;
                                        }
                                        sendRequest();
                                    }}
                                    disabled={submitting || !termsAccepted}
                                >
                                    {submitting ? 'Submitting…' : 'Agree and submit'}
                                </button>
                            </div>
                        </div>
                    </div>
                ) : null}
            </div>
        </div>
    );
};
