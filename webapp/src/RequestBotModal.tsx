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
import type {BotForm, BotHomeChannel, BotHomeTeam, BotRequestPayload, BotWebhookSpec} from './client';
import {useDialogFocusTrap} from './dialogA11y';
import {MemberPicker} from './MemberPicker';
import {
    closeBotRequestModal,
    isBotRequestModalOpen,
} from './store';

/** Server cap is 512 KiB decoded; keep the data URL under that after resize. */
const MAX_BOT_PROFILE_BYTES = 512 * 1024;
const MAX_BOT_PROFILE_EDGE = 512;

/** Reject giant originals before FileReader/decode freezes the tab. Canvas still shrinks typical phone photos. */
const MAX_BOT_PROFILE_FILE_BYTES = 20 * 1024 * 1024;

/** Matches server maxBotJoinTeams / maxBotJoinChannels (extras beyond home). */
const MAX_BOT_JOIN_TEAMS = 20;
const MAX_BOT_JOIN_CHANNELS = 20;

/** Matches server maxBotWebhooksPerTicket. */
const MAX_BOT_WEBHOOKS = 5;

type WebhookDraft = {
    type: 'incoming' | 'outgoing';
    channelId: string;
    displayName: string;
    callbackURL: string;
};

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
const subFieldStyle: React.CSSProperties = {marginTop: 12};

const channelLabel = (ch: BotHomeChannel, teamName?: string) => {
    const kind = ch.type === 'P' ? 'private' : 'public';
    const base = `${ch.display_name || ch.name} (~${ch.name}, ${kind})`;
    return teamName ? `${base} · ${teamName}` : base;
};

type ChipOption = {id: string; label: string; menuLabel?: string};

type ChipMultiSelectProps = {
    id: string;
    label: string;
    options: ChipOption[];
    selectedIds: string[];
    onChange: (ids: string[]) => void;
    disabled?: boolean;
    loading?: boolean;
    placeholder?: string;
    help?: string;
};

const chipWrapStyle: React.CSSProperties = {
    display: 'flex',
    flexWrap: 'wrap',
    gap: 4,
};

const chipStyle: React.CSSProperties = {
    display: 'inline-flex',
    alignItems: 'center',
    gap: 4,
    padding: '2px 8px',
    borderRadius: 12,
    background: 'rgba(28, 88, 217, 0.12)',
    fontSize: 13,
};

// A change this soon after a navigation key came from that key, not a pick.
const SELECT_NAV_KEY_MS = 300;

// questionnaireOutdatedMsg is shown when the form changed after the
// questionnaire was attached: the attached copy no longer matches it.
const questionnaireOutdatedMsg = 'You changed the form after attaching the questionnaire. Download it again, fill it in and attach the new copy.';

// Space is left out: it opens the list, and a click in the open list is a
// real pick.
const isSelectNavKey = (key: string) => (key.length === 1 && key !== ' ') || ['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End', 'PageUp', 'PageDown'].includes(key);

