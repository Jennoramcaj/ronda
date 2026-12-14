<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { Tag } from '@lucide/vue';

import EmptyState from '@/components/EmptyState.vue';
import MetricTable from '@/components/MetricTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SearchField from '@/components/SearchField.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import { usePerformance } from '@/composables/usePerformance';
import { count, percent, type PerformanceFilters, type Range } from '@/types/performance';
import { crashFree, type ReleaseRow } from '@/types/releases';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    releases: ReleaseRow[];
}>();

const { link } = usePerformance(props);
const detail = (r: ReleaseRow) => link('/releases/release', { name: r.release });

const columns = [
    { label: 'Release', sort: 'release' },
    { label: 'First seen', sort: 'first_seen' },
    { label: 'Last seen', sort: 'last_seen' },
    { label: 'Sessions', sort: 'sessions', numeric: true },
    { label: 'Adoption', sort: 'adoption', numeric: true },
    { label: 'Crash-free sessions', sort: 'crash_free', numeric: true },
    { label: 'Crash-free users', sort: 'users', numeric: true },
    { label: 'New issues', sort: 'issues', numeric: true },
];
</script>

<template>
    <Head :title="`Releases · ${project.name}`" />
    <PageHeader title="Releases">
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <EmptyState
        v-if="!releases.length && !filters.query"
        title="No releases in this period"
        description="Releases come from the SDKs' sessions (release health) and from the release of the issues."
    />

    <template v-else>
        <div class="flex flex-wrap items-center justify-between gap-3">
            <h2 class="flex items-center gap-2 text-lg font-semibold">
                <Tag class="size-4 text-muted-foreground" />
                {{ releases.length }}{{ releases.length === 100 ? '+' : '' }} Releases
            </h2>
            <SearchField :query="filters.query" placeholder="Search releases" />
        </div>
        <MetricTable :columns="columns" :sort="filters.sort" default-sort="last_seen">
            <tr v-for="r in releases" :key="r.release">
                <td class="max-w-0 min-w-56 px-4 py-2.5">
                    <Link
                        :href="detail(r)"
                        class="block truncate font-mono text-[13px] hover:underline"
                        :title="r.release"
                        >{{ r.release }}</Link
                    >
                </td>
                <td class="px-4 py-2.5 text-xs whitespace-nowrap">
                    <RelativeTime v-if="r.first_seen" :at="r.first_seen" /><span v-else>—</span>
                </td>
                <td class="px-4 py-2.5 text-xs whitespace-nowrap">
                    <RelativeTime v-if="r.last_seen" :at="r.last_seen" /><span v-else>—</span>
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(r.started) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">
                    {{ r.adoption === null ? '—' : percent(r.adoption) }}
                </td>
                <td
                    class="px-4 py-2.5 text-right tabular-nums"
                    :class="{ 'text-data-error': r.crash_free_sessions !== null && r.crash_free_sessions < 0.99 }"
                >
                    {{ crashFree(r.crash_free_sessions) }}
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ crashFree(r.crash_free_users) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(r.new_issues) }}</td>
            </tr>
            <tr v-if="!releases.length">
                <td colspan="8" class="px-4 py-8 text-center text-sm text-muted-foreground">No releases match.</td>
            </tr>
        </MetricTable>
    </template>
</template>
