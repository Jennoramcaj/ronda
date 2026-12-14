<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import BackLink from '@/components/BackLink.vue';
import ChartPanel from '@/components/ChartPanel.vue';
import DataTable from '@/components/DataTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import StatTiles from '@/components/StatTiles.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import { usePerformance } from '@/composables/usePerformance';
import { levelTones } from '@/types/issues';
import { count, type PerformanceFilters, type Range } from '@/types/performance';
import { crashFree, type ReleaseIssue, type SessionPoint, type SessionStats } from '@/types/releases';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    release: string;
    stats: SessionStats;
    series: SessionPoint[];
    born: ReleaseIssue[];
    regressed: ReleaseIssue[];
}>();

const { base, link } = usePerformance(props);
const times = computed(() => props.series.map((p) => p.t));
const healthy = (s: SessionStats) => Math.max(0, s.started - s.crashed - s.abnormal - s.unhandled - s.errored);

const tiles = computed(() => [
    { label: 'Sessions', value: count(props.stats.started) },
    {
        label: 'Crash-free sessions',
        value: crashFree(props.stats.crash_free_sessions),
        tone: props.stats.crashed > 0 ? ('error' as const) : undefined,
    },
    { label: 'Crash-free users', value: crashFree(props.stats.crash_free_users) },
    { label: 'Users', value: count(props.stats.users) },
    { label: 'Crashed', value: count(props.stats.crashed) },
    { label: 'With errors', value: count(props.stats.errored) },
]);
</script>

<template>
    <Head :title="`${release} · ${project.name}`" />
    <PageHeader :title="release">
        <template #above><BackLink :href="link('/releases')" label="All releases" /></template>
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <StatTiles :items="tiles" />
    <ChartPanel
        label="Sessions"
        :value="count(stats.started)"
        :legend="[
            { label: 'Healthy', value: count(healthy(stats)), color: 'var(--data-muted)' },
            { label: 'Errored', value: count(stats.errored), color: 'var(--data-warn)' },
            { label: 'Crashed', value: count(stats.crashed), color: 'var(--data-error)' },
            { label: 'Abnormal', value: count(stats.abnormal + stats.unhandled), color: 'var(--data-info)' },
        ]"
        :times="times"
        :step="range.step"
        unit="count"
        total
        :series="[
            { name: 'Healthy', values: series.map(healthy), color: 'var(--data-muted)', stack: 's' },
            { name: 'Errored', values: series.map((p) => p.errored), color: 'var(--data-warn)', stack: 's' },
            { name: 'Crashed', values: series.map((p) => p.crashed), color: 'var(--data-error)', stack: 's' },
            {
                name: 'Abnormal',
                values: series.map((p) => p.abnormal + p.unhandled),
                color: 'var(--data-info)',
                stack: 's',
            },
        ]"
    />
    <p class="-mt-2 text-xs text-muted-foreground">
        Sessions by the bucket they started, ended or errored in. Crash-free = 1 − crashed / started; abnormal and
        unhandled sessions are not crashes.
    </p>

    <section
        v-for="list in [
            { title: 'New issues', issues: born, empty: 'No issue was born in this release.' },
            { title: 'Regressed in this release', issues: regressed, empty: 'No issue regressed in this release.' },
        ]"
        :key="list.title"
        class="flex flex-col gap-2"
    >
        <h2 class="text-base font-semibold">{{ list.title }}</h2>
        <DataTable :columns="['Issue', 'Events', 'First seen', 'Status']">
            <tr v-for="i in list.issues" :key="i.issue_id">
                <td class="max-w-0 min-w-64 px-4 py-2">
                    <Link :href="`${base}/issues/${i.issue_id}`" class="flex items-center gap-2 hover:underline">
                        <Badge :tone="levelTones[i.level] ?? 'gray'">{{ i.level }}</Badge>
                        <span class="truncate">{{ i.title }}</span>
                    </Link>
                </td>
                <td class="px-4 py-2 tabular-nums">{{ count(i.times_seen) }}</td>
                <td class="px-4 py-2 text-xs whitespace-nowrap"><RelativeTime :at="i.first_seen" /></td>
                <td class="px-4 py-2">{{ i.status }}</td>
            </tr>
            <tr v-if="!list.issues.length">
                <td colspan="4" class="px-4 py-6 text-center text-sm text-muted-foreground">{{ list.empty }}</td>
            </tr>
        </DataTable>
    </section>
</template>
