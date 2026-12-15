import React, {useEffect, useRef, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {ChipMultiSelect} from './ChipMultiSelect';
import {
    botQuestionnaireURL,
    fetchBotForm,
    fetchBotHomeChannels,
    fetchBotHomeTeams,
    submitBotRequest,
    uploadBotQuestionnaire,
} from './client';
import type {BotForm, BotHomeChannel, BotHomeTeam, BotRequestPayload, BotWebhookSpec} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {ManageBotPanel} from './ManageBotPanel';
import {MemberPicker} from './MemberPicker';
import {
    closeBotRequestModal,
    isBotRequestModalOpen,
} from './store';
import {channelLabel, validateWebhookDrafts, WebhookBuilder} from './WebhookBuilder';
import type {WebhookDraft} from './WebhookBuilder';

/** Server cap is 512 KiB decoded; keep the data URL under that after resize. */
const MAX_BOT_PROFILE_BYTES = 512 * 1024;
const MAX_BOT_PROFILE_EDGE = 512;

/** Reject giant originals before FileReader/decode freezes the tab. Canvas still shrinks typical phone photos. */
const MAX_BOT_PROFILE_FILE_BYTES = 20 * 1024 * 1024;

/** Matches server maxBotJoinTeams / maxBotJoinChannels (extras beyond home). */
const MAX_BOT_JOIN_TEAMS = 20;
const MAX_BOT_JOIN_CHANNELS = 20;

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
    width: 560,
    maxWidth: '94vw',
    maxHeight: '85vh',
    display: 'flex',
    flexDirection: 'column',
};
const statementStyle: React.CSSProperties = {
    flex: '1 1 auto',
    minHeight: 160,
    maxHeight: 'min(55vh, 480px)',
    overflowY: 'auto',
    padding: 12,
    marginBottom: 16,
    border: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
    borderRadius: 8,
    background: 'rgba(var(--center-channel-color-rgb, 63, 67, 80), 0.04)',
    display: 'flex',
    flexDirection: 'column',
    gap: 10,
};
const termsSectionCardStyle = (accepted: boolean): React.CSSProperties => ({
    border: accepted ?
        '1px solid rgba(var(--button-bg-rgb, 28, 88, 217), 0.45)' :
        '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
    borderRadius: 8,
    background: 'var(--center-channel-bg, #fff)',
    padding: '14px 14px 12px',
    boxShadow: '0 1px 2px rgba(0, 0, 0, 0.06)',
});
const termsSectionAgreeStyle = (accepted: boolean): React.CSSProperties => ({
    display: 'flex',
    alignItems: 'flex-start',
    gap: 10,
    marginTop: 12,
    padding: '10px 12px',
    borderRadius: 6,
    fontWeight: 'normal',
    cursor: 'pointer',
    background: accepted ?
        'rgba(var(--button-bg-rgb, 28, 88, 217), 0.12)' :
        'rgba(var(--center-channel-color-rgb, 63, 67, 80), 0.06)',
});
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
// questionnaireOutdatedMsg is shown when the form changed after the
// questionnaire was attached: the attached copy no longer matches it.
const questionnaireOutdatedMsg = 'You changed the form after attaching the questionnaire. Download it again, fill it in and attach the new copy.';

