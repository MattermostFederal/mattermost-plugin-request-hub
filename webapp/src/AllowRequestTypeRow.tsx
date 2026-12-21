import React from 'react';

// One row of the Allowed request types table. Each Allow* bool setting
// registers this component so the toggles read as a table (Request type |
// Enabled | Description) instead of a stack of separate switches. The first
// row also renders the column header; detection is by key so order changes in
// the manifest are the only thing that moves it.

type Props = {
    id: string;
    label?: React.ReactNode;
    helpText?: React.ReactNode;
    value: boolean | string;
    disabled?: boolean;
    onChange: (id: string, value: boolean) => void;
};

const FIRST_KEY = 'allowchannelrequests';
const GRID = 'minmax(160px, 220px) 72px minmax(0, 1fr)';

const headerStyle: React.CSSProperties = {
    display: 'grid',
    gridTemplateColumns: GRID,
    gap: 12,
    padding: '0 0 6px',
    fontSize: 12,
    fontWeight: 600,
    textTransform: 'uppercase',
    letterSpacing: 0.3,
    opacity: 0.7,
};

const rowStyle: React.CSSProperties = {
    display: 'grid',
    gridTemplateColumns: GRID,
    gap: 12,
    alignItems: 'start',
    padding: '10px 0',
    borderTop: '1px solid rgba(63, 67, 80, 0.12)',
};

const AllowRequestTypeRow: React.FC<Props> = (props) => {
    const checked = props.value === true || props.value === 'true';
    const isFirst = props.id.toLowerCase().endsWith(FIRST_KEY);
    const checkboxId = `${props.id}-enabled`;

    return (
        <>
            {isFirst ? (
                <div
                    style={headerStyle}
                    aria-hidden={true}
                >
                    <span>{'Request type'}</span>
                    <span>{'Enabled'}</span>
                    <span>{'Description'}</span>
                </div>
            ) : null}
            <div style={rowStyle}>
                <label
                    htmlFor={checkboxId}
                    style={{fontWeight: 600, margin: 0, cursor: props.disabled ? 'default' : 'pointer'}}
                >
                    {props.label}
                </label>
                <input
                    id={checkboxId}
                    type='checkbox'
                    checked={checked}
                    disabled={props.disabled}
                    onChange={(e) => props.onChange(props.id, e.target.checked)}
                />
                <div style={{fontSize: 13, opacity: 0.8, lineHeight: 1.4}}>
                    {props.helpText}
                </div>
            </div>
        </>
    );
};

export default AllowRequestTypeRow;
