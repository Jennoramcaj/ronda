<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { ChevronRight } from '@lucide/vue';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import BackLink from '@/components/BackLink.vue';
import ChartPanel from '@/components/ChartPanel.vue';
import DataTable from '@/components/DataTable.vue';
import EmptyState from '@/components/EmptyState.vue';
import PageHeader from '@/components/PageHeader.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import StatTiles from '@/components/StatTiles.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import { usePerformance } from '@/composables/usePerformance';
import { type Job, type JobPoint, type JobRow, outcomeLabels, outcomeTones, type RecentJob } from '@/types/jobs';
import { levelTones } from '@/types/issues';
import { count, duration, percent, type PerformanceFilters, type Range } from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    job: Job;
    stats: JobRow;
    series: JobPoint[];
    recent: RecentJob[];
}>();

const { base, link, trace } = usePerformance(props);
const times = computed(() => props.series.map((p) => p.t));

const tiles = computed(() => [
    { label: 'Jobs', value: count(props.stats.jobs) },
    { label: 'Attempts', value: count(props.stats.attempts) },
    {
        label: 'Failed attempts',
        value: percent(props.stats.failure_rate),
        tone: props.stats.failed_attempts > 0 ? ('error' as const) : undefined,
    },
    { label: 'Median', value: duration(props.stats.p50) },
    { label: '95th percentile', value: duration(props.stats.p95) },
    { label: 'Wait in queue', value: duration(props.stats.latency) },
]);

// Each issue of a job once, from the traces of its attempts.
const issuesOf = (j: RecentJob) => [
    ...new Map(j.attempts.flatMap((a) => a.issues).map((i) => [i.issue_id, i])).values(),
];
</script>

