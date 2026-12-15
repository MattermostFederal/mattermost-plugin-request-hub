import manifest from 'manifest';

import {getCSRFToken} from './client';

// Client for the bot questionnaire template routes, System Admins only.

export type QuestionnaireTemplateField = {
    name: string;
    label: string;
    kind: string;
    required: boolean;
    options: string[];
    page: number;
};

export type QuestionnaireTemplateChange = {
    action: string;
    name: string;
    sha256: string;
    questions: number;
    actor_name: string;
    at: number;
};

// QuestionnaireTemplatePreview is what the System Console shows about the
// bot questionnaire template: what the plugin read from it, and its
// change history. error is set when an upload was refused.
export type QuestionnaireTemplatePreview = {
    name: string;
    sha256: string;
    custom: boolean;
    uploaded_at?: number;
    questions: QuestionnaireTemplateField[];
    prefilled: string[];
    warnings: string[];
    history: QuestionnaireTemplateChange[];
    error?: string;
};

const templatePath = `/plugins/${manifest.id}/api/v1/bot_questionnaire_template`;

function strings(v: unknown): string[] {
    return Array.isArray(v) ? v.filter((s): s is string => typeof s === 'string') : [];
}

function toTemplatePreview(body: Record<string, unknown> | null): QuestionnaireTemplatePreview {
    const b = body ?? {};
    const fields = Array.isArray(b.questions) ? b.questions as Array<Record<string, unknown>> : [];
    const history = Array.isArray(b.history) ? b.history as Array<Record<string, unknown>> : [];
    return {
        name: typeof b.name === 'string' ? b.name : '',
        sha256: typeof b.sha256 === 'string' ? b.sha256 : '',
        custom: Boolean(b.custom),
        uploaded_at: typeof b.uploaded_at === 'number' ? b.uploaded_at : undefined,
        questions: fields.map((f) => ({
            name: String(f.name ?? ''),
            label: String(f.label ?? f.name ?? ''),
            kind: String(f.kind ?? ''),
            required: Boolean(f.required),
            options: strings(f.options),
            page: typeof f.page === 'number' ? f.page : 0,
        })),
        prefilled: strings(b.prefilled),
        warnings: strings(b.warnings),
        history: history.map((h) => ({
            action: String(h.action ?? ''),
            name: String(h.name ?? ''),
            sha256: String(h.sha256 ?? ''),
            questions: typeof h.questions === 'number' ? h.questions : 0,
            actor_name: String(h.actor_name ?? ''),
            at: typeof h.at === 'number' ? h.at : 0,
        })),
        error: typeof b.error === 'string' && b.error ? b.error : undefined,
    };
}

async function templateRequest(method: string, body?: Blob): Promise<QuestionnaireTemplatePreview | {error: string}> {
    try {
        const headers: Record<string, string> = {'X-Requested-With': 'XMLHttpRequest'};
        if (method !== 'GET') {
            headers['X-CSRF-Token'] = getCSRFToken();
        }
        if (body) {
            headers['Content-Type'] = 'application/pdf';
        }
        const response = await fetch(templatePath, {method, credentials: 'same-origin', headers, body});
        if (!response.ok) {
            if (response.status === 413) {
                return {error: 'The template must be 2 MB or smaller.'};
            }
            return {error: `Request failed (${response.status}).`};
        }
        return toTemplatePreview(await response.json());
    } catch {
        return {error: 'Could not reach the server. Check your connection and try again.'};
    }
}

// fetchQuestionnaireTemplate reads the active bot questionnaire template.
// System Admins only.
export function fetchQuestionnaireTemplate() {
    return templateRequest('GET');
}

// uploadQuestionnaireTemplate replaces the bot questionnaire template with
// a fillable PDF.
export function uploadQuestionnaireTemplate(file: Blob) {
    return templateRequest('POST', file);
}

// resetQuestionnaireTemplate goes back to the built-in template.
export function resetQuestionnaireTemplate() {
    return templateRequest('DELETE');
}

// questionnaireTemplateURL downloads a blank template: the active one, the
// built-in one, or any version by its SHA-256.
export function questionnaireTemplateURL(which?: {builtin?: boolean; sha256?: string}): string {
    if (which?.sha256) {
        return `${templatePath}.pdf?sha256=${encodeURIComponent(which.sha256)}`;
    }
    return `${templatePath}.pdf${which?.builtin ? '?builtin=true' : ''}`;
}
