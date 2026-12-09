import React, {useEffect, useRef, useState} from 'react';
import {useDispatch, useSelector} from 'react-redux';

import {
    fetchBotForm,
    fetchBotHomeChannels,
    fetchBotHomeTeams,
    submitBotRequest,
} from './client';
import type {BotForm, BotHomeChannel, BotHomeTeam, BotRequestPayload} from './client';
import {useDialogFocusTrap} from './dialogA11y';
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
const nestedDialogStyle: React.CSSProperties = {
    ...dialogStyle,
    width: 520,
    maxHeight: '80vh',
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
const checkRowStyle: React.CSSProperties = {display: 'block', marginBottom: 6, fontWeight: 'normal' as const};

type HostingEnv = BotRequestPayload['hosting_env'];

const HOSTING_OPTIONS: Array<{value: HostingEnv; label: string}> = [
    {value: 'ci_cd', label: 'CI/CD pipeline'},
    {value: 'on_prem_server', label: 'On-prem server / VM'},
    {value: 'cloud_or_k8s', label: 'Cloud VM / Kubernetes'},
    {value: 'workstation', label: 'Developer workstation'},
    {value: 'external_saas', label: 'External SaaS / vendor'},
    {value: 'other', label: 'Other'},
];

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
    const commitRef = useRef(false);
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
                onPointerDown={() => {
                    commitRef.current = true;
                }}
                onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                        commitRef.current = true;
                    }
                }}
                onChange={(e) => {
                    const next = e.target.value;
                    e.target.value = '';

                    // Windows Chrome/Edge/Firefox fire change on arrow keys while
                    // the closed <select> has focus; only commit pointer/Enter picks.
                    if (!next || !commitRef.current) {
                        commitRef.current = false;
                        return;
                    }
                    commitRef.current = false;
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

// isSecureHTTPSURL mirrors the server's https-only checks. Requiring the
// https:// prefix already rules out javascript:, data: and file: links.
export const isSecureHTTPSURL = (raw: string): boolean => {
    const trimmed = raw.trim();
    if (!trimmed.toLowerCase().startsWith('https://')) {
        return false;
    }
    try {
        const u = new URL(trimmed);
        return u.protocol === 'https:' && Boolean(u.host);
    } catch {
        return false;
    }
};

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
    const [architectureURL, setArchitectureURL] = useState('');
    const [integrationURL, setIntegrationURL] = useState('');
    const [hostingEnv, setHostingEnv] = useState<HostingEnv>('ci_cd');
    const [hostingOtherDetail, setHostingOtherDetail] = useState('');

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

    const [requestIncomingWebhook, setRequestIncomingWebhook] = useState(false);
    const [incomingWebhookName, setIncomingWebhookName] = useState('');

    const [requestOutgoingWebhook, setRequestOutgoingWebhook] = useState(false);
    const [outgoingWebhookName, setOutgoingWebhookName] = useState('');
    const [outgoingCallbackURL, setOutgoingCallbackURL] = useState('');

    const [botForm, setBotForm] = useState<BotForm | null | typeof botFormLoading>(botFormLoading);
    const [termsOpen, setTermsOpen] = useState(false);
    const [termsAccepted, setTermsAccepted] = useState(false);
    const [termsStep, setTermsStep] = useState(0);
    const [acceptedSectionIds, setAcceptedSectionIds] = useState<string[]>([]);
    const [archConfirmOpen, setArchConfirmOpen] = useState(false);

    const [submitting, setSubmitting] = useState(false);
    const [error, setError] = useState('');
    const [success, setSuccess] = useState('');

    const reset = () => {
        profileSessionRef.current += 1;
        setUsername('');
        setDisplayName('');
        setPurpose('');
        setArchitectureURL('');
        setIntegrationURL('');
        setHostingEnv('ci_cd');
        setHostingOtherDetail('');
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
        setRequestIncomingWebhook(false);
        setIncomingWebhookName('');
        setRequestOutgoingWebhook(false);
        setOutgoingWebhookName('');
        setOutgoingCallbackURL('');
        setTermsOpen(false);
        setTermsAccepted(false);
        setTermsStep(0);
        setAcceptedSectionIds([]);
        setArchConfirmOpen(false);
        setError('');
        setSuccess('');
        setSubmitting(false);
    };

    const close = () => {
        reset();
        dispatch(closeBotRequestModal());
    };

    const {dialogRef, onKeyDown: onDialogKeyDown} = useDialogFocusTrap(close, isOpen);

    // The architecture confirm and the Terms each trap focus while open.
    // They render inside the main dialog, so its trap leaves focus with them
    // and Escape closes only the top one.
    const termsVisible = termsOpen && botForm !== botFormLoading && Boolean(botForm?.compliance.enabled);
    const cancelTerms = () => {
        setTermsOpen(false);
        setTermsAccepted(false);
        setTermsStep(0);
        setAcceptedSectionIds([]);
    };
    const archTrap = useDialogFocusTrap(() => {
        if (!submitting) {
            setArchConfirmOpen(false);
        }
    }, archConfirmOpen);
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

    const primaryChannel = channels.find((c) => c.id === channelIds[0]);
    const primaryChannelLabel = primaryChannel ? channelLabel(primaryChannel) : (channelIds[0] || 'Pick a channel above');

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
        if (architectureURL.trim() && !isSecureHTTPSURL(architectureURL)) {
            return 'Architecture link must be an https address (not http, javascript, or data URLs).';
        }
        if (!integrationURL.trim()) {
            return 'An integration endpoint is required (https URL).';
        }
        if (!isSecureHTTPSURL(integrationURL)) {
            return 'Integration endpoint must be an https address (not http, javascript, or data URLs).';
        }
        if (hostingEnv === 'other' && !hostingOtherDetail.trim()) {
            return 'Specify where the script or service runs when Hosting is Other.';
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
        if (botForm === botFormLoading || botForm === null || profileBusy || loadingChannels) {
            return;
        }
        setSubmitting(true);
        setError('');
        try {
            const homeChannelId = channelIds[0] || '';
            const homeTeamId = channels.find((c) => c.id === homeChannelId)?.team_id || teamIds[0] || '';
            const extraTeamIds = teamIds.filter((id) => id && id !== homeTeamId);
            const extraChannelIds = channelIds.slice(1);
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
                architecture_url: architectureURL.trim() || undefined,
                home_team_id: homeTeamId,
                home_channel_id: homeChannelId,
                join_team_ids: extraTeamIds.length ? extraTeamIds : undefined,
                join_channel_ids: extraChannelIds.length ? extraChannelIds : undefined,
                profile_image: profileImage || undefined,
                integration_endpoint: integrationURL.trim(),
                hosting_env: hostingEnv,
                hosting_other_detail: hostingEnv === 'other' ? hostingOtherDetail.trim() : undefined,
                ...(botForm.compliance.enabled ? {
                    compliance_accepted: true,
                    compliance_text_hash: botForm.compliance.sha256,
                    compliance_section_hashes: Object.fromEntries(
                        (botForm.compliance.sections || []).map((s) => [s.id, s.sha256]),
                    ),
                } : {}),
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
            setTermsStep(0);
            setAcceptedSectionIds([]);
            setArchConfirmOpen(false);
        }
    };

    const continueAfterArch = () => {
        setArchConfirmOpen(false);
        if (botForm !== botFormLoading && botForm?.compliance.enabled) {
            setTermsAccepted(false);
            setTermsStep(0);
            setAcceptedSectionIds([]);
            setTermsOpen(true);
            return;
        }
        sendRequest();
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
        if (!architectureURL.trim()) {
            setArchConfirmOpen(true);
            return;
        }
        continueAfterArch();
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
                                {profilePreview ? (
                                    <img
                                        src={profilePreview}
                                        alt='Bot profile preview'
                                        width={64}
                                        height={64}
                                        style={{borderRadius: '50%', objectFit: 'cover', border: '1px solid var(--center-channel-color-16, rgba(61,60,64,0.16))'}}
                                    />
                                ) : (
                                    <div
                                        aria-hidden={true}
                                        style={{
                                            width: 64,
                                            height: 64,
                                            borderRadius: '50%',
                                            background: 'var(--center-channel-color-08, rgba(61,60,64,0.08))',
                                            border: '1px dashed var(--center-channel-color-24, rgba(61,60,64,0.24))',
                                        }}
                                    />
                                )}
                                <div style={{flex: 1}}>
                                    <input
                                        ref={profileInputRef}
                                        id='bot-profile-image'
                                        type='file'
                                        accept='image/png,image/jpeg'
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
                                    {profilePreview ? (
                                        <button
                                            type='button'
                                            className='btn btn-link'
                                            style={{paddingLeft: 0, marginTop: 4}}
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

                        <div style={sectionStyle}>
                            <div style={{fontWeight: 600, marginBottom: 8}}>{'Security declaration'}</div>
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
                                <label>{'Mattermost role'}</label>
                                <div style={readOnlyFieldStyle}>{'Regular user (member); never Team Admin or System Admin'}</div>
                            </div>
                            <div style={fieldStyle}>
                                <label>{'Transit security'}</label>
                                <div style={readOnlyFieldStyle}>{'The integration endpoint must be an https address (checked on submit)'}</div>
                            </div>
                            <div style={fieldStyle}>
                                <label>{'Activity logs'}</label>
                                <div style={readOnlyFieldStyle}>{'Request Hub audit history; forensic pull by bot user ID after approval'}</div>
                            </div>
                            <div style={fieldStyle}>
                                <label htmlFor='bot-arch'>{'Architecture link (optional)'}</label>
                                <input
                                    id='bot-arch'
                                    className='form-control'
                                    value={architectureURL}
                                    placeholder='https://…'
                                    onChange={(e) => setArchitectureURL(e.target.value)}
                                />
                                <small style={{opacity: 0.6}}>{'https link to an architecture or design review. Prefer including one when you have it.'}</small>
                            </div>
                            <div style={fieldStyle}>
                                <label htmlFor='bot-endpoint'>{'Integration endpoint'}</label>
                                <input
                                    id='bot-endpoint'
                                    className='form-control'
                                    value={integrationURL}
                                    placeholder='https://ci.example/hooks/mm'
                                    onChange={(e) => setIntegrationURL(e.target.value)}
                                />
                                <small style={{opacity: 0.6}}>{'Required https URL of the integration that drives this bot.'}</small>
                            </div>
                            <fieldset style={fieldStyle}>
                                <legend style={{fontSize: 14, fontWeight: 600, border: 'none', marginBottom: 4}}>{'Where does the script / service run?'}</legend>
                                {HOSTING_OPTIONS.map((opt) => (
                                    <label
                                        key={opt.value}
                                        style={checkRowStyle}
                                    >
                                        <input
                                            type='radio'
                                            name='bot-hosting'
                                            checked={hostingEnv === opt.value}
                                            onChange={() => setHostingEnv(opt.value)}
                                            disabled={submitting}
                                        />{' '}{opt.label}
                                    </label>
                                ))}
                                <small style={{opacity: 0.6}}>{'Where the integration that drives this bot runs (not which Mattermost environment).'}</small>
                            </fieldset>
                            {hostingEnv === 'other' ? (
                                <div style={fieldStyle}>
                                    <label htmlFor='bot-hosting-other'>{'Specify hosting'}</label>
                                    <input
                                        id='bot-hosting-other'
                                        className='form-control'
                                        value={hostingOtherDetail}
                                        maxLength={120}
                                        placeholder='e.g. air-gapped appliance in building A'
                                        onChange={(e) => setHostingOtherDetail(e.target.value)}
                                    />
                                </div>
                            ) : null}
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
                                        <div style={readOnlyFieldStyle}>{primaryChannelLabel}</div>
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
                                        <div style={readOnlyFieldStyle}>{primaryChannelLabel}</div>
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

                {archConfirmOpen ? (
                    <div
                        style={nestedOverlayStyle}
                        onClick={(e) => e.stopPropagation()}
                        data-testid='bot-arch-confirm'
                    >
                        <div
                            ref={archTrap.dialogRef}
                            style={nestedDialogStyle}
                            role='dialog'
                            aria-modal={true}
                            aria-labelledby='rb-arch-title'
                            tabIndex={-1}
                            onKeyDown={archTrap.onKeyDown}
                            onClick={(e) => e.stopPropagation()}
                        >
                            <h3
                                id='rb-arch-title'
                                style={{marginTop: 0}}
                            >{'No architecture link'}</h3>
                            <p>{'You did not include an architecture or design review link. Prefer adding one when you have it. Submit without one?'}</p>
                            <div style={{textAlign: 'right'}}>
                                <button
                                    className='btn btn-tertiary'
                                    style={{marginRight: 8}}
                                    onClick={() => setArchConfirmOpen(false)}
                                    disabled={submitting}
                                >{'Go back'}</button>
                                <button
                                    className='btn btn-primary'
                                    onClick={continueAfterArch}
                                    disabled={submitting || profileBusy || loadingChannels}
                                >{'Submit without architecture link'}</button>
                            </div>
                        </div>
                    </div>
                ) : null}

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
                    const step = Math.min(termsStep, sections.length - 1);
                    const section = sections[step];
                    const isLast = step >= sections.length - 1;
                    const sectionAccepted = acceptedSectionIds.includes(section.id) || (sections.length === 1 && termsAccepted);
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
                                <p style={{opacity: 0.7, marginTop: 0, marginBottom: 12}}>
                                    {`Section ${step + 1} of ${sections.length}`}
                                </p>
                                <h4 style={{marginTop: 0, marginBottom: 8}}>{section.title}</h4>
                                <div
                                    style={statementStyle}
                                    data-testid='bot-compliance-text'
                                >{section.text}</div>
                                <label
                                    htmlFor='bot-terms-accept'
                                    style={{display: 'flex', alignItems: 'flex-start', gap: 10, marginBottom: 16, fontWeight: 'normal', cursor: 'pointer'}}
                                >
                                    <input
                                        id='bot-terms-accept'
                                        type='checkbox'
                                        checked={sectionAccepted}
                                        onChange={(e) => {
                                            const on = e.target.checked;
                                            setTermsAccepted(on);
                                            setAcceptedSectionIds((prev) => {
                                                if (on) {
                                                    return prev.includes(section.id) ? prev : [...prev, section.id];
                                                }
                                                return prev.filter((id) => id !== section.id);
                                            });
                                        }}
                                        disabled={submitting}
                                        style={{marginTop: 3}}
                                        data-testid='bot-terms-checkbox'
                                    />
                                    <span>{`I have read and agree to “${section.title}”.`}</span>
                                </label>
                                <div style={{display: 'flex', justifyContent: 'space-between', gap: 8}}>
                                    <button
                                        className='btn btn-tertiary'
                                        onClick={cancelTerms}
                                        disabled={submitting}
                                    >{'Cancel'}</button>
                                    <div>
                                        {step > 0 ? (
                                            <button
                                                className='btn btn-tertiary'
                                                style={{marginRight: 8}}
                                                disabled={submitting}
                                                onClick={() => {
                                                    setTermsAccepted(false);
                                                    setTermsStep(step - 1);
                                                }}
                                            >{'Back'}</button>
                                        ) : null}
                                        <button
                                            className='btn btn-primary'
                                            onClick={() => {
                                                if (!sectionAccepted) {
                                                    setError('Check the box to agree to this Terms section.');
                                                    return;
                                                }
                                                const accepted = acceptedSectionIds.includes(section.id) ?
                                                    acceptedSectionIds :
                                                    [...acceptedSectionIds, section.id];
                                                setAcceptedSectionIds(accepted);
                                                if (!isLast) {
                                                    setTermsAccepted(false);
                                                    setTermsStep(step + 1);
                                                    return;
                                                }
                                                if (sections.some((s) => !accepted.includes(s.id))) {
                                                    setError('Accept every Terms section before submitting.');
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
                                            disabled={submitting || profileBusy || loadingChannels || !sectionAccepted}
                                        >
                                            {(() => {
                                                if (submitting) {
                                                    return 'Submitting…';
                                                }
                                                if (isLast) {
                                                    return 'Agree and submit';
                                                }
                                                return 'Agree and continue';
                                            })()}
                                        </button>
                                    </div>
                                </div>
                            </div>
                        </div>
                    );
                })() : null}
            </div>
        </div>
    );
};
