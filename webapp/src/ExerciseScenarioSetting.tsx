import React from 'react';

import {readSiblingBool} from './adminConsoleSiblings';

// System Console custom setting for ExerciseScenarioJSON. Hidden unless
// exercise mode is on (the sibling EnableExercise toggle). Blank still means
// the built-in scenario on the server, so Load example only prefills the
// textarea as a starting point; it does not change that behavior.

type Props = {
    id: string;
    label?: React.ReactNode;
    helpText?: React.ReactNode;
    value: string;
    disabled?: boolean;
    onChange: (id: string, value: string) => void;
    setSaveNeeded?: () => void;
    config?: Record<string, unknown>;
    currentState?: Record<string, unknown>;
};

const EXAMPLE_SCENARIO = JSON.stringify(
    {
        id: 'example',
        name: 'Example Exercise',
        personas: [
            {role: 'lead', first_name: 'Alex', last_name: 'Rivera', position: 'Exercise lead'},
            {role: 'member', first_name: 'Sam', last_name: 'Okafor', position: 'Exercise participant'},
        ],
        operations: [
            {
                act: 1,
                operation_id: 'ops-channel',
                kind: 'channel',
                suffix: 'ops',
                display_name: 'Exercise Ops',
                purpose: 'Coordination channel for the exercise.',
                requester: 'lead',
                members: ['member'],
                admins: ['lead'],
            },
            {
                act: 1,
                operation_id: 'planning-channel-request',
                kind: 'channel_request',
                suffix: 'planning',
                display_name: 'Exercise Planning',
                purpose: 'A requested channel waiting on the approval card.',
                requester: 'member',
                members: ['lead'],
            },
        ],
    },
    null,
    2,
);

const ExerciseScenarioSetting: React.FC<Props> = (props) => {
    if (!readSiblingBool(props, 'EnableExercise')) {
        return null;
    }

    const commit = (next: string) => {
        props.onChange(props.id, next);
        props.setSaveNeeded?.();
    };

    return (
        <div
            style={{
                border: '1px solid rgba(63, 67, 80, 0.16)',
                borderRadius: 4,
                padding: 12,
                background: 'rgba(255, 255, 255, 0.35)',
            }}
        >
            <label
                htmlFor={`${props.id}-textarea`}
                style={{fontWeight: 600, display: 'block', marginBottom: 6}}
            >
                {props.label || 'Exercise scenario (JSON)'}
            </label>
            <textarea
                id={`${props.id}-textarea`}
                className='form-control'
                value={props.value || ''}
                disabled={props.disabled}
                rows={12}
                spellCheck={false}
                placeholder='Leave blank to use the built-in fictional scenario.'
                onChange={(e) => commit(e.target.value)}
            />
            <div style={{display: 'flex', gap: 8, alignItems: 'center', marginTop: 8, flexWrap: 'wrap'}}>
                <button
                    type='button'
                    className='btn btn-sm btn-tertiary'
                    disabled={props.disabled}
                    onClick={() => commit(EXAMPLE_SCENARIO)}
                >
                    {'Load example'}
                </button>
                <span style={{fontSize: 12, opacity: 0.7}}>
                    {'Fills a minimal sample you can edit. Clear the box to fall back to the built-in scenario.'}
                </span>
            </div>
            {props.helpText ? (
                <div style={{fontSize: 13, opacity: 0.8, marginTop: 8, lineHeight: 1.4}}>
                    {props.helpText}
                </div>
            ) : null}
        </div>
    );
};

export default ExerciseScenarioSetting;