/** Read a PNG/JPEG file, downscale if needed, and return a data URL under the size cap. */
export const readBotProfileImage = (file: File): Promise<string> => {
    return new Promise((resolve, reject) => {
        if (!file.type.match(/^image\/(png|jpe?g)$/i)) {
            reject(new Error('Profile image must be a PNG or JPEG file.'));
            return;
        }
        if (file.size > MAX_BOT_PROFILE_FILE_BYTES) {
            reject(new Error(`Profile image file is too large (max ${MAX_BOT_PROFILE_FILE_BYTES / (1024 * 1024)} MB before resize).`));
            return;
        }
        const reader = new FileReader();
        reader.onerror = () => reject(new Error('Could not read that image file.'));
        reader.onload = () => {
            const dataURL = typeof reader.result === 'string' ? reader.result : '';
            if (!dataURL) {
                reject(new Error('Could not read that image file.'));
                return;
            }
            const img = new Image();
            img.onerror = () => reject(new Error('Profile image could not be decoded. Try another PNG or JPEG.'));
            img.onload = () => {
                const scale = Math.min(1, MAX_BOT_PROFILE_EDGE / Math.max(img.width, img.height, 1));
                const width = Math.max(1, Math.round(img.width * scale));
                const height = Math.max(1, Math.round(img.height * scale));
                const canvas = document.createElement('canvas');
                canvas.width = width;
                canvas.height = height;
                const ctx = canvas.getContext('2d');
                if (!ctx) {
                    reject(new Error('Could not prepare the profile image.'));
                    return;
                }
                const preferJPEG = file.type.toLowerCase().includes('jpeg') || file.type.toLowerCase().includes('jpg');
                const paint = (asJPEG: boolean) => {
                    if (asJPEG) {
                        // JPEG has no alpha — fill white so transparent PNG areas are not black.
                        ctx.fillStyle = '#ffffff';
                        ctx.fillRect(0, 0, width, height);
                    } else {
                        ctx.clearRect(0, 0, width, height);
                    }
                    ctx.drawImage(img, 0, 0, width, height);
                };
                paint(preferJPEG);
                let out = canvas.toDataURL(preferJPEG ? 'image/jpeg' : 'image/png', 0.9);

                // If still oversized, force JPEG at lower quality.
                const approxBytes = (s: string) => Math.floor((s.length - (s.indexOf(',') + 1)) * 0.75);
                if (approxBytes(out) > MAX_BOT_PROFILE_BYTES) {
                    paint(true);
                    for (const q of [0.8, 0.65, 0.5, 0.35]) {
                        out = canvas.toDataURL('image/jpeg', q);
                        if (approxBytes(out) <= MAX_BOT_PROFILE_BYTES) {
                            break;
                        }
                    }
                }
                if (approxBytes(out) > MAX_BOT_PROFILE_BYTES) {
                    reject(new Error(`Profile image must be at most ${MAX_BOT_PROFILE_BYTES / 1024} KB after resize.`));
                    return;
                }
                resolve(out);
            };
            img.src = dataURL;
        };
        reader.readAsDataURL(file);
    });
};

const botFormLoading = 'loading';

const channelPickerPlaceholder = (hasTeams: boolean, loading: boolean): string => {
    if (!hasTeams) {
        return 'Add a team first…';
    }
    if (loading) {
        return 'Loading channels…';
    }
    return 'Add a channel…';
};

const submitButtonLabel = (submitting: boolean, profileBusy: boolean, loadingChannels: boolean): string => {
    if (submitting) {
        return 'Submitting…';
    }
    if (profileBusy) {
        return 'Preparing image…';
    }
    if (loadingChannels) {
        return 'Loading channels…';
    }
    return 'Submit request';
};