const ChipMultiSelect = ({
    id,
    label,
    options,
    selectedIds,
    onChange,
    disabled,
    loading,
    placeholder,
    help,
}: ChipMultiSelectProps) => {
    const selectRef = useRef<HTMLSelectElement>(null);
    const navKeyAt = useRef(0);
    const byId = new Map(options.map((o) => [o.id, o]));
    const available = options.filter((o) => !selectedIds.includes(o.id));
    return (
        <div style={fieldStyle}>
            <label htmlFor={id}>{label}</label>
            <div
                style={{
                    ...chipWrapStyle,
                    padding: selectedIds.length ? '6px 6px 2px' : 0,
                    marginBottom: selectedIds.length ? 6 : 0,
                }}
            >
                {selectedIds.map((sid) => {
                    const opt = byId.get(sid);
                    const chipLabel = opt?.label || sid;
                    return (
                        <span
                            key={sid}
                            style={chipStyle}
                        >
                            {chipLabel}
                            <button
                                type='button'
                                aria-label={`Remove ${chipLabel}`}
                                style={{
                                    border: 'none',
                                    background: 'transparent',
                                    cursor: disabled ? 'not-allowed' : 'pointer',
                                    padding: 0,
                                    fontSize: 14,
                                    lineHeight: 1,
                                }}
                                disabled={disabled}
                                onClick={() => {
                                    onChange(selectedIds.filter((x) => x !== sid));

                                    // Keep focus in the picker after removing a chip.
                                    window.setTimeout(() => selectRef.current?.focus(), 0);
                                }}
                            >
                                {'×'}
                            </button>
                        </span>
                    );
                })}
            </div>
            <select
                ref={selectRef}
                id={id}
                className='form-control'
                value=''
                disabled={disabled || loading || available.length === 0}
                onKeyDown={(e) => {
                    // Windows browsers change a closed <select> on arrow keys
                    // and type-ahead. Remember when such a key was pressed so
                    // the change it causes is not taken as a pick. Enter (or a
                    // click) in an open list is a real pick.
                    navKeyAt.current = isSelectNavKey(e.key) ? Date.now() : 0;
                }}
                onChange={(e) => {
                    const next = e.target.value;
                    e.target.value = '';
                    const fromNavKey = Date.now() - navKeyAt.current < SELECT_NAV_KEY_MS;
                    navKeyAt.current = 0;
                    if (!next || fromNavKey) {
                        return;
                    }
                    onChange(selectedIds.includes(next) ? selectedIds : [...selectedIds, next]);
                }}
            >
                <option value=''>{loading ? 'Loading…' : (placeholder || 'Add…')}</option>
                {available.map((o) => (
                    <option
                        key={o.id}
                        value={o.id}
                    >{o.menuLabel || o.label}</option>
                ))}
            </select>
            {help ? <small style={{opacity: 0.6}}>{help}</small> : null}
        </div>
    );
};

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
    }, [isOpen]);

    useEffect(() => {
        if (!isOpen || teamIds.length === 0) {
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
    }, [isOpen, teamIds.join(',')]);

    if (!isOpen) {
        return null;
    }

    const membershipChannels = channelIds.
        map((id) => channels.find((c) => c.id === id)).
        filter((c): c is BotHomeChannel => Boolean(c));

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

    const addWebhookRow = (type: 'incoming' | 'outgoing') => {
        if (webhooks.length >= MAX_BOT_WEBHOOKS) {
            return;
        }
        const defaultChannel = membershipChannels.find((c) => type === 'incoming' || c.type === 'O') || membershipChannels[0];
        const suffix = type === 'incoming' ? ' incoming' : ' outgoing';
        setWebhooks((rows) => [...rows, {
            type,
            channelId: defaultChannel?.id || '',
            displayName: username.trim() ? username.trim() + suffix : '',
            callbackURL: '',
        }]);
    };

    const updateWebhookRow = (index: number, patch: Partial<WebhookDraft>) => {
        setWebhooks((rows) => rows.map((row, i) => (i === index ? {...row, ...patch} : row)));
    };

    const removeWebhookRow = (index: number) => {
        setWebhooks((rows) => rows.filter((_, i) => i !== index));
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
        if (webhooks.length > MAX_BOT_WEBHOOKS) {
            return `At most ${MAX_BOT_WEBHOOKS} webhooks can be requested with one bot.`;
        }
        for (let i = 0; i < webhooks.length; i++) {
            const row = webhooks[i];
            const n = i + 1;
            if (!row.channelId) {
                return `Webhook ${n}: pick a channel the bot will join.`;
            }
            if (!channelIds.includes(row.channelId)) {
                return `Webhook ${n}: channel must be one of the bot's teams/channels above.`;
            }
            const ch = channels.find((c) => c.id === row.channelId);
            if (row.type === 'outgoing' && ch && ch.type !== 'O') {
                return `Webhook ${n}: outgoing webhooks can only use public channels.`;
            }
            if (row.type === 'outgoing') {
                if (!row.callbackURL.trim()) {
                    return `Webhook ${n}: a callback URL is required for outgoing webhooks.`;
                }
                if (!row.callbackURL.trim().startsWith('http://') && !row.callbackURL.trim().startsWith('https://')) {
                    return `Webhook ${n}: callback URL must start with http:// or https://.`;
                }
            }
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

                        <div style={sectionStyle}>
                            <div style={{fontWeight: 600, marginBottom: 6}}>{'Webhooks (optional)'}</div>
                            <small style={{display: 'block', opacity: 0.6, marginBottom: 10}}>
                                {`Add up to ${MAX_BOT_WEBHOOKS} incoming and/or outgoing webhooks. Each channel must be one the bot will join (selected above). Outgoing hooks need a public channel and callback URL.`}
                            </small>
                            {webhooks.map((row, index) => {
                                const channelOptions = membershipChannels.filter((c) => row.type === 'incoming' || c.type === 'O');
                                return (
                                    <div
                                        key={`wh-${index}`}
                                        style={{
                                            marginBottom: 12,
                                            padding: 12,
                                            border: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))',
                                            borderRadius: 8,
                                        }}
                                    >
                                        <div style={{display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 8}}>
                                            <strong>{`Webhook ${index + 1}`}</strong>
                                            <button
                                                type='button'
                                                className='btn btn-tertiary btn-sm'
                                                onClick={() => removeWebhookRow(index)}
                                                disabled={submitting}
                                            >{'Remove'}</button>
                                        </div>
                                        <div style={subFieldStyle}>
                                            <label htmlFor={`wh-type-${index}`}>{'Type'}</label>
                                            <select
                                                id={`wh-type-${index}`}
                                                className='form-control'
                                                value={row.type}
                                                disabled={submitting}
                                                onChange={(e) => {
                                                    const type = e.target.value === 'outgoing' ? 'outgoing' : 'incoming';
                                                    const nextChannel = membershipChannels.find((c) => type === 'incoming' || c.type === 'O');
                                                    updateWebhookRow(index, {
                                                        type,
                                                        channelId: nextChannel?.id || '',
                                                        callbackURL: type === 'outgoing' ? row.callbackURL : '',
                                                    });
                                                }}
                                            >
                                                <option value='incoming'>{'Incoming'}</option>
                                                <option value='outgoing'>{'Outgoing'}</option>
                                            </select>
                                        </div>
                                        <div style={subFieldStyle}>
                                            <label htmlFor={`wh-name-${index}`}>{'Display name'}</label>
                                            <input
                                                id={`wh-name-${index}`}
                                                className='form-control'
                                                value={row.displayName}
                                                maxLength={64}
                                                disabled={submitting}
                                                placeholder={username.trim() ? `${username.trim()} ${row.type}` : `my-bot ${row.type}`}
                                                onChange={(e) => updateWebhookRow(index, {displayName: e.target.value})}
                                            />
                                        </div>
                                        <div style={subFieldStyle}>
                                            <label htmlFor={`wh-ch-${index}`}>{row.type === 'outgoing' ? 'Source channel' : 'Target channel'}</label>
                                            <select
                                                id={`wh-ch-${index}`}
                                                className='form-control'
                                                value={row.channelId}
                                                disabled={submitting || channelOptions.length === 0}
                                                onChange={(e) => updateWebhookRow(index, {channelId: e.target.value})}
                                            >
                                                {channelOptions.length === 0 ? (
                                                    <option value=''>{'Pick channels above first'}</option>
                                                ) : channelOptions.map((c) => (
                                                    <option
                                                        key={c.id}
                                                        value={c.id}
                                                    >{channelLabel(c)}</option>
                                                ))}
                                            </select>
                                        </div>
                                        {row.type === 'outgoing' ? (
                                            <div style={subFieldStyle}>
                                                <label htmlFor={`wh-cb-${index}`}>{'Callback URL'}</label>
                                                <input
                                                    id={`wh-cb-${index}`}
                                                    className='form-control'
                                                    value={row.callbackURL}
                                                    disabled={submitting}
                                                    placeholder='https://your-service.example.com/webhook'
                                                    onChange={(e) => updateWebhookRow(index, {callbackURL: e.target.value})}
                                                />
                                            </div>
                                        ) : null}
                                    </div>
                                );
                            })}
                            <div style={{display: 'flex', gap: 8, flexWrap: 'wrap'}}>
                                <button
                                    type='button'
                                    className='btn btn-tertiary btn-sm'
                                    disabled={submitting || webhooks.length >= MAX_BOT_WEBHOOKS}
                                    onClick={() => addWebhookRow('incoming')}
                                >{'Add incoming webhook'}</button>
                                <button
                                    type='button'
                                    className='btn btn-tertiary btn-sm'
                                    disabled={submitting || webhooks.length >= MAX_BOT_WEBHOOKS}
                                    onClick={() => addWebhookRow('outgoing')}
                                >{'Add outgoing webhook'}</button>
                            </div>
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
