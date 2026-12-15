<script setup lang="ts">
import { ChevronRight } from '@lucide/vue';
import { computed, ref } from 'vue';

import MethodTag from '@/components/MethodTag.vue';
import { absolute } from '@/lib/time';
import type { Pair } from '@/types/issues';
import { duration, type TransactionView, type WaterfallRow } from '@/types/performance';

// The request of a trace's http.server transaction, as a page of its own: where and when, its status, who
// made it, what it ran (queries, cache, outgoing HTTP, queued jobs, from the spans) and its headers. All of it
// from the normalized transaction (telemetry.TransactionView) and the waterfall: text only.
const props = defineProps<{ transaction: TransactionView; rows: WaterfallRow[] }>();

const request = computed(() => props.transaction.request);
// Closed it shows only the request line; the waterfall comes first.
const open = ref(false);

const facts = computed<Pair[]>(() =>
    [
        { key: 'Date', value: absolute(props.transaction.ts) },
        { key: 'Duration', value: duration(props.transaction.duration_ms) },
        { key: 'Environment', value: props.transaction.environment },
        { key: 'Release', value: props.transaction.release },
        { key: 'Server', value: props.transaction.server },
    ].filter((p) => p.value),
);

// The spans of the request's project (a trace can cross projects), those grouped under a repeat included.
const spans = computed(() => {
    const out: WaterfallRow[] = [];
    const walk = (rows: WaterfallRow[]) => {
        for (const r of rows) {
            if (r.kind === 'span' && r.project_id === props.transaction.project_id) out.push(r);
            walk(r.members ?? []);
        }
    };
    walk(props.rows);
    return out;
});
const families: { label: string; match: (op: string) => boolean }[] = [
    { label: 'Queries', match: (op) => (op === 'db' || op.startsWith('db.')) && op !== 'db.transaction' },
    { label: 'Outgoing requests', match: (op) => op === 'http.client' },
    { label: 'Cache', match: (op) => op.startsWith('cache.') },
    { label: 'Queued jobs', match: (op) => op === 'queue.publish' },
    { label: 'Mail', match: (op) => op.startsWith('mail') },
    { label: 'Views', match: (op) => op.startsWith('view.') },
];
const events = computed(() =>
    families.map((f) => {
        const matched = spans.value.filter((s) => f.match(s.op));
        return { label: f.label, count: matched.length, ms: matched.reduce((sum, s) => sum + s.duration_ms, 0) };
    }),
);
const headers = computed(() => [...(request.value?.headers ?? [])].sort((a, b) => a.key.localeCompare(b.key)));
const statusTone = computed(() => {
    const s = props.transaction.http_status;
    return s == null
        ? 'bg-muted text-muted-foreground'
        : s >= 500
          ? 'bg-data-error/15 text-data-error'
          : s >= 400
            ? 'bg-data-warn/15 text-data-warn'
            : 'bg-data-ok/15 text-data-ok';
});
</script>

<template>
    <section class="rounded-xl border bg-card" aria-label="Request">
        <h2>
            <button
                type="button"
                class="flex w-full min-w-0 items-center gap-2 rounded-xl px-5 py-3.5 text-left hover:bg-muted/30"
                :aria-expanded="open"
                @click="open = !open"
            >
                <ChevronRight
                    class="size-4 shrink-0 text-muted-foreground transition-transform"
                    :class="{ 'rotate-90': open }"
                />
                <MethodTag :method="transaction.http_method || request?.method || ''" />
                <span class="min-w-0 truncate font-mono text-sm font-semibold" :title="request?.url">{{
                    request?.url || transaction.name
                }}</span>
                <span class="min-w-4 flex-1 border-b border-dotted border-border" aria-hidden="true" />
                <span class="rounded px-2 py-0.5 font-mono text-xs font-semibold" :class="statusTone">{{
                    transaction.http_status ?? '—'
                }}</span>
            </button>
        </h2>

        <div v-if="open" class="flex flex-col gap-6 border-t px-5 pt-4 pb-5">
            <dl class="flex flex-col gap-2 text-sm">
                <div v-for="f in facts" :key="f.key" class="flex items-baseline gap-2">
                    <dt class="font-mono text-[11px] tracking-wider text-muted-foreground uppercase">{{ f.key }}</dt>
                    <span class="flex-1 border-b border-dotted border-border" aria-hidden="true" />
                    <dd class="font-mono text-xs">{{ f.value }}</dd>
                </div>
            </dl>

            <div v-if="transaction.user.length">
                <h3 class="mb-2 text-sm font-semibold">User</h3>
                <dl class="flex flex-col gap-2 text-sm">
                    <div v-for="u in transaction.user" :key="u.key" class="flex items-baseline gap-2">
                        <dt class="font-mono text-[11px] tracking-wider text-muted-foreground uppercase">
                            {{ u.key }}
                        </dt>
                        <span class="flex-1 border-b border-dotted border-border" aria-hidden="true" />
                        <dd class="min-w-0 truncate font-mono text-xs" :title="u.value">{{ u.value }}</dd>
                    </div>
                </dl>
            </div>

            <div>
                <h3 class="mb-2 text-sm font-semibold">Events</h3>
                <dl class="grid gap-x-8 gap-y-2 text-sm sm:grid-cols-2">
                    <div v-for="e in events" :key="e.label" class="flex items-baseline gap-2">
                        <dt class="font-mono text-[11px] tracking-wider text-muted-foreground uppercase">
                            {{ e.label }}
                        </dt>
                        <span class="flex-1 border-b border-dotted border-border" aria-hidden="true" />
                        <dd class="font-mono text-xs" :class="{ 'text-muted-foreground': !e.count }">
                            {{ e.count }} {{ e.count === 1 ? 'event' : 'events'
                            }}<template v-if="e.count"> / {{ duration(e.ms) }}</template>
                        </dd>
                    </div>
                </dl>
            </div>

            <div v-if="headers.length">
                <h3 class="mb-2 text-sm font-semibold">Headers</h3>
                <dl class="flex flex-col gap-2 text-sm">
                    <div v-for="(h, i) in headers" :key="i" class="flex items-baseline gap-2">
                        <dt class="shrink-0 font-mono text-[11px] tracking-wider text-muted-foreground uppercase">
                            {{ h.key }}
                        </dt>
                        <span class="min-w-4 flex-1 border-b border-dotted border-border" aria-hidden="true" />
                        <dd class="max-w-[70%] font-mono text-xs break-all">{{ h.value }}</dd>
                    </div>
                </dl>
            </div>
        </div>
    </section>
</template>
