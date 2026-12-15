<script setup lang="ts">
import { Head, Link, router, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import BackLink from '@/components/BackLink.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import DataTable from '@/components/DataTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import PairsTable from '@/components/PairsTable.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import StatTiles from '@/components/StatTiles.vue';
import { absolute, ago } from '@/lib/time';
import { type MonitorRow, type MonitorRun, runColors, runDuration, stateTones } from '@/types/jobs';

const props = defineProps<{
    project: { name: string; slug: string };
    monitor: MonitorRow;
    runs: MonitorRun[];
    canManage: boolean;
}>();

const org = usePage().props.organization!;
const base = `/orgs/${org.slug}/projects/${props.project.slug}/scheduler`;
const traceUrl = (r: MonitorRun) =>
    `/orgs/${org.slug}/projects/${props.project.slug}/traces/${r.trace_id}?ts=${Math.floor(new Date(r.start).getTime() / 1000)}`;
const runTones = { ok: 'green', error: 'red', timeout: 'red', missed: 'amber', running: 'indigo' } as const;

const tiles = computed(() => [
    { label: 'State', value: props.monitor.state },
    { label: 'Schedule', value: props.monitor.schedule || 'none' },
    { label: 'Last check-in', value: props.monitor.last_checkin_at ? ago(props.monitor.last_checkin_at) : '—' },
    { label: 'Next run', value: props.monitor.next_expected_at ? ago(props.monitor.next_expected_at) : '—' },
]);

// The configuration as the SDK sent it with its check-ins: read-only here.
const config = computed(() => {
    const m = props.monitor;
    if (!m.schedule_type) return [];
    return [
        { key: 'schedule', value: [m.schedule_type, m.schedule_value, m.schedule_unit].filter(Boolean).join(' ') },
        { key: 'timezone', value: m.timezone },
        { key: 'check-in margin', value: `${m.checkin_margin} min` },
        { key: 'max runtime', value: `${m.max_runtime} min` },
    ];
});

// The grid: oldest on the left, as a timeline reads.
const grid = computed(() => [...props.runs].reverse());

function mute(muted: boolean) {
    router.put(`${base}/${props.monitor.id}`, { muted }, { preserveScroll: true });
}

function destroy() {
    if (
        confirm(
            `Delete the monitor "${props.monitor.slug}"? Its state and settings go; its next check-in creates it again.`,
        )
    ) {
        router.delete(`${base}/${props.monitor.id}`);
    }
}
</script>

<template>
    <Head :title="`${monitor.slug} · ${project.name}`" />
    <PageHeader :title="monitor.slug">
        <template #above><BackLink :href="base" label="All scheduled tasks" /></template>
        <div class="flex items-center gap-2">
            <Badge :tone="stateTones[monitor.state]">{{ monitor.state }}</Badge>
            <Badge v-if="monitor.environment" tone="indigo">{{ monitor.environment }}</Badge>
            <template v-if="canManage">
                <Button variant="secondary" size="sm" @click="mute(!monitor.muted)">{{
                    monitor.muted ? 'Unmute' : 'Mute'
                }}</Button>
                <Button variant="danger" size="sm" @click="destroy">Delete</Button>
            </template>
        </div>
    </PageHeader>
    <p v-if="monitor.muted" class="-mt-2 text-sm text-muted-foreground">
        Muted: its state keeps changing, without alerts.
    </p>

    <StatTiles :items="tiles" />

    <Card title="Last runs">
        <div class="flex flex-wrap gap-1" role="list" aria-label="Last runs, oldest first">
            <span
                v-for="r in grid"
                :key="r.check_in_id || r.start"
                role="listitem"
                class="size-4 rounded-sm"
                :style="{ background: runColors[r.status] }"
                :title="`${absolute(r.start)}: ${r.status}${r.duration_ms != null ? `, ${runDuration(r.duration_ms)}` : ''}`"
            />
            <span v-if="!grid.length" class="text-sm text-muted-foreground">No runs in the last 30 days.</span>
        </div>
        <div class="mt-3 flex flex-wrap gap-4 text-xs text-muted-foreground">
            <span v-for="(color, status) in runColors" :key="status" class="inline-flex items-center gap-1.5">
                <span class="size-2.5 rounded-sm" :style="{ background: color }" />{{ status }}
            </span>
        </div>
    </Card>

    <Card v-if="config.length" title="Configuration">
        <p class="mb-3 text-xs text-muted-foreground">
            Sent by the SDK with the check-ins; change it in the application's schedule.
        </p>
        <PairsTable :pairs="config" />
    </Card>

    <DataTable :columns="['Started', 'Status', 'Duration', 'Trace']">
        <tr v-for="r in runs" :key="r.check_in_id || r.start">
            <td class="px-4 py-2 text-xs whitespace-nowrap">
                <RelativeTime :at="r.start" />
            </td>
            <td class="px-4 py-2"><Badge :tone="runTones[r.status]">{{ r.status }}</Badge></td>
            <td class="px-4 py-2 tabular-nums">{{ runDuration(r.duration_ms) }}</td>
            <td class="px-4 py-2">
                <Link v-if="r.trace_id" :href="traceUrl(r)" class="font-mono text-xs hover:underline">{{
                    r.trace_id.slice(0, 8)
                }}</Link>
                <span v-else class="text-muted-foreground">—</span>
            </td>
        </tr>
        <tr v-if="!runs.length">
            <td colspan="4" class="px-4 py-8 text-center text-sm text-muted-foreground">No runs yet.</td>
        </tr>
    </DataTable>
</template>
