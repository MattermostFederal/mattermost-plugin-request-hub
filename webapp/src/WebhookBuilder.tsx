import React from 'react';

// Shared multi-hook builder used by the bot request modal for both "Request a
// new bot" and "Update a bot I own". Each row is one incoming or outgoing
// webhook; the channel must be one the bot is (or will be) a member of, so the
// caller passes the eligible channels. The component is controlled: it owns no
// state and reports every change through onChange.

/** Matches the server maxBotWebhooksPerTicket soft cap. */
export const MAX_BOT_WEBHOOKS = 5;

export type WebhookDraft = {
    type: 'incoming' | 'outgoing';
    channelId: string;
    displayName: string;
    callbackURL: string;
};

/** The channel fields the builder needs — a subset of BotHomeChannel. */
export type WebhookChannelOption = {
    id: string;
    name: string;
    display_name: string;
    type: string;
};

// channelLabel renders a channel for a picker: display name, ~slug, and whether
// it is public or private, with an optional team suffix for cross-team lists.
export const channelLabel = (ch: {name: string; display_name: string; type: string}, teamName?: string): string => {
    const kind = ch.type === 'P' ? 'private' : 'public';
    const base = `${ch.display_name || ch.name} (~${ch.name}, ${kind})`;
    return teamName ? `${base} · ${teamName}` : base;
};

// validateWebhookDrafts mirrors the server checks: within the cap, each row
// needs an eligible channel, outgoing hooks need a public channel plus an
// http(s) callback URL. Returns the first problem, or null when all rows pass.
export const validateWebhookDrafts = (
    webhooks: WebhookDraft[],
    channelOptions: WebhookChannelOption[],
    max: number = MAX_BOT_WEBHOOKS,
): string | null => {
    if (webhooks.length > max) {
        return `At most ${max} webhooks can be requested at once.`;
    }
    for (let i = 0; i < webhooks.length; i++) {
        const row = webhooks[i];
        const n = i + 1;
        if (!row.channelId) {
            return `Webhook ${n}: pick a channel the bot is a member of.`;
        }
        const ch = channelOptions.find((c) => c.id === row.channelId);
        if (!ch) {
            return `Webhook ${n}: channel must be one the bot is (or will be) a member of.`;
        }
        if (row.type === 'outgoing' && ch.type !== 'O') {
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

const subFieldStyle: React.CSSProperties = {marginTop: 12};

type WebhookBuilderProps = {
    webhooks: WebhookDraft[];
    onChange: (next: WebhookDraft[]) => void;
    channelOptions: WebhookChannelOption[];
    disabled?: boolean;

    /** Seeds each new row's display name (e.g. "my-bot incoming"). */
    usernameForPlaceholder?: string;
    max?: number;
    heading?: string;
    helpText?: string;

    /** Shown in a row's channel dropdown when no channel is eligible yet. */
    emptyChannelText?: string;
    wrapperStyle?: React.CSSProperties;
};

export const WebhookBuilder = ({
    webhooks,
    onChange,
    channelOptions,
    disabled = false,
    usernameForPlaceholder = '',
    max = MAX_BOT_WEBHOOKS,
    heading = 'Webhooks (optional)',
    helpText,
    emptyChannelText = 'Pick channels above first',
    wrapperStyle,
}: WebhookBuilderProps) => {
    const uname = usernameForPlaceholder.trim();
    const help = helpText ?? `Add up to ${max} incoming and/or outgoing webhooks. Each channel must be one the bot will join (selected above). Outgoing hooks need a public channel and callback URL.`;

    const addWebhookRow = (type: 'incoming' | 'outgoing') => {
        if (webhooks.length >= max) {
            return;
        }
        const defaultChannel = channelOptions.find((c) => type === 'incoming' || c.type === 'O') || channelOptions[0];
        const suffix = type === 'incoming' ? ' incoming' : ' outgoing';
        onChange([...webhooks, {
            type,
            channelId: defaultChannel?.id || '',
            displayName: uname ? uname + suffix : '',
            callbackURL: '',
        }]);
    };

    const updateWebhookRow = (index: number, patch: Partial<WebhookDraft>) => {
        onChange(webhooks.map((row, i) => (i === index ? {...row, ...patch} : row)));
    };

    const removeWebhookRow = (index: number) => {
        onChange(webhooks.filter((_, i) => i !== index));
    };

    return (
        <div style={wrapperStyle}>
            <div style={{fontWeight: 600, marginBottom: 6}}>{heading}</div>
            <small style={{display: 'block', opacity: 0.6, marginBottom: 10}}>{help}</small>
            {webhooks.map((row, index) => {
                const rowChannels = channelOptions.filter((c) => row.type === 'incoming' || c.type === 'O');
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
                                disabled={disabled}
                            >{'Remove'}</button>
                        </div>
                        <div style={subFieldStyle}>
                            <label htmlFor={`wh-type-${index}`}>{'Type'}</label>
                            <select
                                id={`wh-type-${index}`}
                                className='form-control'
                                value={row.type}
                                disabled={disabled}
                                onChange={(e) => {
                                    const type = e.target.value === 'outgoing' ? 'outgoing' : 'incoming';
                                    const nextChannel = channelOptions.find((c) => type === 'incoming' || c.type === 'O');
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
                                disabled={disabled}
                                placeholder={uname ? `${uname} ${row.type}` : `my-bot ${row.type}`}
                                onChange={(e) => updateWebhookRow(index, {displayName: e.target.value})}
                            />
                        </div>
                        <div style={subFieldStyle}>
                            <label htmlFor={`wh-ch-${index}`}>{row.type === 'outgoing' ? 'Source channel' : 'Target channel'}</label>
                            <select
                                id={`wh-ch-${index}`}
                                className='form-control'
                                value={row.channelId}
                                disabled={disabled || rowChannels.length === 0}
                                onChange={(e) => updateWebhookRow(index, {channelId: e.target.value})}
                            >
                                {rowChannels.length === 0 ? (
                                    <option value=''>{emptyChannelText}</option>
                                ) : rowChannels.map((c) => (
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
                                    disabled={disabled}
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
                    disabled={disabled || webhooks.length >= max}
                    onClick={() => addWebhookRow('incoming')}
                >{'Add incoming webhook'}</button>
                <button
                    type='button'
                    className='btn btn-tertiary btn-sm'
                    disabled={disabled || webhooks.length >= max}
                    onClick={() => addWebhookRow('outgoing')}
                >{'Add outgoing webhook'}</button>
            </div>
        </div>
    );
};
