import React, {useState} from 'react';

import {TwoStepApproverModeSetting} from './TwoStepApproverSettings';

// Playwright CT refuses components defined inside .pw.tsx files. Keep the
// controlled value here so re-enable can restore the prior attribute pool.
type Props = {
    id: string;
    initialValue: string;
};

export const TwoStepApproverModeHarness: React.FC<Props> = ({id, initialValue}) => {
    const [value, setValue] = useState(initialValue);
    return (
        <TwoStepApproverModeSetting
            id={id}
            value={value}
            onChange={(_id, v) => setValue(String(v))}
        />
    );
};
