<script setup lang="ts">
import { Head, Link, usePage } from '@inertiajs/vue3';
import { TriangleAlert } from '@lucide/vue';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import BackLink from '@/components/BackLink.vue';
import ChartPanel from '@/components/ChartPanel.vue';
import DataTable from '@/components/DataTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import { count, percent, type Range } from '@/types/performance';

interface UsageDrop {
    source: 'sdk' | 'server';
    category: string;
    reason: string;
    quantity: number;
}

const props = defineProps<{
    project: { name: string; slug: string };
    range: Range;
    usage: {
        categories: { category: string; accepted: number; dropped: number }[];
        drops: UsageDrop[];
        series: { t: string; accepted: number; dropped: number }[];
    };
    warnings: UsageDrop[];
}>();

const base = computed(() => `/orgs/${usePage().props.organization!.slug}/projects/${props.project.slug}`);

const categoryLabels: Record<string, string> = {
    error: 'Errors',
    transaction: 'Transactions',
    span: 'Spans',
    log_item: 'Logs',
    monitor: 'Check-ins',
    session: 'Sessions',
};
const label = (c: string) => categoryLabels[c] ?? c;

// What each of ingest's drops means; the SDKs' reasons are theirs, shown as they send them when the
// protocol knows them ("other" otherwise).
const serverReasons: Record<string, string> = {
    rate_limited: "over the project's per-minute limit for the category",
    too_old: 'timestamped more than a day before they arrived, after correcting the clock of the sending host',
    unsupported_item: 'item types Ronda does not store (sessions, profiles, replays…)',
    span_group_limit: "new span groups past the project's limit, stored in one group",
    monitor_limit: 'check-ins of new monitors past 1,000 per project',
    span_limit_or_invalid: 'spans past 1,000 per transaction, or invalid',
    log_limit_or_invalid: 'logs past 1,000 per item, or invalid',
    session_invalid: 'session items without a release or with an unknown status, or groups past 100 per item',
};
const warningText = (w: UsageDrop) =>
    w.reason === 'rate_limited'
        ? `Ingest dropped ${count(w.quantity)} ${label(w.category).toLowerCase()} in the last 24 hours over the project's per-minute limit: raise it in the settings, or send less (sampling).`
        : `Ingest dropped ${count(w.quantity)} ${label(w.category).toLowerCase()} in the last 24 hours timestamped more than a day before they arrived: check the clock of the sending host, or its offline queue.`;

const times = computed(() => props.usage.series.map((p) => p.t));
const total = (pick: (p: { accepted: number; dropped: number }) => number) =>
    props.usage.series.reduce((s, p) => s + pick(p), 0);
const periods = ['24h', '7d', '30d'];
</script>

<template>
    <Head :title="`Usage · ${project.name}`" />
    <PageHeader title="Usage" description="What this project's SDKs sent: stored, and dropped by the SDKs or by Ronda.">
        <template #above><BackLink :href="`${base}/settings`" label="Settings" /></template>
        <div role="group" aria-label="Period" class="flex h-9 items-center gap-0.5 rounded-md border bg-card p-0.5">
            <Link
                v-for="p in periods"
                :key="p"
                :href="`${base}/settings/usage?period=${p}`"
                preserve-scroll
                :aria-current="p === range.period ? 'true' : undefined"
                class="flex h-full items-center rounded px-2.5 font-mono text-xs uppercase transition-colors"
                :class="
                    p === range.period
                        ? 'bg-primary font-semibold text-primary-foreground'
                        : 'text-muted-foreground hover:bg-accent hover:text-foreground'
                "
                >{{ p }}</Link
            >
        </div>
    </PageHeader>

    <p
        v-for="w in warnings"
        :key="w.category + w.reason"
        role="alert"
        class="flex items-start gap-2 rounded-lg border border-data-warn/30 bg-data-warn/10 px-3 py-2 text-sm"
    >
        <TriangleAlert class="mt-0.5 size-4 shrink-0 text-data-warn" />
        {{ warningText(w) }}
    </p>

    <ChartPanel
        label="Items"
        :value="count(total((p) => p.accepted + p.dropped))"
        :legend="[
            { label: 'Stored', value: count(total((p) => p.accepted)), color: 'var(--data-muted)' },
            { label: 'Dropped', value: count(total((p) => p.dropped)), color: 'var(--data-error)' },
        ]"
        :times="times"
        :step="range.step"
        unit="count"
        total
        :series="[
            { name: 'Stored', values: usage.series.map((p) => p.accepted), color: 'var(--data-muted)', stack: 's' },
            { name: 'Dropped', values: usage.series.map((p) => p.dropped), color: 'var(--data-error)', stack: 's' },
        ]"
    />

    <DataTable :columns="['Category', 'Stored', 'Dropped', 'Dropped share']">
        <tr v-for="c in usage.categories" :key="c.category">
            <td class="px-4 py-2.5">{{ label(c.category) }}</td>
            <td class="px-4 py-2.5 tabular-nums">{{ count(c.accepted) }}</td>
            <td class="px-4 py-2.5 tabular-nums" :class="{ 'text-data-error': c.dropped }">{{ count(c.dropped) }}</td>
            <td class="px-4 py-2.5 tabular-nums">{{ percent(c.dropped / (c.accepted + c.dropped || 1)) }}</td>
        </tr>
    </DataTable>

    <section class="flex flex-col gap-2">
        <h2 class="text-base font-semibold">Dropped, by reason</h2>
        <p class="text-xs text-muted-foreground">
            SDK: what the SDKs report they dropped themselves (client reports). Ronda: what ingest dropped.
        </p>
        <DataTable :columns="['Source', 'Category', 'Reason', 'Items']">
            <tr v-for="d in usage.drops" :key="d.source + d.category + d.reason">
                <td class="px-4 py-2.5">
                    <Badge :tone="d.source === 'server' ? 'amber' : 'gray'">{{
                        d.source === 'server' ? 'Ronda' : 'SDK'
                    }}</Badge>
                </td>
                <td class="px-4 py-2.5">{{ label(d.category) }}</td>
                <td class="px-4 py-2.5">
                    <span class="font-mono text-xs">{{ d.reason }}</span>
                    <p v-if="d.source === 'server' && serverReasons[d.reason]" class="text-xs text-muted-foreground">
                        {{ serverReasons[d.reason] }}
                    </p>
                </td>
                <td class="px-4 py-2.5 tabular-nums">{{ count(d.quantity) }}</td>
            </tr>
            <tr v-if="!usage.drops.length">
                <td colspan="4" class="px-4 py-8 text-center text-sm text-muted-foreground">Nothing dropped.</td>
            </tr>
        </DataTable>
    </section>
</template>
