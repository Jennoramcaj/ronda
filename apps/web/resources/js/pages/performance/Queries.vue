<script setup lang="ts">
import { Head } from '@inertiajs/vue3';
import { Database } from '@lucide/vue';
import { computed } from 'vue';

import ChartPanel from '@/components/ChartPanel.vue';
import EmptyState from '@/components/EmptyState.vue';
import PageHeader from '@/components/PageHeader.vue';
import SearchField from '@/components/SearchField.vue';
import SpanGroupTable from '@/components/SpanGroupTable.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import { usePerformance } from '@/composables/usePerformance';
import {
    count,
    duration,
    type PerformanceFilters,
    type Range,
    type SpanGroup,
    type StatPoint,
    type Stats,
} from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    overview: Stats;
    series: StatPoint[];
    queries: SpanGroup[];
    connections: string[];
}>();

const { link } = usePerformance(props);
const times = computed(() => props.series.map((p) => p.t));
</script>

<template>
    <Head :title="`Queries · ${project.name}`" />
    <PageHeader title="Queries">
        <ViewFilters
            :environment="filters.environment"
            :period="filters.period"
            :environments="environments"
            :connection="filters.connection"
            :connections="connections"
        />
    </PageHeader>

    <EmptyState
        v-if="!overview.count"
        title="No queries in this period"
        :description="
            filters.connection
                ? `No queries of ${filters.connection}: try another connection or a longer period.`
                : 'Try a longer period or another environment.'
        "
    />
    <template v-else>
        <div class="grid gap-4 xl:grid-cols-2">
            <ChartPanel
                label="Calls"
                :value="count(overview.count)"
                :legend="[]"
                :times="times"
                :step="range.step"
                unit="count"
                :series="[{ name: 'Calls', values: series.map((p) => p.count), color: 'var(--data-muted)' }]"
            />
            <ChartPanel
                label="Duration · p50 – p99"
                :value="`${duration(overview.p50)} – ${duration(overview.p99)}`"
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
                <Database class="size-4 text-muted-foreground" />
                {{ queries.length }}{{ queries.length === 100 ? '+' : '' }} Queries
            </h2>
            <SearchField :query="filters.query" placeholder="Search queries" />
        </div>
        <SpanGroupTable
            v-if="queries.length"
            label="Query"
            :groups="queries"
            :sort="filters.sort"
            default-sort="calls"
            sortable
            queries
            show-routes
            :href="(g) => link(`/queries/${g.group_hash}`)"
        />
        <p v-else class="rounded-xl border bg-card px-4 py-8 text-center text-sm text-muted-foreground">
            No queries match.
        </p>
    </template>
</template>
