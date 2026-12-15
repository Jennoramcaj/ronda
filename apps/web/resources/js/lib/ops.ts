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

/** A row's op family: db, http, cache, view, queue, other; transaction roots apart. */
export function opFamily(row: Pick<WaterfallRow, 'kind' | 'op'>): string {
    const op = row.op;
    if (row.kind === 'transaction') return 'Transaction';
    if (op.startsWith('db')) return 'Database';
    if (op.startsWith('http') || op.startsWith('resource')) return 'HTTP';
    if (op.startsWith('cache')) return 'Cache';
    if (op.startsWith('view') || op.startsWith('ui') || op.startsWith('render')) return 'View';
    if (op.startsWith('queue')) return 'Queue';
    return 'Other';
}

/** The colour of a row's op family. */
export function opColor(row: Pick<WaterfallRow, 'kind' | 'op'>): string {
    const family = opFamily(row);
    return opFamilies.find((f) => f.name === family)!.color;
}
