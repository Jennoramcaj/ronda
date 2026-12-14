<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { Activity, AppWindow, UserRound } from '@lucide/vue';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import ChartPanel from '@/components/ChartPanel.vue';
import InsightCard from '@/components/InsightCard.vue';
import MethodTag from '@/components/MethodTag.vue';
import PageHeader from '@/components/PageHeader.vue';
import PanelGroup from '@/components/PanelGroup.vue';
import RequestCharts from '@/components/RequestCharts.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import { usePerformance } from '@/composables/usePerformance';
import { levelTones } from '@/types/issues';
import {
    count,
    duration,
    type JobStats,
    type PerformanceFilters,
    type Range,
    type RouteRow,
    type StatPoint,
    type Stats,
    type TopIssue,
    type UserPoint,
    type UserRow,
    userLabel,
} from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    overview: Stats;
    series: StatPoint[];
    routes: RouteRow[];
    issues: TopIssue[];
    jobs: JobStats;
    job_series: JobStats[];
    active_users: UserRow[];
    impacted_users: UserRow[];
    user_activity: UserPoint[];
    users: number;
}>();

const { base, link } = usePerformance(props);

const period = computed(
    () =>
        ({
            '1h': 'the last hour',
            '6h': 'the last 6 hours',
            '24h': 'the last 24 hours',
            '7d': 'the last 7 days',
            '30d': 'the last 30 days',
        })[props.filters.period] ?? 'this period',
);

const jobTimes = computed(() => props.job_series.map((p) => p.t));
const userTimes = computed(() => props.user_activity.map((p) => p.t));
const authenticated = computed(() => props.user_activity.reduce((s, p) => s + p.authenticated, 0));
const guests = computed(() => props.user_activity.reduce((s, p) => s + p.guests, 0));
</script>

