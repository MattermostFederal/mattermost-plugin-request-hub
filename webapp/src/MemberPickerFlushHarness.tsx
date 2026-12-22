import React, {useRef, useState} from 'react';

import {MemberPicker} from './MemberPicker';

type Props = {
    value: string;
    teamId?: string;
    onChange: (value: string) => void;
};

// Mounted as a CT story so flush can run inside the browser; a Node-side ref
// crossing Playwright's mount boundary does not keep a callable flush.
export const MemberPickerFlushHarness = ({value, teamId, onChange}: Props) => {
    const ref = useRef<{flush:() => string} | null>(null);
    const [flushed, setFlushed] = useState('');
    return (
        <>
            <MemberPicker
                ref={ref}
                value={value}
                teamId={teamId}
                onChange={onChange}
            />
            <button
                type='button'
                onClick={() => setFlushed(ref.current?.flush() ?? '')}
            >{'Flush'}</button>
            <div data-testid='flush-out'>{flushed}</div>
        </>
    );
};
