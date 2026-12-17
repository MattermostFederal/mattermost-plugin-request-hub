import React, {useState} from 'react';

// Custom System Console section wrapper for the channel domain prefix editors.
// Prefixes are optional and verbose, so the section is collapsed by default
// with a one-line summary; expanding reveals the prefix list and per-prefix
// defaults editors (passed in as settingsList).

type Props = {
    settingsList?: React.ReactNode;
    sectionTitle?: React.ReactNode;
    sectionDescription?: React.ReactNode;
};

const PrefixesSection: React.FC<Props> = ({settingsList, sectionTitle, sectionDescription}) => {
    const [open, setOpen] = useState(false);

    return (
        <div
            style={{
                border: '1px solid rgba(63, 67, 80, 0.16)',
                borderRadius: 4,
                marginBottom: 20,
                background: 'rgba(255, 255, 255, 0.2)',
            }}
        >
            <button
                type='button'
                onClick={() => setOpen((v) => !v)}
                aria-expanded={open}
                style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    width: '100%',
                    padding: '12px 16px',
                    background: 'transparent',
                    border: 'none',
                    cursor: 'pointer',
                    textAlign: 'left',
                }}
            >
                <span style={{fontWeight: 600, fontSize: 14}}>
                    {sectionTitle || 'Channel domain prefixes'}
                </span>
                <span
                    aria-hidden={true}
                    style={{opacity: 0.7, fontSize: 12}}
                >
                    {open ? '▾ Hide' : '▸ Show'}
                </span>
            </button>
            {/* Keep editors mounted while collapsed so unfinished prefix drafts survive. */}
            <div style={{display: open ? 'block' : 'none', padding: open ? '0 16px 12px' : 0}}>
                {sectionDescription ? (
                    <p style={{fontSize: 13, opacity: 0.8, margin: '0 0 12px'}}>
                        {sectionDescription}
                    </p>
                ) : null}
                {settingsList}
            </div>
            {open ? null : (
                <p style={{fontSize: 13, opacity: 0.75, margin: 0, padding: '0 16px 12px'}}>
                    {'Optional. Define allowed channel prefixes (team-, project-, …) with suffix rules and per-prefix defaults. Expand to edit.'}
                </p>
            )}
        </div>
    );
};

export default PrefixesSection;
