import type { WaterfallRow } from '@/types/performance';

export const opFamilies = [
    { name: 'Transaction', color: 'var(--primary)' },
    { name: 'Database', color: 'var(--op-db)' },
    { name: 'HTTP', color: 'var(--op-http)' },
    { name: 'Cache', color: 'var(--op-cache)' },
    { name: 'View', color: 'var(--op-view)' },
    { name: 'Queue', color: 'var(--op-queue)' },
    { name: 'Other', color: 'var(--op-other)' },
];

/** The colour of a row's op family: db, http, cache, view, queue, other; transaction roots apart. */
export function opColor(row: Pick<WaterfallRow, 'kind' | 'op'>): string {
    const op = row.op;
    if (row.kind === 'transaction') return 'var(--primary)';
    if (op.startsWith('db')) return 'var(--op-db)';
    if (op.startsWith('http') || op.startsWith('resource')) return 'var(--op-http)';
    if (op.startsWith('cache')) return 'var(--op-cache)';
    if (op.startsWith('view') || op.startsWith('ui') || op.startsWith('render')) return 'var(--op-view)';
    if (op.startsWith('queue')) return 'var(--op-queue)';
    return 'var(--op-other)';
}
