<script setup lang="ts">
import { Head, Link, usePage } from '@inertiajs/vue3';
import { TriangleAlert } from '@lucide/vue';
import { computed, ref } from 'vue';

import BackLink from '@/components/BackLink.vue';
import Button from '@/components/Button.vue';
import LogList from '@/components/LogList.vue';
import PairsTable from '@/components/PairsTable.vue';
import PayloadDetails from '@/components/PayloadDetails.vue';
import RequestSummary from '@/components/RequestSummary.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import StatTiles from '@/components/StatTiles.vue';
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import WaterfallRows from '@/components/WaterfallRows.vue';
import { backFor } from '@/composables/useBack';
import { opColor, opFamilies, opFamily } from '@/lib/ops';
import { absolute } from '@/lib/time';
import type { LogRow } from '@/types/logs';
import { duration, type TraceView, type WaterfallRow } from '@/types/performance';

const props = defineProps<{ trace: TraceView; logs: LogRow[] }>();

const org = usePage().props.organization!;
const total = computed(() => Math.max(props.trace.duration_ms, 0.001));
// ?span= opens a span: the link of a log to its span.
function findRow(rows: WaterfallRow[], id: string): WaterfallRow | null {
    for (const r of rows) {
        if (r.id === id) return r;
        const inner = findRow(r.members ?? [], id);
        if (inner) return inner;
    }
    return null;
}
const spanParam = new URL(usePage().url, 'http://localhost').searchParams.get('span');
const selected = ref<WaterfallRow | null>(spanParam ? findRow(props.trace.rows, spanParam) : null);
const view = ref<'waterfall' | 'logs'>('waterfall');
const logCounts = computed(() => {
    const out: Record<string, number> = {};
    for (const l of props.logs) {
        if (l.span_id) out[l.span_id] = (out[l.span_id] ?? 0) + 1;
    }
    return out;
});
const open = computed({
    get: () => selected.value !== null,
    set: (v: boolean) => {
        if (!v) selected.value = null;
    },
});
const transaction = computed(() =>
    selected.value?.kind === 'transaction'
        ? props.trace.transactions.find((t) => t.id === selected.value!.id)
        : undefined,
);

// A request's trace opens on the request: its http.server transaction.
const request = computed(() => props.trace.transactions.find((t) => t.op === 'http.server'));

// Back to the page the trace was opened from, as it was; opened from a link, to the request's route, or the
// project's requests.
const project = usePage().props.currentProject;
const back = computed(() => {
    if (!project) return null;
    const from = backFor(project.slug);
    if (from) return from;
    const base = `/orgs/${org.slug}/projects/${project.slug}`;
    const r = request.value;
    if (r && r.project_id === project.id) {
        const q = new URLSearchParams({ method: r.http_method, name: r.name });
        return { url: `${base}/requests/route?${q}`, label: `Back to ${r.http_method} ${r.name}`.trim() };
    }
    return { url: `${base}/requests`, label: 'Back to Requests' };
});

const projectOf = (id: number) => props.trace.projects.find((p) => p.id === id);
const projectBase = (id: number) => `/orgs/${org.slug}/projects/${projectOf(id)?.slug}`;
const isQuery = (op: string) => (op === 'db' || op.startsWith('db.')) && op !== 'db.transaction';

const tiles = computed(() => [
    { label: 'Duration', value: duration(props.trace.duration_ms) },
    { label: 'Projects', value: props.trace.projects.map((p) => p.name).join(', ') },
    { label: 'Spans', value: props.trace.spans.toLocaleString('en') },
    {
        label: 'Errors',
        value: String(props.trace.errors),
        tone: props.trace.errors > 0 ? ('error' as const) : undefined,
    },
]);

// The legend hides and shows a family of spans: its rows leave the waterfall, the others keep their place.
const hidden = ref<Set<string>>(new Set());
function toggleFamily(name: string) {
    const next = new Set(hidden.value);
    if (!next.delete(name)) next.add(name);
    hidden.value = next;
}
const rows = computed(() =>
    hidden.value.size ? props.trace.rows.filter((r) => !hidden.value.has(opFamily(r))) : props.trace.rows,
);

