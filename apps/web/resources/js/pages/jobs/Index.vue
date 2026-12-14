<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { ArrowUpRight, Layers, TriangleAlert } from '@lucide/vue';
import { computed } from 'vue';

import ChartPanel from '@/components/ChartPanel.vue';
import EmptyState from '@/components/EmptyState.vue';
import MetricTable from '@/components/MetricTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import SearchField from '@/components/SearchField.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import { usePerformance } from '@/composables/usePerformance';
import type { JobRow } from '@/types/jobs';
import { count, duration, percent, type JobStats, type PerformanceFilters, type Range } from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    jobs: JobRow[];
    overview: JobStats;
    series: JobStats[];
}>();

const { link } = usePerformance(props);
const times = computed(() => props.series.map((p) => p.t));
const detail = (j: JobRow) => link('/jobs/job', { name: j.name, queue: j.queue });

const columns = [
    { label: 'Job', sort: 'name' },
    { label: 'Queue', sort: 'queue' },
    { label: 'Jobs', sort: 'jobs', numeric: true },
    { label: 'Attempts', sort: 'attempts', numeric: true },
    { label: 'Failed attempts', sort: 'failed', numeric: true },
    { label: 'p50', sort: 'p50', numeric: true },
    { label: 'p95', sort: 'p95', numeric: true },
    { label: 'Wait in queue', sort: 'latency', numeric: true },
    { label: '' },
];
</script>

<template>
    <Head :title="`Jobs · ${project.name}`" />
    <PageHeader title="Jobs">
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <EmptyState
        v-if="!overview.attempts && !filters.query"
        title="No jobs in this period"
        description="Try a longer period or another environment."
    />

    <template v-else>
        <div class="grid gap-4 xl:grid-cols-2">
            <ChartPanel
                label="Attempts"
                :value="count(overview.attempts)"
                :legend="[
                    { label: 'Jobs', value: count(overview.jobs), color: 'var(--data-info)' },
                    { label: 'Failed', value: count(overview.failed), color: 'var(--data-error)' },
                ]"
                :times="times"
                :step="range.step"
                unit="count"
                total
                :series="[
                    {
                        name: 'Processed',
                        values: series.map((p) => p.attempts - p.failed),
                        color: 'var(--data-muted)',
                        stack: 's',
                    },
                    { name: 'Failed', values: series.map((p) => p.failed), color: 'var(--data-error)', stack: 's' },
                ]"
            />
            <ChartPanel
                label="Attempt duration"
                :value="duration(overview.avg)"
                :legend="[
                    { label: 'Avg', value: duration(overview.avg), color: 'var(--data-muted)' },
                    { label: 'p95', value: duration(overview.p95), color: 'var(--data-p95)' },
                ]"
                :times="times"
                :step="range.step"
                unit="ms"
                :series="[
                    { name: 'Avg', values: series.map((p) => p.avg), color: 'var(--data-muted)', type: 'line' },
                    {
                        name: 'p95',
                        values: series.map((p) => p.p95),
                        color: 'var(--data-p95)',
                        type: 'line',
                        area: true,
                    },
                ]"
            />
        </div>

        <div class="mt-2 flex flex-wrap items-center justify-between gap-3">
            <h2 class="flex items-center gap-2 text-lg font-semibold">
                <Layers class="size-4 text-muted-foreground" />
                {{ jobs.length }}{{ jobs.length === 100 ? '+' : '' }} Jobs
            </h2>
            <SearchField :query="filters.query" placeholder="Search jobs and queues" />
        </div>
        <MetricTable :columns="columns" :sort="filters.sort" default-sort="jobs">
            <tr v-for="j in jobs" :key="j.name + ' ' + j.queue">
                <td class="max-w-0 min-w-72 px-4 py-2.5">
                    <Link :href="detail(j)" class="flex items-center gap-2 font-mono text-[13px] hover:underline">
                        <Layers class="size-3.5 shrink-0 text-muted-foreground" />
                        <span class="truncate" :title="j.name">{{ j.name }}</span>
                    </Link>
                </td>
                <td class="px-4 py-2.5 font-mono text-xs">{{ j.queue || '—' }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(j.jobs) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(j.attempts) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">
                    <span v-if="j.failed_attempts" class="inline-flex items-center gap-1 text-data-error">
                        <TriangleAlert class="size-3.5" />{{ percent(j.failure_rate) }}
                    </span>
                    <span v-else class="text-muted-foreground">0%</span>
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(j.p50) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(j.p95) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(j.latency) }}</td>
                <td class="w-10 px-2 py-2.5">
                    <Link
                        :href="detail(j)"
                        class="flex size-7 items-center justify-center rounded-md border text-muted-foreground hover:text-foreground"
                        :aria-label="`Open ${j.name}`"
                        ><ArrowUpRight class="size-3.5"
                    /></Link>
                </td>
            </tr>
            <tr v-if="!jobs.length">
                <td colspan="9" class="px-4 py-8 text-center text-sm text-muted-foreground">No jobs match.</td>
            </tr>
        </MetricTable>
    </template>
</template>
