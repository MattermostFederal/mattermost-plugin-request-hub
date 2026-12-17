// sitePath prefixes Mattermost API and plugin URLs with the site subpath
// (window.basename), matching public/help/nav-visibility.js sitePrefix handling.

declare global {
    interface Window {
        basename?: string;
    }
}

/** Site subpath with no trailing slash (e.g. "/company" or ""). */
export function sitePrefix(): string {
    const raw = typeof window === 'undefined' ? '' : (window.basename || '');
    return raw.replace(/\/$/, '');
}

/** Absolute path under the site subpath, e.g. siteURL('/api/v4/groups'). */
export function siteURL(path: string): string {
    const p = path.startsWith('/') ? path : `/${path}`;
    return `${sitePrefix()}${p}`;
}