// A time scale over the waterfall: five ticks from the start of the trace.
const ticks = computed(() =>
    [0, 0.25, 0.5, 0.75, 1].map((f) => ({ at: `${f * 100}%`, label: duration(f * props.trace.duration_ms) })),
);

const fields = computed(() => {
    const r = selected.value;
    if (!r) return [];
    return [
        { key: 'project', value: projectOf(r.project_id)?.name ?? '' },
        { key: 'duration', value: duration(r.duration_ms) },
        { key: 'self time', value: duration(r.self_ms) },
        { key: 'starts at', value: `+${duration(r.offset_ms)}` },
        { key: 'status', value: r.status || '—' },
        { key: 'HTTP status', value: r.http_status == null ? '—' : String(r.http_status) },
        ...(r.cache_hit == null ? [] : [{ key: 'cache hit', value: r.cache_hit ? 'yes' : 'no' }]),
    ];
});
</script>

<template>
    <Head :title="`Trace ${trace.trace_id.slice(0, 8)}`" />
    <div>
        <BackLink v-if="back" :href="back.url" :label="back.label" />
        <h1 class="text-2xl font-semibold tracking-tight">Trace</h1>
        <p class="mt-1 text-sm text-muted-foreground">
            <span class="font-mono">{{ trace.trace_id }}</span>, started {{ absolute(trace.start) }}
        </p>
    </div>
    <StatTiles :items="tiles" />
    <RequestSummary v-if="request" :transaction="request" :rows="trace.rows" />

    <p
        v-if="trace.spans_dropped || trace.missing"
        class="flex items-start gap-2 rounded-lg border border-data-warn/30 bg-data-warn/10 px-3 py-2 text-sm"
    >
        <TriangleAlert class="mt-0.5 size-4 shrink-0 text-data-warn" />
        <span>
            <template v-if="trace.spans_dropped"
                >{{ trace.spans_dropped.toLocaleString('en') }} spans were dropped before storing (past 1,000 per
                transaction).
            </template>
            <template v-if="trace.missing"
                >{{ trace.missing.toLocaleString('en') }} spans are not drawn (past 2,000 rows).</template
            >
        </span>
    </p>

    <div
        role="tablist"
        aria-label="Trace views"
        class="flex w-fit items-center gap-0.5 rounded-md border bg-card p-0.5"
    >
        <button
            v-for="v in ['waterfall', 'logs'] as const"
            :key="v"
            type="button"
            role="tab"
            :aria-selected="view === v"
            class="rounded px-3 py-1 text-sm capitalize"
            :class="view === v ? 'bg-secondary font-medium' : 'text-muted-foreground hover:text-foreground'"
            @click="view = v"
        >
            {{ v }}<template v-if="v === 'logs'"> ({{ logs.length }}{{ logs.length === 500 ? '+' : '' }})</template>
        </button>
    </div>

    <LogList v-if="view === 'logs'" :logs="logs">
        <template #empty>No logs in this trace.</template>
    </LogList>

    <section v-else aria-label="Waterfall" class="overflow-hidden rounded-xl border bg-card">
        <div class="flex flex-wrap items-center gap-x-4 gap-y-1 border-b px-4 py-2.5 text-xs text-muted-foreground">
            <button
                v-for="f in opFamilies"
                :key="f.name"
                type="button"
                class="inline-flex items-center gap-1.5 rounded px-1 py-0.5 hover:bg-muted hover:text-foreground"
                :class="{ 'line-through opacity-50': hidden.has(f.name) }"
                :aria-pressed="!hidden.has(f.name)"
                :title="hidden.has(f.name) ? `Show ${f.name}` : `Hide ${f.name}`"
                @click="toggleFamily(f.name)"
            >
                <span class="size-2 rounded-sm" :style="{ background: f.color }" />{{ f.name }}
            </button>
            <span class="ml-auto">Click a family to hide it; select a span for its details; × N rows expand.</span>
        </div>
        <div
            class="grid grid-cols-[minmax(0,5fr)_minmax(0,7fr)_5.5rem] border-b bg-muted/40 text-xs text-muted-foreground"
        >
            <span class="px-3 py-2 font-medium">Span</span>
            <div class="relative border-l border-border/60">
                <span
                    v-for="(t, i) in ticks"
                    :key="t.at"
                    class="absolute top-1/2 -translate-y-1/2 tabular-nums"
                    :class="
                        i === 0 ? 'pl-1.5' : i === ticks.length - 1 ? '-translate-x-full pr-1.5' : '-translate-x-1/2'
                    "
                    :style="{ left: t.at }"
                    >{{ t.label }}</span
                >
            </div>
            <span class="px-4 py-2 text-right font-medium">Duration</span>
        </div>
        <WaterfallRows
            :rows="rows"
            :total="total"
            :selected="selected?.id ?? ''"
            :log-counts="logCounts"
            @select="selected = $event"
        />
    </section>

    <Sheet v-model:open="open">
        <SheetContent class="w-full gap-0 overflow-y-auto sm:max-w-xl">
            <template v-if="selected">
                <SheetHeader class="border-b">
                    <SheetTitle class="flex items-center gap-2">
                        <span class="size-2.5 rounded-sm" :style="{ background: opColor(selected) }" />
                        {{ selected.kind === 'transaction' ? 'Transaction' : 'Span' }}: {{ selected.op }}
                    </SheetTitle>
                    <SheetDescription
                        >{{ duration(selected.duration_ms) }}, starting {{ duration(selected.offset_ms) }} into the
                        trace</SheetDescription
                    >
                </SheetHeader>
                <div class="flex flex-col gap-5 p-4">
                    <div v-if="selected.description" class="rounded-lg border bg-muted/40 p-3">
                        <SqlBlock :text="selected.description" />
                    </div>
                    <PairsTable :pairs="fields" />
                    <div class="flex flex-wrap gap-2">
                        <Button
                            v-if="selected.kind === 'span' && isQuery(selected.op) && projectOf(selected.project_id)"
                            variant="secondary"
                            size="sm"
                            :href="`${projectBase(selected.project_id)}/queries/${selected.group_hash}`"
                            >Query details</Button
                        >
                        <Button
                            v-if="selected.op === 'http.client' && projectOf(selected.project_id)"
                            variant="secondary"
                            size="sm"
                            :href="`${projectBase(selected.project_id)}/outgoing-http`"
                            >Outgoing HTTP</Button
                        >
                    </div>
                    <section v-if="selected.errors.length">
                        <h3 class="mb-2 text-sm font-semibold">Errors</h3>
                        <ul class="flex flex-col gap-1.5 text-sm">
                            <li v-for="e in selected.errors" :key="e.event_id" class="flex items-start gap-2">
                                <span class="mt-1.5 size-1.5 shrink-0 rounded-full bg-data-error" />
                                <Link
                                    v-if="e.issue_id && projectOf(e.project_id)"
                                    :href="`${projectBase(e.project_id)}/issues/${e.issue_id}/events/${e.event_id}`"
                                    class="hover:underline"
                                    >{{ e.title }}</Link
                                >
                                <span v-else>{{ e.title }}</span>
                            </li>
                        </ul>
                    </section>
                    <template v-if="transaction">
                        <PairsTable
                            :pairs="[
                                { key: 'name', value: transaction.name },
                                { key: 'environment', value: transaction.environment || '(none)' },
                                { key: 'release', value: transaction.release || '—' },
                                { key: 'sdk', value: transaction.sdk || '—' },
                                { key: 'started', value: absolute(transaction.ts) },
                            ]"
                        />
                        <PayloadDetails :details="transaction" />
                    </template>
                </div>
            </template>
        </SheetContent>
    </Sheet>
</template>
