import manifest from 'manifest';

// Helpers for System Console custom settings that need to read or write a
// sibling plugin setting. Custom settings only receive their own live value
// plus the saved `config` (and, when present, `currentState`); siblings are
// read from there so one setting can show/hide or default another.

type SiblingProps = {
    config?: Record<string, unknown>;
    currentState?: Record<string, unknown>;
};

function pluginConfig(source?: Record<string, unknown>): Record<string, unknown> | undefined {
    const plugins = (source?.PluginSettings as {Plugins?: Record<string, Record<string, unknown>>} | undefined)?.Plugins;
    return plugins?.[manifest.id];
}

function readRaw(props: SiblingProps, key: string): unknown {
    const pick = (cfg?: Record<string, unknown>) => (cfg ? cfg[key] ?? cfg[key.toLowerCase()] : undefined);
    const live = pick(pluginConfig(props.currentState));
    return live === undefined ? pick(pluginConfig(props.config)) : live;
}

export function readSiblingSetting(props: SiblingProps, key: string): string {
    const v = readRaw(props, key);
    return typeof v === 'string' ? v : '';
}

export function readSiblingBool(props: SiblingProps, key: string): boolean {
    return readSiblingBoolOr(props, key, false);
}

function asBool(v: unknown, whenUnset: boolean): boolean {
    if (typeof v === 'boolean') {
        return v;
    }
    if (typeof v === 'string') {
        return v === 'true';
    }
    if (v === undefined || v === null) {
        return whenUnset;
    }
    return Boolean(v);
}

// readSiblingBoolOr is readSiblingBool with an explicit fallback when the
// sibling was never written (neither live state nor saved config).
export function readSiblingBoolOr(props: SiblingProps, key: string, whenUnset: boolean): boolean {
    return asBool(readRaw(props, key), whenUnset);
}

// readSavedSiblingBoolOr reads only the persisted config (ignores unsaved
// currentState). Use when a UI action must not unlock until Save.
export function readSavedSiblingBoolOr(props: SiblingProps, key: string, whenUnset: boolean): boolean {
    const pick = (cfg?: Record<string, unknown>) => (cfg ? cfg[key] ?? cfg[key.toLowerCase()] : undefined);
    return asBool(pick(pluginConfig(props.config)), whenUnset);
}

// siblingSettingId rewrites the trailing key of a
// PluginSettings.Plugins.<plugin-id>.<key> path so onChange can target a
// sibling. escapePathPart collapses the dotted plugin id into one dot-free
// segment, so the final path segment is always the setting key.
export function siblingSettingId(fullId: string, key: string): string {
    return fullId.replace(/[^.]+$/, key.toLowerCase());
}
