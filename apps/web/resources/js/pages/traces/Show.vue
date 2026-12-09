<script setup lang="ts">
import { Head, Link, usePage } from '@inertiajs/vue3';
import { computed, ref } from 'vue';

import Card from '@/components/Card.vue';
import PairsTable from '@/components/PairsTable.vue';
import PayloadDetails from '@/components/PayloadDetails.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import StatTiles from '@/components/StatTiles.vue';
import WaterfallRows from '@/components/WaterfallRows.vue';
import { absolute } from '@/lib/time';
import { duration, type TraceView, type WaterfallRow } from '@/types/performance';

const props = defineProps<{ trace: TraceView }>();

const org = usePage().props.organization!;
const total = computed(() => Math.max(props.trace.duration_ms, 0.001));
const selected = ref<WaterfallRow | null>(null);
const transaction = computed(() =>
    selected.value?.kind === 'transaction'
        ? props.trace.transactions.find((t) => t.id === selected.value!.id)
        : undefined,
);

const projectOf = (id: number) => props.trace.projects.find((p) => p.id === id);
const projectBase = (id: number) => `/orgs/${org.slug}/projects/${projectOf(id)?.slug}`;
const isQuery = (op: string) => (op === 'db' || op.startsWith('db.')) && op !== 'db.transaction';

const tiles = computed(() => [
    { label: 'Duration', value: duration(props.trace.duration_ms) },
    { label: 'Projects', value: props.trace.projects.map((p) => p.name).join(', ') },
    { label: 'Spans', value: props.trace.spans.toLocaleString('en') },
    { label: 'Errors', value: String(props.trace.errors) },
]);

const fields = computed(() => {
    const r = selected.value;
    if (!r) return [];
    return [
        { key: 'op', value: r.op },
        { key: 'project', value: projectOf(r.project_id)?.name ?? '' },
        { key: 'duration', value: duration(r.duration_ms) },
        { key: 'self time', value: duration(r.self_ms) },
        { key: 'starts at', value: `+${duration(r.offset_ms)}` },
        { key: 'status', value: r.status || '—' },
        { key: 'HTTP status', value: r.http_status == null ? '—' : String(r.http_status) },
        { key: 'cache hit', value: r.cache_hit == null ? '—' : r.cache_hit ? 'yes' : 'no' },
    ];
});
</script>

<template>
    <Head :title="`Trace ${trace.trace_id.slice(0, 8)}`" />
    <div class="flex flex-col gap-1">
        <h1 class="text-xl font-semibold">Trace</h1>
        <p class="font-mono text-sm text-gray-600 dark:text-gray-400">
            {{ trace.trace_id }} · {{ absolute(trace.start) }}
        </p>
    </div>
    <StatTiles :items="tiles" />

    <p
        v-if="trace.spans_dropped || trace.missing"
        class="rounded-md bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-200"
    >
        <template v-if="trace.spans_dropped"
            >{{ trace.spans_dropped.toLocaleString('en') }} spans were dropped before storing (past 1,000 per
            transaction).
        </template>
        <template v-if="trace.missing"
            >{{ trace.missing.toLocaleString('en') }} spans are not drawn (past 2,000 rows).</template
        >
    </p>

    <section
        aria-label="Waterfall"
        class="overflow-hidden rounded-lg border border-gray-200 bg-white dark:border-gray-800 dark:bg-gray-950"
    >
        <div
            class="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_5rem] gap-2 border-b border-gray-200 bg-gray-50 px-1 py-2 text-xs text-gray-600 uppercase dark:border-gray-800 dark:bg-gray-900 dark:text-gray-400"
        >
            <span>Span</span>
            <span class="flex justify-between"><span>0</span><span>{{ duration(trace.duration_ms) }}</span></span>
            <span class="pr-2 text-right">Duration</span>
        </div>
        <WaterfallRows :rows="trace.rows" :total="total" :selected="selected?.id ?? ''" @select="selected = $event" />
    </section>

    <Card v-if="selected" :title="selected.kind === 'transaction' ? 'Transaction' : 'Span'">
        <SqlBlock :text="selected.description" class="mb-4" />
        <PairsTable :pairs="fields" />
        <p class="mt-3 flex gap-4 text-sm">
            <Link
                v-if="selected.kind === 'span' && isQuery(selected.op) && projectOf(selected.project_id)"
                :href="`${projectBase(selected.project_id)}/queries/${selected.group_hash}`"
                class="underline"
                >Query details</Link
            >
            <Link
                v-if="selected.op === 'http.client' && projectOf(selected.project_id)"
                :href="`${projectBase(selected.project_id)}/outgoing-http`"
                class="underline"
                >Outgoing HTTP</Link
            >
        </p>
        <ul v-if="selected.errors.length" class="mt-4 flex flex-col gap-1 text-sm">
            <li v-for="e in selected.errors" :key="e.event_id">
                <Link
                    v-if="e.issue_id && projectOf(e.project_id)"
                    :href="`${projectBase(e.project_id)}/issues/${e.issue_id}/events/${e.event_id}`"
                    class="text-red-700 underline dark:text-red-300"
                    >{{ e.title }}</Link
                >
                <span v-else class="text-red-700 dark:text-red-300">{{ e.title }}</span>
            </li>
        </ul>
    </Card>
    <template v-if="transaction">
        <Card title="Transaction details">
            <PairsTable
                :pairs="[
                    { key: 'name', value: transaction.name },
                    { key: 'environment', value: transaction.environment || '(none)' },
                    { key: 'release', value: transaction.release || '—' },
                    { key: 'sdk', value: transaction.sdk || '—' },
                    { key: 'started', value: absolute(transaction.ts) },
                ]"
            />
        </Card>
        <PayloadDetails :details="transaction" />
    </template>
</template>