export const RequestBotModal = () => {
    const dispatch = useDispatch();
    const isOpen = useSelector(isBotRequestModalOpen);

    // Mode toggle: request a new bot (default), or update a bot the caller owns.
    const [mode, setMode] = useState<'create' | 'manage'>('create');

    const [username, setUsername] = useState('');
    const [displayName, setDisplayName] = useState('');
    const [purpose, setPurpose] = useState('');
    const [backupOwner, setBackupOwner] = useState('');

    const [teams, setTeams] = useState<BotHomeTeam[]>([]);
    const [channels, setChannels] = useState<BotHomeChannel[]>([]);
    const [teamIds, setTeamIds] = useState<string[]>([]);
    const [channelIds, setChannelIds] = useState<string[]>([]);
    const [profileImage, setProfileImage] = useState('');
    const [profilePreview, setProfilePreview] = useState('');
    const [profileBusy, setProfileBusy] = useState(false);
    const profileInputRef = useRef<HTMLInputElement>(null);
    const profileSessionRef = useRef(0);
    const [loadingTeams, setLoadingTeams] = useState(false);
    const [loadingChannels, setLoadingChannels] = useState(false);
    const [homeLoadError, setHomeLoadError] = useState('');

    const [requestToken, setRequestToken] = useState(true);
    const [webhooks, setWebhooks] = useState<WebhookDraft[]>([]);

    const [botForm, setBotForm] = useState<BotForm | null | typeof botFormLoading>(botFormLoading);
    const [termsOpen, setTermsOpen] = useState(false);
    const [acceptedSectionIds, setAcceptedSectionIds] = useState<string[]>([]);

    // The bot questionnaire: the form values it was downloaded with, and
    // the staged upload the request will carry.
    const [questionnaireFor, setQuestionnaireFor] = useState('');
    const [questionnaireId, setQuestionnaireId] = useState('');

    // The form values the attached copy was filled in for: the last
    // download's, or the form as it was when attached.
    const [questionnaireAttachedFor, setQuestionnaireAttachedFor] = useState('');
    const [questionnaireSummary, setQuestionnaireSummary] = useState('');
    const [questionnaireError, setQuestionnaireError] = useState('');
    const [questionnaireUploading, setQuestionnaireUploading] = useState(false);
    const [questionnaireInputKey, setQuestionnaireInputKey] = useState(0);
    const questionnaireUpload = useRef(0);

    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const reset = () => {
        profileSessionRef.current += 1;
        setUsername('');
        setDisplayName('');
        setPurpose('');
        setBackupOwner('');
        setTeams([]);
        setChannels([]);
        setTeamIds([]);
        setChannelIds([]);
        setProfileImage('');
        setProfilePreview('');
        setProfileBusy(false);
        if (profileInputRef.current) {
            profileInputRef.current.value = '';
        }
        setHomeLoadError('');
        setRequestToken(true);
        setWebhooks([]);
        setTermsOpen(false);
        setAcceptedSectionIds([]);
        setQuestionnaireFor('');
        setQuestionnaireId('');
        setQuestionnaireAttachedFor('');
        setQuestionnaireSummary('');
        setQuestionnaireError('');
        setQuestionnaireUploading(false);
        setQuestionnaireInputKey((k) => k + 1);
        questionnaireUpload.current++;
        setError('');
        setSuccess('');
        setSubmitting(false);
        setMode('create');
    };

    const attachQuestionnaire = async (file: File | undefined) => {
        // A reset (closing the form) or a newer file makes this upload's
        // answer stale: it must not land in the next form.
        const upload = ++questionnaireUpload.current;
        const attachedFor = questionnaireFor || questionnaireKey;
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
        setQuestionnaireAttachedFor(attachedFor);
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
        setAcceptedSectionIds([]);
    };
    const termsTrap = useDialogFocusTrap(() => {
        if (!submitting) {
            cancelTerms();
        }
    }, termsVisible);

    useEffect(() => {
        if (!isOpen || mode !== 'create') {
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
    }, [isOpen, mode]);

    useEffect(() => {
        if (!isOpen || mode !== 'create') {
            return undefined;
        }
        let cancelled = false;
        setLoadingTeams(true);
        setHomeLoadError('');
        setTeamIds([]);
        setChannelIds([]);
        fetchBotHomeTeams().
            then((list) => {
                if (cancelled) {
                    return;
                }
                setTeams(list);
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
    }, [isOpen, mode]);

    useEffect(() => {
        if (!isOpen || mode !== 'create' || teamIds.length === 0) {
            setChannels([]);
            setChannelIds([]);

            // Clearing the last team cancels an in-flight fetch, so its finally
            // never runs — drop the loading flag here or submit stays blocked.
            setLoadingChannels(false);
            return undefined;
        }
        let cancelled = false;
        setLoadingChannels(true);
        Promise.allSettled(teamIds.map((id) => fetchBotHomeChannels(id))).
            then((results) => {
                if (cancelled) {
                    return;
                }
                const merged: BotHomeChannel[] = [];
                const seen = new Set<string>();
                let anyFailed = false;
                results.forEach((result, i) => {
                    if (result.status !== 'fulfilled') {
                        anyFailed = true;
                        return;
                    }
                    const teamId = teamIds[i];
                    result.value.forEach((ch) => {
                        if (seen.has(ch.id)) {
                            return;
                        }
                        seen.add(ch.id);
                        merged.push({...ch, team_id: ch.team_id || teamId});
                    });
                });
                setChannels(merged);
                setChannelIds((prev) => prev.filter((id) => seen.has(id)));
                if (anyFailed && merged.length === 0) {
                    setHomeLoadError('Could not load channels for those teams.');
                } else if (anyFailed) {
                    setHomeLoadError('Some teams could not load channels; selections for the others were kept.');
                } else {
                    setHomeLoadError('');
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
    }, [isOpen, mode, teamIds.join(',')]);

    if (!isOpen) {
        return null;
    }

    const membershipChannels = channelIds.
        map((id) => channels.find((c) => c.id === id)).
        filter((c): c is BotHomeChannel => Boolean(c));

    const primaryChannel = channels.find((c) => c.id === channelIds[0]);
    const primaryChannelLabel = primaryChannel ? channelLabel(primaryChannel) : (channelIds[0] || 'Pick a channel above');

    // The home channel is the first channel chip; the home team is its team.
    const homeChannelId = channelIds[0] || '';
    const homeTeamId = primaryChannel?.team_id || teamIds[0] || '';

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
        incoming: webhooks.some((w) => w.type === 'incoming'),
        outgoing: webhooks.some((w) => w.type === 'outgoing'),
    };
    const questionnaireKey = JSON.stringify(questionnaireValues);
    const questionnaireOutdated = Boolean(questionnaireId) && questionnaireAttachedFor !== questionnaireKey;
    const questionnaireReady = Boolean(username.trim() && purpose.trim() && homeTeamId && homeChannelId && backupOwner.trim());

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
        if (!teamIds.length) {
            return 'Pick at least one team.';
        }
        if (teamIds.length > MAX_BOT_JOIN_TEAMS + 1) {
            return `Pick at most ${MAX_BOT_JOIN_TEAMS + 1} teams (home plus ${MAX_BOT_JOIN_TEAMS} more).`;
        }
        if (!channelIds.length) {
            return 'Pick at least one channel.';
        }
        if (channelIds.length > MAX_BOT_JOIN_CHANNELS + 1) {
            return `Pick at most ${MAX_BOT_JOIN_CHANNELS + 1} channels (home plus ${MAX_BOT_JOIN_CHANNELS} more).`;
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
            if (questionnaireOutdated) {
                return questionnaireOutdatedMsg;
            }
        }
        const webhookError = validateWebhookDrafts(webhooks, membershipChannels);
        if (webhookError) {
            return webhookError;
        }
        return null;
    };

    const sendRequest = async () => {
        if (botForm === botFormLoading || botForm === null || profileBusy || loadingChannels) {
            return;
        }
        setSubmitting(true);
        setError('');
        try {
            const extraTeamIds = teamIds.filter((id) => id && id !== homeTeamId);
            const extraChannelIds = channelIds.slice(1);
            const webhookPayload: BotWebhookSpec[] = webhooks.map((row) => ({
                type: row.type,
                channel_id: row.channelId,
                display_name: row.displayName.trim() || undefined,
                callback_url: row.type === 'outgoing' ? row.callbackURL.trim() : undefined,
            }));
            const result = await submitBotRequest({
                username: username.trim(),
                display_name: displayName.trim(),
                request_token: requestToken,
                webhooks: webhookPayload.length ? webhookPayload : undefined,
                purpose: purpose.trim(),
                backup_owner: backupOwner.trim(),
                home_team_id: homeTeamId,
                home_channel_id: homeChannelId,
                join_team_ids: extraTeamIds.length ? extraTeamIds : undefined,
                join_channel_ids: extraChannelIds.length ? extraChannelIds : undefined,
                profile_image: profileImage || undefined,
                ...(botForm.compliance.enabled ? {
                    compliance_accepted: true,
                    compliance_text_hash: botForm.compliance.sha256,
                    compliance_section_hashes: Object.fromEntries(
                        (botForm.compliance.sections || []).map((s) => [s.id, s.sha256]),
                    ),
                } : {}),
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
            setAcceptedSectionIds([]);
        }
    };

    const beginSubmit = () => {
        if (profileBusy) {
            setError('Wait for the profile image to finish preparing.');
            return;
        }
        if (loadingChannels) {
            setError('Wait for the channels to finish loading.');
            return;
        }
        const validationError = validateForm();
        if (validationError) {
            setError(validationError);
            return;
        }
        setError('');
        if (botForm !== botFormLoading && botForm?.compliance.enabled) {
            setAcceptedSectionIds([]);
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
                >{mode === 'manage' ? 'Update a bot you own' : 'Request a Bot Account'}</h3>
                {mode === 'create' ? (
                    <p style={{opacity: 0.72}}>
                        {'Bot account requests need a security approval and a system approval from two different people. The bot is always a regular Mattermost user (never Team Admin or System Admin). On approval it is joined to the home team and channel you pick.'}
                    </p>
                ) : null}

                <div style={{display: 'flex', gap: 16, flexWrap: 'wrap', marginBottom: 16}}>
                    <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
                        <input
                            type='radio'
                            name='bot-request-mode'
                            checked={mode === 'create'}
                            disabled={submitting}
                            onChange={() => setMode('create')}
                        />
                        {'Request a new bot'}
                    </label>
                    <label style={{display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600, cursor: 'pointer'}}>
                        <input
                            type='radio'
                            name='bot-request-mode'
                            checked={mode === 'manage'}
                            disabled={submitting}
                            onChange={() => setMode('manage')}
                        />
                        {'Update a bot I own'}
                    </label>
                </div>

                {mode === 'manage' && (
                    <ManageBotPanel onClose={close}/>
                )}
                {mode === 'create' && success && (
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
                )}
                {mode === 'create' && !success && (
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
                            <label htmlFor='bot-profile-image'>{'Profile image (optional)'}</label>
                            <div style={{display: 'flex', alignItems: 'center', gap: 12}}>
                                <button
                                    type='button'
                                    data-testid='bot-profile-image-pick'
                                    aria-label={profilePreview ? 'Change profile image' : 'Choose a profile image'}
                                    title={profilePreview ? 'Change image' : 'Choose an image'}
                                    disabled={submitting || profileBusy}
                                    onClick={() => profileInputRef.current?.click()}
                                    style={{
                                        width: 64,
                                        height: 64,
                                        flex: '0 0 64px',
                                        padding: 0,
                                        borderRadius: '50%',
                                        overflow: 'hidden',
                                        cursor: submitting || profileBusy ? 'default' : 'pointer',
                                        background: 'var(--center-channel-color-08, rgba(61,60,64,0.08))',
                                        border: profilePreview ? '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))' : '1px dashed var(--center-channel-color-32, rgba(61,60,64,0.32))',
                                        display: 'flex',
                                        alignItems: 'center',
                                        justifyContent: 'center',
                                        fontSize: 24,
                                        color: 'var(--center-channel-color-56, rgba(61,60,64,0.56))',
                                    }}
                                >
                                    {profilePreview ? (
                                        <img
                                            src={profilePreview}
                                            alt='Bot profile preview'
                                            width={64}
                                            height={64}
                                            style={{objectFit: 'cover'}}
                                        />
                                    ) : '+'}
                                </button>
                                <div style={{flex: 1}}>
                                    <input
                                        ref={profileInputRef}
                                        id='bot-profile-image'
                                        type='file'
                                        accept='image/png,image/jpeg'
                                        style={{display: 'none'}}
                                        disabled={submitting || profileBusy}
                                        onChange={async (e) => {
                                            const file = e.target.files?.[0];
                                            if (!file) {
                                                return;
                                            }
                                            const session = ++profileSessionRef.current;
                                            setProfileBusy(true);
                                            setError('');
                                            try {
                                                const dataURL = await readBotProfileImage(file);
                                                if (session !== profileSessionRef.current) {
                                                    return;
                                                }
                                                setProfileImage(dataURL);
                                                setProfilePreview(dataURL);
                                            } catch (err) {
                                                if (session !== profileSessionRef.current) {
                                                    return;
                                                }
                                                setProfileImage('');
                                                setProfilePreview('');
                                                if (profileInputRef.current) {
                                                    profileInputRef.current.value = '';
                                                }
                                                setError(err instanceof Error ? err.message : 'Could not use that image.');
                                            } finally {
                                                if (session === profileSessionRef.current) {
                                                    setProfileBusy(false);
                                                }
                                            }
                                        }}
                                    />
                                    <button
                                        type='button'
                                        className='btn btn-link'
                                        style={{paddingLeft: 0}}
                                        disabled={submitting || profileBusy}
                                        onClick={() => profileInputRef.current?.click()}
                                    >{profilePreview ? 'Change image' : 'Upload image'}</button>
                                    {profilePreview ? (
                                        <button
                                            type='button'
                                            className='btn btn-link'
                                            style={{marginLeft: 8}}
                                            disabled={submitting || profileBusy}
                                            onClick={() => {
                                                setProfileImage('');
                                                setProfilePreview('');
                                                if (profileInputRef.current) {
                                                    profileInputRef.current.value = '';
                                                }
                                            }}
                                        >{'Remove image'}</button>
                                    ) : null}
                                    <div>
                                        <small style={{opacity: 0.6}}>{profileBusy ? 'Preparing image…' : 'PNG or JPEG, resized to fit under 512 KB. Shown on the approval card and applied when the bot is created.'}</small>
                                    </div>
                                </div>
                            </div>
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

                        <ChipMultiSelect
                            id='bot-teams'
                            label='Teams'
                            options={teams.map((t) => ({
                                id: t.id,
                                label: t.display_name || t.name,
                            }))}
                            selectedIds={teamIds}
                            onChange={(ids) => setTeamIds(ids.slice(0, MAX_BOT_JOIN_TEAMS + 1))}
                            disabled={submitting}
                            loading={loadingTeams}
                            placeholder={loadingTeams ? 'Loading teams…' : 'Add a team…'}
                            help='Required. Pick teams you belong to — nothing is pre-selected. The bot joins each on approval.'
                        />
                        <ChipMultiSelect
                            id='bot-channels'
                            label='Channels'
                            options={channels.map((c) => {
                                const teamName = teams.find((t) => t.id === c.team_id)?.display_name ||
                                    teams.find((t) => t.id === c.team_id)?.name;
                                const showTeam = teamIds.length > 1 || Boolean(teamName);
                                const base = showTeam ? `~${c.name} · ${teamName || 'team'}` : `~${c.name}`;
                                return {
                                    id: c.id,
                                    label: channelIds[0] === c.id ? `${base} (home / webhooks)` : base,
                                    menuLabel: channelLabel(c, showTeam ? teamName : undefined),
                                };
                            })}
                            selectedIds={channelIds}
                            onChange={(ids) => setChannelIds(ids.slice(0, MAX_BOT_JOIN_CHANNELS + 1))}
                            disabled={submitting || !teamIds.length}
                            loading={loadingChannels}
                            placeholder={channelPickerPlaceholder(teamIds.length > 0, loadingChannels)}
                            help='Required. Pick channels on the teams above. The first chip is the home channel and optional webhook target; the bot joins all listed channels on approval.'
                        />
                        {homeLoadError ? <div
                            className='alert alert-danger'
                            style={{marginBottom: 16}}
                                         >{homeLoadError}</div> : null}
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
                            <small style={{opacity: 0.6}}>{'Someone on the home team (the first channel’s team), other than you, who can look after the bot when you can’t.'}</small>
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

                        <WebhookBuilder
                            webhooks={webhooks}
                            onChange={setWebhooks}
                            channelOptions={membershipChannels}
                            disabled={submitting}
                            usernameForPlaceholder={username}
                            wrapperStyle={sectionStyle}
                        />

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
                                        <small style={{opacity: 0.6}}>{'Fill in the bot username, purpose, a team and channel, and the backup owner to download the questionnaire.'}</small>
                                    )}
                                    {questionnaireOutdated ? (
                                        <div
                                            className='alert alert-warning'
                                            style={{marginTop: 8}}
                                        >{questionnaireOutdatedMsg}</div>
                                    ) : null}
                                    {!questionnaireOutdated && questionnaireFor && questionnaireFor !== questionnaireKey ? (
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
                                disabled={submitting || profileBusy || loadingChannels}
                            >
                                {submitButtonLabel(submitting, profileBusy, loadingChannels)}
                            </button>
                        </div>
                    </div>
                )}

                {termsVisible && botForm ? (() => {
                    const sections = botForm.compliance.sections && botForm.compliance.sections.length > 0 ?
                        botForm.compliance.sections :
                        [{
                            id: 'statement',
                            title: 'Terms and Conditions',
                            text: botForm.compliance.text || '',
                            required: true,
                            sha256: botForm.compliance.sha256 || '',
                        }];
                    const allAccepted = sections.every((s) => acceptedSectionIds.includes(s.id));
                    const toggleSection = (id: string, on: boolean) => {
                        setAcceptedSectionIds((prev) => {
                            if (on) {
                                return prev.includes(id) ? prev : [...prev, id];
                            }
                            return prev.filter((x) => x !== id);
                        });
                    };
                    return (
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
                                    style={{marginTop: 0, marginBottom: 4}}
                                >{'Terms and Conditions'}</h3>
                                <p style={{opacity: 0.72, marginTop: 0, marginBottom: 4, fontSize: 13}}>
                                    {'Scroll through each section and check every box before submitting.'}
                                </p>
                                <p style={{opacity: 0.55, marginTop: 0, marginBottom: 12, fontSize: 12}}>
                                    {`${acceptedSectionIds.filter((id) => sections.some((s) => s.id === id)).length} of ${sections.length} sections accepted`}
                                </p>
                                <div
                                    style={statementStyle}
                                    data-testid='bot-compliance-text'
                                >
                                    {sections.map((section, idx) => {
                                        const sectionAccepted = acceptedSectionIds.includes(section.id);
                                        const checkboxId = `bot-terms-accept-${section.id}`;
                                        return (
                                            <div
                                                key={section.id}
                                                style={termsSectionCardStyle(sectionAccepted)}
                                            >
                                                <div style={{display: 'flex', alignItems: 'center', gap: 10, marginBottom: 8}}>
                                                    <span
                                                        aria-hidden={true}
                                                        style={{
                                                            flex: '0 0 auto',
                                                            width: 24,
                                                            height: 24,
                                                            borderRadius: '50%',
                                                            display: 'inline-flex',
                                                            alignItems: 'center',
                                                            justifyContent: 'center',
                                                            fontSize: 12,
                                                            fontWeight: 600,
                                                            color: sectionAccepted ?
                                                                'var(--button-color, #fff)' :
                                                                'var(--center-channel-color, #3d3c40)',
                                                            background: sectionAccepted ?
                                                                'var(--button-bg, #1c58d9)' :
                                                                'rgba(var(--center-channel-color-rgb, 63, 67, 80), 0.12)',
                                                        }}
                                                    >{idx + 1}</span>
                                                    <h4
                                                        style={{
                                                        margin: 0,
                                                        fontSize: 15,
                                                        fontWeight: 600,
                                                        lineHeight: 1.3,
                                                        color: 'var(--center-channel-color, #3d3c40)',
                                                    }}
                                                    >{section.title}</h4>
                                                </div>
                                                <div
                                                    style={{
                                                    whiteSpace: 'pre-wrap',
                                                    fontSize: 13.5,
                                                    lineHeight: 1.55,
                                                    opacity: 0.82,
                                                    paddingLeft: 34,
                                                }}
                                                >{section.text}</div>
                                                <label
                                                    htmlFor={checkboxId}
                                                    style={termsSectionAgreeStyle(sectionAccepted)}
                                                >
                                                    <input
                                                        id={checkboxId}
                                                        type='checkbox'
                                                        checked={sectionAccepted}
                                                        onChange={(e) => toggleSection(section.id, e.target.checked)}
                                                        disabled={submitting}
                                                        style={{marginTop: 2, flex: '0 0 auto'}}
                                                        data-testid={idx === 0 ? 'bot-terms-checkbox' : `bot-terms-checkbox-${section.id}`}
                                                    />
                                                    <span style={{fontSize: 13, lineHeight: 1.4}}>
                                                        {`I have read and agree to “${section.title}”.`}
                                                    </span>
                                                </label>
                                            </div>
                                        );
                                    })}
                                </div>
                                <div style={{display: 'flex', justifyContent: 'flex-end', gap: 8}}>
                                    <button
                                        className='btn btn-tertiary'
                                        onClick={cancelTerms}
                                        disabled={submitting}
                                    >{'Cancel'}</button>
                                    <button
                                        className='btn btn-primary'
                                        onClick={() => {
                                            if (!allAccepted) {
                                                setError('Check every Terms section before submitting.');
                                                return;
                                            }
                                            if (profileBusy) {
                                                setError('Wait for the profile image to finish preparing.');
                                                return;
                                            }
                                            if (loadingChannels) {
                                                setError('Wait for the channels to finish loading.');
                                                return;
                                            }
                                            sendRequest();
                                        }}
                                        disabled={submitting || profileBusy || loadingChannels || !allAccepted}
                                    >
                                        {submitting ? 'Submitting…' : 'Agree and submit'}
                                    </button>
                                </div>
                            </div>
                        </div>
                    );
                })() : null}
            </div>
        </div>
    );
};
