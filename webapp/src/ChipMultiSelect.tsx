import React, {useRef} from 'react';

// A multi-select rendered as removable chips plus an "add" dropdown. A change
// made right after a navigation key is ignored, so Windows browsers do not add
// the highlighted option on arrow-key change while the closed <select> has focus.
// Shared by the bot request modal's team/channel pickers (create and manage).

export type ChipOption = {id: string; label: string; menuLabel?: string};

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

const fieldStyle: React.CSSProperties = {marginBottom: 16};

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

// Space is left out: it opens the list, and a click in the open list is a
// real pick.
const isSelectNavKey = (key: string) => (key.length === 1 && key !== ' ') || ['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End', 'PageUp', 'PageDown'].includes(key);

export const ChipMultiSelect = ({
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
                    // Remember when a navigation key was pressed so the change
                    // it causes is not taken as a pick. Enter (or a click) in
                    // an open list is a real pick.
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
