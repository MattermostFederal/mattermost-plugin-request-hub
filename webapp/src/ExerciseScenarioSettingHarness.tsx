import React, {useState} from 'react';

import ExerciseScenarioSetting from './ExerciseScenarioSetting';

// Playwright CT needs a story outside the .pw.tsx file for controlled inputs:
// fill() only sticks when onChange updates value.
type Props = {
    id: string;
    config: Record<string, unknown>;
    onChange?: (id: string, value: string) => void;
};

export const ExerciseScenarioSettingHarness: React.FC<Props> = ({id, config, onChange}) => {
    const [value, setValue] = useState('');
    return (
        <ExerciseScenarioSetting
            id={id}
            value={value}
            config={config}
            onChange={(changedId, next) => {
                setValue(next);
                onChange?.(changedId, next);
            }}
        />
    );
};