<template>
    <Head :title="`Dashboard · ${project.name}`" />
    <PageHeader title="Dashboard">
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <PanelGroup title="Activity" :icon="Activity" :href="link('/requests')" link-label="Requests">
        <RequestCharts :series="series" :stats="overview" :step="range.step" />
    </PanelGroup>

    <PanelGroup title="Application" :icon="AppWindow">
        <div class="grid gap-2 lg:grid-cols-3">
            <InsightCard
                tag="Exceptions"
                :title="
                    issues.length ? `Most frequent exceptions in ${period}.` : `No exceptions reported in ${period}.`
                "
                :empty="!issues.length"
            >
                <Link
                    v-for="issue in issues"
                    :key="issue.issue_id"
                    :href="`${base}/issues/${issue.issue_id}`"
                    class="flex items-center gap-3 rounded-lg border px-3 py-2.5 hover:bg-muted/40"
                >
                    <Badge :tone="levelTones[issue.level] ?? 'gray'">{{ issue.level }}</Badge>
                    <span class="min-w-0 flex-1">
                        <span class="block truncate text-sm font-medium">{{ issue.title }}</span>
                        <span v-if="issue.users" class="text-xs text-muted-foreground"
                            >{{ count(issue.users) }} {{ issue.users === 1 ? 'user' : 'users' }}</span
                        >
                    </span>
                    <span class="text-sm tabular-nums">{{ count(issue.events) }}</span>
                </Link>
            </InsightCard>

            <InsightCard
                tag="Routes"
                :title="routes.length ? `Slowest routes in ${period}, by p95.` : `No requests in ${period}.`"
                :empty="!routes.length"
            >
                <Link
                    v-for="r in routes"
                    :key="r.method + ' ' + r.name"
                    :href="link('/requests/route', { method: r.method, name: r.name })"
                    class="flex items-center gap-3 rounded-lg border px-3 py-2.5 hover:bg-muted/40"
                >
                    <MethodTag :method="r.method" class="w-14 shrink-0" />
                    <span class="min-w-0 flex-1 truncate font-mono text-[13px]" :title="r.name">{{ r.name }}</span>
                    <span class="text-sm tabular-nums">{{ duration(r.p95) }}</span>
                </Link>
            </InsightCard>

            <InsightCard v-if="!jobs.attempts" tag="Jobs" :title="`No queued jobs in ${period}.`" empty />
            <div v-else class="flex min-w-0 flex-col gap-2">
                <ChartPanel
                    label="Jobs"
                    :value="count(jobs.jobs)"
                    :legend="[
                        { label: 'Failed', value: count(jobs.failed), color: 'var(--data-error)' },
                        { label: 'Processed', value: count(jobs.attempts - jobs.failed), color: 'var(--data-muted)' },
                        { label: 'Retried', value: count(jobs.attempts - jobs.jobs), color: 'var(--data-warn)' },
                    ]"
                    :times="jobTimes"
                    :step="range.step"
                    unit="count"
                    height="h-28"
                    total
                    :series="[
                        {
                            name: 'Processed',
                            values: job_series.map((p) => p.attempts - p.failed),
                            color: 'var(--data-muted)',
                            stack: 'j',
                        },
                        {
                            name: 'Failed',
                            values: job_series.map((p) => p.failed),
                            color: 'var(--data-error)',
                            stack: 'j',
                        },
                    ]"
                />
                <ChartPanel
                    label="Job duration"
                    :value="duration(jobs.avg)"
                    :legend="[
                        { label: 'Avg', value: duration(jobs.avg), color: 'var(--data-muted)' },
                        { label: 'p95', value: duration(jobs.p95), color: 'var(--data-p95)' },
                    ]"
                    :times="jobTimes"
                    :step="range.step"
                    unit="ms"
                    height="h-28"
                    :series="[
                        { name: 'Avg', values: job_series.map((p) => p.avg), color: 'var(--data-muted)', type: 'line' },
                        {
                            name: 'p95',
                            values: job_series.map((p) => p.p95),
                            color: 'var(--data-p95)',
                            type: 'line',
                            area: true,
                        },
                    ]"
                />
            </div>
        </div>
    </PanelGroup>

    <PanelGroup title="Users" :icon="UserRound" :href="link('/users')">
        <div class="grid gap-2 lg:grid-cols-3">
            <InsightCard
                tag="Exceptions"
                :title="
                    impacted_users.length
                        ? `Users impacted by exceptions in ${period}.`
                        : `No users impacted by exceptions in ${period}.`
                "
                :empty="!impacted_users.length"
            >
                <Link
                    v-for="u in impacted_users"
                    :key="u.id"
                    :href="link('/requests', { user: u.id })"
                    class="flex items-center gap-3 rounded-lg border px-3 py-2.5 hover:bg-muted/40"
                >
                    <span class="min-w-0 flex-1">
                        <span class="block truncate text-sm font-medium">{{ userLabel(u) }}</span>
                        <span class="text-xs text-muted-foreground">{{ u.id }}</span>
                    </span>
                    <span class="text-sm text-data-error tabular-nums">{{ count(u.exceptions) }}</span>
                </Link>
            </InsightCard>

            <InsightCard
                tag="Requests"
                :title="active_users.length ? `Most active users in ${period}.` : `No signed-in users in ${period}.`"
                :empty="!active_users.length"
            >
                <Link
                    v-for="u in active_users"
                    :key="u.id"
                    :href="link('/requests', { user: u.id })"
                    class="flex items-center gap-3 rounded-lg border px-3 py-2.5 hover:bg-muted/40"
                >
                    <span class="min-w-0 flex-1">
                        <span class="block truncate text-sm font-medium">{{ userLabel(u) }}</span>
                        <span class="text-xs text-muted-foreground">{{ u.id }}</span>
                    </span>
                    <span class="text-sm tabular-nums">{{ count(u.requests) }}</span>
                </Link>
                <p v-if="!users" class="text-xs text-muted-foreground">
                    The SDK reports signed-in users with <code class="font-mono">send_default_pii</code> enabled.
                </p>
            </InsightCard>

            <div class="flex min-w-0 flex-col gap-2">
                <ChartPanel
                    label="Authenticated users"
                    :value="count(users)"
                    :legend="[]"
                    :times="userTimes"
                    :step="range.step"
                    unit="count"
                    height="h-28"
                    :series="[{ name: 'Users', values: user_activity.map((p) => p.users), color: 'var(--data-ok)' }]"
                />
                <ChartPanel
                    label="Requests"
                    :value="count(authenticated + guests)"
                    :legend="[
                        { label: 'Authenticated', value: count(authenticated), color: 'var(--data-ok)' },
                        { label: 'Guest', value: count(guests), color: 'var(--primary)' },
                    ]"
                    :times="userTimes"
                    :step="range.step"
                    unit="count"
                    height="h-28"
                    total
                    :series="[
                        {
                            name: 'Authenticated',
                            values: user_activity.map((p) => p.authenticated),
                            color: 'var(--data-ok)',
                            stack: 'u',
                        },
                        {
                            name: 'Guest',
                            values: user_activity.map((p) => p.guests),
                            color: 'var(--primary)',
                            stack: 'u',
                        },
                    ]"
                />
            </div>
        </div>
    </PanelGroup>
</template>
