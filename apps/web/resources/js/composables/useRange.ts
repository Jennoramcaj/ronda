import { router } from '@inertiajs/vue3';
import { reactive } from 'vue';

// The custom range of a view lives in the query string as from and to (RFC 3339, UTC); the server
// checks them and falls back to the preset (docs/architecture.md, "Interfaccia"). Other filters stay;
// a page of older logs or a cursor doesn't, since it belongs to the range before.
const pagination = ['before_ts', 'before_id', 'cursor', 'page'];

/** The shortest range a selection asks for: the server refuses shorter ones. */
export const minRangeMs = 5 * 60 * 1000;

function visit(change: (q: URLSearchParams) => void) {
    const url = new URL(window.location.href);
    change(url.searchParams);
    for (const key of pagination) {
        url.searchParams.delete(key);
    }
    router.get(url.pathname + url.search, {}, { preserveScroll: true });
}

const rfc3339 = (d: Date) => d.toISOString().replace(/\.\d{3}Z$/, 'Z');

// Environment, period and custom range follow the user from view to view, also through pages whose URL
// doesn't carry them (an issue, the scheduler): the navigation links carry the last ones a page showed.
// Only a preset or Reset drops the custom range; only "All environments" the environment.
const shared = ['environment', 'period', 'from', 'to'] as const;
const kept = reactive<Record<string, string>>({});

/** Keeps what a page's URL says; period only from the views that have one (the issue list's is its own). */
export function rememberFilters(url: string, hasPeriod: boolean) {
    const q = new URL(url, 'http://localhost').searchParams;
    for (const key of shared) {
        const v = q.get(key);
        if (v && (key !== 'period' || hasPeriod)) {
            kept[key] = v;
        }
    }
}

export function forgetFilter(...keys: string[]) {
    for (const key of keys) {
        delete kept[key];
    }
}

/** The kept filters as a query string, for the navigation's links. */
export function keptFilters(): string {
    const q = new URLSearchParams();
    for (const key of shared) {
        if (kept[key]) q.set(key, kept[key]);
    }
    const s = q.toString();
    return s ? `?${s}` : '';
}

/** Shows the range from–to: what dragging on a chart selects. */
export function selectRange(from: Date, to: Date) {
    if (to.getTime() - from.getTime() < minRangeMs) {
        return;
    }
    visit((q) => {
        q.set('from', rfc3339(from));
        q.set('to', rfc3339(to));
    });
}

/** Goes back to a preset: param is the preset's name in the query string. */
export function selectPreset(param: string, value: string) {
    forgetFilter('from', 'to');
    visit((q) => {
        q.delete('from');
        q.delete('to');
        q.set(param, value);
    });
}

/** Drops the custom range: the view shows its preset again. */
export function resetRange() {
    forgetFilter('from', 'to');
    visit((q) => {
        q.delete('from');
        q.delete('to');
    });
}
