<script setup lang="ts">
import { Head } from '@inertiajs/vue3';
import { computed } from 'vue';

import Card from '@/components/Card.vue';
import MetricTable from '@/components/MetricTable.vue';
import ProjectNav from '@/components/ProjectNav.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import StatTiles from '@/components/StatTiles.vue';
import {
    type CacheKey,
    count,
    duration,
    percent,
    type PerformanceFilters,
    type Range,
    type Tabs,
} from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    tabs: Tabs;
    environments: string[];
    total: CacheKey;
    keys: CacheKey[];
}>();

const tiles = computed(() => [
    { label: 'Hit rate', value: percent(props.total.hit_rate) },
    { label: 'Reads', value: count(props.total.reads) },
    { label: 'Writes', value: count(props.total.writes) },
    { label: 'Deletes', value: count(props.total.deletes) },
    { label: 'Total time', value: duration(props.total.total_time) },
]);

const columns = [
    { label: 'Key' },
    { label: 'Hit rate', sort: 'hit_rate', numeric: true },
    { label: 'Reads', sort: 'reads', numeric: true },
    { label: 'Writes', sort: 'writes', numeric: true },
    { label: 'Deletes', numeric: true },
    { label: 'Total time', sort: 'total_time', numeric: true },
];

const tone = (rate: number | null) =>
    rate == null
        ? ''
        : rate < 0.5
          ? 'text-red-600 dark:text-red-400'
          : rate < 0.8
            ? 'text-amber-600 dark:text-amber-400'
            : '';
</script>

<template>
    <Head :title="`Cache · ${project.name}`" />
    <ProjectNav
        :project="project"
        :tabs="tabs"
        active="cache"
        :environment="filters.environment"
        :period="filters.period"
        :environments="environments"
    />

    <Card v-if="!keys.length" title="No data in this period">
        <p class="text-sm text-gray-600 dark:text-gray-400">Try a longer period or another environment.</p>
    </Card>
    <template v-else>
        <StatTiles :items="tiles" />
        <p class="text-xs text-gray-500">
            Keys with their ids replaced, every operation on a key together; the lowest hit rate first. Reads are
            cache.get, writes cache.put, deletes cache.remove and cache.flush.
        </p>
        <MetricTable :columns="columns" :sort="filters.sort" default-sort="hit_rate">
            <tr v-for="k in keys" :key="k.key">
                <td class="max-w-0 min-w-80 px-4 py-2"><SqlBlock :text="k.key" clamp /></td>
                <td class="px-4 py-2 text-right tabular-nums" :class="tone(k.hit_rate)">{{ percent(k.hit_rate) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ count(k.reads) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ count(k.writes) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ count(k.deletes) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ duration(k.total_time) }}</td>
            </tr>
        </MetricTable>
    </template>
</template>
