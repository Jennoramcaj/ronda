import { ref } from 'vue';

// The way back from a trace: the last page of a project seen before it, as it was (filters, page of a list),
// with the label of its section. A trace opened from a link has none: its page falls back on its own.
const previous = ref<{ url: string; project: string; label: string } | null>(null);

export function rememberPage(url: string, project: string, label: string) {
    previous.value = { url, project, label };
}

/** Where a trace of the project goes back to, and what to call it, when a page of it came before. */
export function backFor(project: string): { url: string; label: string } | null {
    const p = previous.value;
    if (!p || p.project !== project) {
        return null;
    }
    const q = new URL(p.url, 'http://localhost').searchParams;
    // A route's page is named by its route, as its title.
    const route = p.url.split('?')[0].endsWith('/requests/route')
        ? `${q.get('method') ?? ''} ${q.get('name') ?? ''}`.trim()
        : '';
    return { url: p.url, label: `Back to ${route || p.label}` };
}
