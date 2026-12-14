<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { ArrowUpRight, UserRound } from '@lucide/vue';
import { computed } from 'vue';

import ChartPanel from '@/components/ChartPanel.vue';
import EmptyState from '@/components/EmptyState.vue';
import MetricTable from '@/components/MetricTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SearchField from '@/components/SearchField.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import { usePerformance } from '@/composables/usePerformance';
import { count, type PerformanceFilters, type Range, type UserPoint, type UserRow } from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    users: UserRow[];
    total: number;
    activity: UserPoint[];
}>();

const { link } = usePerformance(props);
const times = computed(() => props.activity.map((p) => p.t));
const authenticated = computed(() => props.activity.reduce((s, p) => s + p.authenticated, 0));
const guests = computed(() => props.activity.reduce((s, p) => s + p.guests, 0));

const columns = [
    { label: 'User' },
    { label: 'ID' },
    { label: 'Requests', sort: 'requests', numeric: true },
    { label: 'Exceptions', sort: 'exceptions', numeric: true },
    { label: 'Last seen', sort: 'last_seen', numeric: true },
    { label: '' },
];
</script>

<template>
    <Head :title="`Users · ${project.name}`" />
    <PageHeader title="Users">
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <EmptyState
        v-if="!total && !users.length && !filters.query"
        title="No signed-in users in this period"
        description="The SDK reports the signed-in user of each request with send_default_pii enabled (sentry-laravel: SENTRY_SEND_DEFAULT_PII=true)."
    />

    <template v-else>
        <div class="grid gap-4 xl:grid-cols-2">
            <ChartPanel
                label="Authenticated users"
                :value="count(total)"
                :legend="[]"
                :times="times"
                :step="range.step"
                unit="count"
                :series="[{ name: 'Users', values: activity.map((p) => p.users), color: 'var(--data-ok)' }]"
            />
            <ChartPanel
                label="Requests"
                :value="count(authenticated + guests)"
                :legend="[
                    { label: 'Authenticated', value: count(authenticated), color: 'var(--data-ok)' },
                    { label: 'Guest', value: count(guests), color: 'var(--primary)' },
                ]"
                :times="times"
                :step="range.step"
                unit="count"
                total
                :series="[
                    {
                        name: 'Authenticated',
                        values: activity.map((p) => p.authenticated),
                        color: 'var(--data-ok)',
                        stack: 'u',
                    },
                    { name: 'Guest', values: activity.map((p) => p.guests), color: 'var(--primary)', stack: 'u' },
                ]"
            />
        </div>

        <div class="mt-2 flex flex-wrap items-center justify-between gap-3">
            <h2 class="flex items-center gap-2 text-lg font-semibold">
                <UserRound class="size-4 text-muted-foreground" />
                {{ users.length }}{{ users.length === 200 ? '+' : '' }} Users
            </h2>
            <SearchField :query="filters.query" placeholder="Search by name, email or id" />
        </div>
        <MetricTable :columns="columns" :sort="filters.sort" default-sort="requests">
            <tr v-for="u in users" :key="u.id">
                <td class="max-w-0 min-w-64 px-4 py-2.5">
                    <span class="block truncate font-medium">{{ u.name || u.email || '—' }}</span>
                    <span v-if="u.name && u.email" class="block truncate text-xs text-muted-foreground">{{
                        u.email
                    }}</span>
                </td>
                <td class="px-4 py-2.5 font-mono text-xs text-muted-foreground">{{ u.id }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(u.requests) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums" :class="{ 'text-data-error': u.exceptions > 0 }">
                    {{ count(u.exceptions) }}
                </td>
                <td class="px-4 py-2.5 text-right text-xs whitespace-nowrap text-muted-foreground">
                    <RelativeTime :at="u.last_seen" />
                </td>
                <td class="w-10 px-2 py-2">
                    <Link
                        :href="link('/requests', { user: u.id })"
                        class="flex size-7 items-center justify-center rounded-md border text-muted-foreground hover:text-foreground"
                        :aria-label="`Requests of ${u.name || u.email || u.id}`"
                        ><ArrowUpRight class="size-3.5"
                    /></Link>
                </td>
            </tr>
            <tr v-if="!users.length">
                <td colspan="6" class="px-4 py-8 text-center text-sm text-muted-foreground">No users match.</td>
            </tr>
        </MetricTable>
    </template>
</template>
