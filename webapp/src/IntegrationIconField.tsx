import React, {useRef, useState} from 'react';

import {readIntegrationImage} from './integrationImage';

const fieldStyle: React.CSSProperties = {marginBottom: 0};

type IntegrationIconFieldProps = {

    /** Bot-attached hooks inherit; standalone hooks can upload. */
    mode: 'inherit' | 'upload';
    id: string;
    label?: string;
    disabled?: boolean;

    /** Data URL for upload mode. */
    value?: string;
    onChange?: (dataURL: string) => void;
    onError?: (message: string) => void;
    onBusyChange?: (busy: boolean) => void;
    inheritNote?: string;
    uploadHelp?: string;
};

export const IntegrationIconField = ({
    mode,
    id,
    label = 'Profile picture',
    disabled = false,
    value = '',
    onChange,
    onError,
    onBusyChange,
    inheritNote = "Uses this bot's icon when the webhook is created.",
    uploadHelp = 'PNG or JPEG, resized to fit under 512 KB. Shown when the webhook posts.',
}: IntegrationIconFieldProps) => {
    const inputRef = useRef<HTMLInputElement>(null);
    const sessionRef = useRef(0);
    const [busy, setBusy] = useState(false);
    const preview = value;

    const setBusyState = (next: boolean) => {
        setBusy(next);
        onBusyChange?.(next);
    };

    if (mode === 'inherit') {
        return (
            <div style={fieldStyle}>
                <label>{label}</label>
                <small style={{display: 'block', opacity: 0.6, marginTop: 4}}>{inheritNote}</small>
            </div>
        );
    }

    return (
        <div style={fieldStyle}>
            <label htmlFor={id}>{`${label} (optional)`}</label>
            <div style={{display: 'flex', alignItems: 'center', gap: 12, marginTop: 4}}>
                {preview ? (
                    <img
                        src={preview}
                        alt='Webhook icon preview'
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
                        ref={inputRef}
                        id={id}
                        type='file'
                        accept='image/png,image/jpeg'
                        disabled={disabled || busy}
                        onChange={async (e) => {
                            const file = e.target.files?.[0];
                            if (!file || !onChange) {
                                return;
                            }
                            const session = ++sessionRef.current;
                            setBusyState(true);
                            try {
                                const dataURL = await readIntegrationImage(file);
                                if (session !== sessionRef.current) {
                                    return;
                                }
                                onChange(dataURL);
                            } catch (err) {
                                if (session !== sessionRef.current) {
                                    return;
                                }
                                onChange('');
                                if (inputRef.current) {
                                    inputRef.current.value = '';
                                }
                                onError?.(err instanceof Error ? err.message : 'Could not use that image.');
                            } finally {
                                if (session === sessionRef.current) {
                                    setBusyState(false);
                                }
                            }
                        }}
                    />
                    {preview ? (
                        <button
                            type='button'
                            className='btn btn-link'
                            style={{paddingLeft: 0, marginTop: 4}}
                            disabled={disabled || busy}
                            onClick={() => {
                                onChange?.('');
                                if (inputRef.current) {
                                    inputRef.current.value = '';
                                }
                            }}
                        >{'Remove image'}</button>
                    ) : null}
                    <div>
                        <small style={{opacity: 0.6}}>{busy ? 'Preparing image…' : uploadHelp}</small>
                    </div>
                </div>
            </div>
        </div>
    );
};
