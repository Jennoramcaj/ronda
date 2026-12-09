<script setup lang="ts">
import { Head } from '@inertiajs/vue3';

import Card from '@/components/Card.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import MetricTable from '@/components/MetricTable.vue';
import ProjectNav from '@/components/ProjectNav.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import {
    count,
    duration,
    type Host,
    percent,
    type PerformanceFilters,
    type Range,
    type Tabs,
} from '@/types/performance';

defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    tabs: Tabs;
    environments: string[];
    hosts: Host[];
}>();

const columns = [
    { label: 'Host and endpoint' },
    { label: 'Calls', numeric: true },
    { label: 'Errors', numeric: true },
    { label: 'p95', numeric: true },
    { label: 'Total time', numeric: true },
];
const rate = (errors: number, calls: number) => (calls ? errors / calls : 0);
</script>

<template>
    <Head :title="`Outgoing HTTP · ${project.name}`" />
    <ProjectNav
        :project="project"
        :tabs="tabs"
        active="outgoing-http"
        :environment="filters.environment"
        :period="filters.period"
        :environments="environments"
    />

    <Card v-if="!hosts.length" title="No data in this period">
        <p class="text-sm text-gray-600 dark:text-gray-400">Try a longer period or another environment.</p>
    </Card>
    <template v-else>
        <p class="text-xs text-gray-500">An error is a 5xx response or, without a status code, a failed request.</p>
        <MetricTable :columns="columns">
            <template v-for="h in hosts" :key="h.host">
                <tr class="bg-gray-50 dark:bg-gray-900">
                    <td class="px-4 py-2 font-mono text-sm font-semibold">{{ h.host || '(no host)' }}</td>
                    <td class="px-4 py-2 text-right font-semibold tabular-nums">{{ count(h.count) }}</td>
                    <td
                        class="px-4 py-2 text-right tabular-nums"
                        :class="{ 'text-red-600 dark:text-red-400': h.errors > 0 }"
                    >
                        {{ percent(h.error_rate) }}
                    </td>
                    <td class="px-4 py-2 text-right"><DurationBadge :ms="h.p95" :slow="300" :very-slow="1000" /></td>
                    <td class="px-4 py-2 text-right tabular-nums">{{ duration(h.total_time) }}</td>
                </tr>
                <tr v-for="e in h.endpoints" :key="e.group_hash">
                    <td class="max-w-0 min-w-80 py-2 pr-4 pl-8"><SqlBlock :text="e.description" clamp /></td>
                    <td class="px-4 py-2 text-right tabular-nums">{{ count(e.count) }}</td>
                    <td
                        class="px-4 py-2 text-right tabular-nums"
                        :class="{ 'text-red-600 dark:text-red-400': e.errors > 0 }"
                    >
                        {{ percent(rate(e.errors, e.count)) }}
                    </td>
                    <td class="px-4 py-2 text-right"><DurationBadge :ms="e.p95" :slow="300" :very-slow="1000" /></td>
                    <td class="px-4 py-2 text-right tabular-nums">{{ duration(e.total_time) }}</td>
                </tr>
            </template>
        </MetricTable>
    </template>
</template>