<template>
    <Head :title="`${job.name} · ${project.name}`" />
    <PageHeader :title="job.name">
        <template #above><BackLink :href="link('/jobs')" label="All jobs" /></template>
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>
    <p class="-mt-2 text-sm text-muted-foreground">Queue <span class="font-mono">{{ job.queue || '(none)' }}</span></p>

    <EmptyState
        v-if="!stats.attempts"
        title="No attempts in this period"
        description="This job had no attempts in the period and environment you picked."
    />

    <template v-else>
        <StatTiles :items="tiles" />
        <div class="grid gap-4 xl:grid-cols-2">
            <ChartPanel
                label="Throughput"
                :value="count(stats.attempts)"
                :legend="[
                    { label: 'Jobs', value: count(stats.jobs), color: 'var(--data-info)' },
                    { label: 'Attempts', value: count(stats.attempts), color: 'var(--data-muted)' },
                ]"
                :times="times"
                :step="range.step"
                unit="count"
                :series="[
                    { name: 'Attempts', values: series.map((p) => p.attempts), color: 'var(--data-muted)' },
                    { name: 'Jobs', values: series.map((p) => p.jobs), color: 'var(--data-info)', type: 'line' },
                ]"
            />
            <ChartPanel
                label="Failed attempts"
                :value="count(stats.failed_attempts)"
                :legend="[{ label: 'Rate', value: percent(stats.failure_rate), color: 'var(--data-error)' }]"
                :times="times"
                :step="range.step"
                unit="count"
                :series="[{ name: 'Failed', values: series.map((p) => p.failed_attempts), color: 'var(--data-error)' }]"
            />
            <ChartPanel
                label="Duration · p50 – p95"
                :value="`${duration(stats.p50)} – ${duration(stats.p95)}`"
                :legend="[
                    { label: 'p50', value: duration(stats.p50), color: 'var(--data-muted)' },
                    { label: 'p95', value: duration(stats.p95), color: 'var(--data-p95)' },
                ]"
                :times="times"
                :step="range.step"
                unit="ms"
                :series="[
                    { name: 'p50', values: series.map((p) => p.p50), color: 'var(--data-muted)', type: 'line' },
                    {
                        name: 'p95',
                        values: series.map((p) => p.p95),
                        color: 'var(--data-p95)',
                        type: 'line',
                        area: true,
                    },
                ]"
            />
            <ChartPanel
                label="Wait in queue · first attempts"
                :value="duration(stats.latency)"
                :legend="[]"
                :times="times"
                :step="range.step"
                unit="ms"
                :series="[
                    {
                        name: 'Avg',
                        values: series.map((p) => p.latency),
                        color: 'var(--data-info)',
                        type: 'line',
                        area: true,
                    },
                ]"
            />
        </div>

        <section class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">Latest jobs</h2>
            <p class="text-xs text-muted-foreground">
                The last 50 jobs of the last day, by message id, with their earlier attempts. A released attempt ended
                ok and the job ran again; an attempt not reported, between two others, never sent its transaction (a
                worker timeout or crash). Earlier attempts not found are older than the retention, or never reported.
            </p>
            <DataTable :columns="['Started', 'Outcome', 'Attempts', 'Errors', 'Environment']">
                <tr v-for="j in recent" :key="j.message_id">
                    <td class="px-4 py-2 align-top text-xs whitespace-nowrap">
                        <RelativeTime :at="j.started" />
                        <div class="font-mono text-muted-foreground" :title="j.message_id">
                            {{ j.message_id.slice(0, 8) }}
                        </div>
                    </td>
                    <td class="px-4 py-2 align-top">
                        <Badge :tone="outcomeTones[j.outcome]">{{ j.outcome }}</Badge>
                    </td>
                    <td class="px-4 py-2 align-top">
                        <ol class="flex flex-wrap items-center gap-1" :aria-label="`Attempts of ${j.message_id}`">
                            <li v-if="j.earlier_not_found" class="flex items-center gap-1">
                                <Badge tone="gray"
                                    >{{ j.earlier_not_found }} earlier
                                    {{ j.earlier_not_found === 1 ? 'attempt' : 'attempts' }} not found</Badge
                                >
                                <ChevronRight class="size-3 text-muted-foreground" aria-hidden="true" />
                            </li>
                            <li v-for="(a, i) in j.attempts" :key="a.retry_count" class="flex items-center gap-1">
                                <ChevronRight v-if="i" class="size-3 text-muted-foreground" aria-hidden="true" />
                                <Link
                                    v-if="a.trace_id && a.ts"
                                    :href="trace(a.trace_id, a.ts)"
                                    class="rounded-md hover:opacity-80"
                                    :title="`Attempt ${a.retry_count + 1}: ${outcomeLabels[a.outcome]}, ${duration(a.duration_ms)}. Open its trace.`"
                                >
                                    <Badge :tone="outcomeTones[a.outcome]"
                                        >#{{ a.retry_count + 1 }} {{ outcomeLabels[a.outcome] }}
                                        <span class="tabular-nums opacity-75">{{
                                            duration(a.duration_ms)
                                        }}</span></Badge
                                    >
                                </Link>
                                <Badge v-else :tone="outcomeTones[a.outcome]"
                                    >#{{ a.retry_count + 1 }} {{ outcomeLabels[a.outcome] }}</Badge
                                >
                            </li>
                        </ol>
                    </td>
                    <td class="max-w-0 min-w-56 px-4 py-2 align-top">
                        <Link
                            v-for="i in issuesOf(j)"
                            :key="i.issue_id"
                            :href="`${base}/issues/${i.issue_id}`"
                            class="flex items-center gap-2 hover:underline"
                        >
                            <Badge :tone="levelTones[i.level] ?? 'gray'">{{ i.level }}</Badge>
                            <span class="truncate">{{ i.title }}</span>
                        </Link>
                        <span v-if="!issuesOf(j).length" class="text-muted-foreground">—</span>
                    </td>
                    <td class="px-4 py-2 align-top">{{ j.environment || '(none)' }}</td>
                </tr>
                <tr v-if="!recent.length">
                    <td colspan="5" class="px-4 py-8 text-center text-sm text-muted-foreground">
                        No jobs in the last day of this period.
                    </td>
                </tr>
            </DataTable>
        </section>
    </template>
</template>
