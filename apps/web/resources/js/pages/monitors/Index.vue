<script setup lang="ts">
import { Head, Link, usePage } from '@inertiajs/vue3';
import { BellOff, CalendarClock } from '@lucide/vue';

import Badge from '@/components/Badge.vue';
import DataTable from '@/components/DataTable.vue';
import EmptyState from '@/components/EmptyState.vue';
import PageHeader from '@/components/PageHeader.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import { type MonitorRow, runDuration, stateTones } from '@/types/jobs';

const props = defineProps<{
    project: { name: string; slug: string };
    monitors: MonitorRow[];
}>();

const base = `/orgs/${usePage().props.organization!.slug}/projects/${props.project.slug}/scheduler`;
</script>

<template>
    <Head :title="`Scheduler · ${project.name}`" />
    <PageHeader title="Scheduler" />

    <EmptyState
        v-if="!monitors.length"
        title="No scheduled tasks"
        description="Tasks appear with their first check-in: sentry-laravel sends one for each scheduled task that calls sentryMonitor()."
    />

    <DataTable v-else :columns="['Task', 'Schedule', 'State', 'Last check-in', 'Next run', 'Last run took']">
        <tr v-for="m in monitors" :key="m.id">
            <td class="max-w-0 min-w-64 px-4 py-2.5">
                <Link :href="`${base}/${m.id}`" class="flex items-center gap-2 hover:underline">
                    <CalendarClock class="size-3.5 shrink-0 text-muted-foreground" />
                    <span class="truncate font-mono text-[13px]" :title="m.slug">{{ m.slug }}</span>
                    <Badge v-if="m.environment" tone="indigo">{{ m.environment }}</Badge>
                </Link>
            </td>
            <td class="px-4 py-2.5">{{ m.schedule || '—' }}</td>
            <td class="px-4 py-2.5">
                <span class="inline-flex items-center gap-1.5">
                    <Badge :tone="stateTones[m.state]">{{ m.state }}</Badge>
                    <BellOff v-if="m.muted" class="size-3.5 text-muted-foreground" aria-label="muted" />
                </span>
            </td>
            <td class="px-4 py-2.5 text-xs whitespace-nowrap">
                <RelativeTime v-if="m.last_checkin_at" :at="m.last_checkin_at" />
                <span v-else class="text-muted-foreground">—</span>
            </td>
            <td class="px-4 py-2.5 text-xs whitespace-nowrap">
                <RelativeTime v-if="m.next_expected_at" :at="m.next_expected_at" />
                <span v-else class="text-muted-foreground">—</span>
            </td>
            <td class="px-4 py-2.5 tabular-nums">{{ runDuration(m.last_duration_ms) }}</td>
        </tr>
    </DataTable>
</template>
