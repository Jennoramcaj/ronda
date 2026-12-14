import { router } from '@inertiajs/vue3';

// The custom range of a view lives in the query string as from and to (RFC 3339, UTC); the server
// checks them and falls back to the preset (docs/architecture.md, "Interfaccia"). Other filters stay;
// a page of older logs or a cursor doesn't, since it belongs to the range before.
const pagination = ['before_ts', 'before_id', 'cursor'];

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
    visit((q) => {
        q.delete('from');
        q.delete('to');
        q.set(param, value);
    });
}

/** Drops the custom range: the view shows its preset again. */
export function resetRange() {
    visit((q) => {
        q.delete('from');
        q.delete('to');
    });
}
