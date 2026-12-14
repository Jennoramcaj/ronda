<script setup lang="ts">
import { Head, router, usePage, usePoll } from '@inertiajs/vue3';
import { Radio, TriangleAlert } from '@lucide/vue';
import { computed, reactive, ref, watch } from 'vue';

import Button from '@/components/Button.vue';
import ChartPanel from '@/components/ChartPanel.vue';
import LogList from '@/components/LogList.vue';
import PageHeader from '@/components/PageHeader.vue';
import SelectField from '@/components/SelectField.vue';
import { Input } from '@/components/ui/input';
import { count, type Range } from '@/types/performance';
import { levelColors, type LogBucket, type LogFilters, type LogRow } from '@/types/logs';

const props = defineProps<{
    project: { name: string; slug: string };
    filters: LogFilters;
    range: Range;
    periods: string[];
    levels: string[];
    environments: string[];
    histogram: LogBucket[];
    logs: LogRow[];
    older: boolean;
    timedOut: boolean;
    busy: boolean;
}>();

const page = usePage();
const path = computed(() => new URL(page.url, 'http://localhost').pathname);

// The text fields apply on submit; levels, environment and period at once.
const form = reactive({
    query: props.filters.query,
    trace: props.filters.trace,
    attribute: props.filters.attribute,
    value: props.filters.value,
});
const selectedLevels = computed(() => (props.filters.level ? props.filters.level.split(',') : []));

function search(change: Partial<LogFilters> = {}) {
    const next: Record<string, string> = {
        environment: props.filters.environment,
        period: props.filters.period,
        level: props.filters.level,
        ...form,
        ...change,
    };
    const params = Object.fromEntries(Object.entries(next).filter(([, v]) => v));
    if (params.period === '1h') delete params.period;
    router.get(path.value, params, { preserveScroll: true, replace: true });
}

function toggleLevel(level: string) {
    const next = selectedLevels.value.includes(level)
        ? selectedLevels.value.filter((l) => l !== level)
        : [...selectedLevels.value, level];
    search({ level: next.join(',') });
}

const environmentOptions = computed(() => [
    { value: '', label: 'All environments' },
    ...props.environments.map((e) => ({ value: e === '' ? '(none)' : e, label: e === '' ? '(none)' : e })),
]);

// Older pages append to the list; the address stays on the newest page.
const loading = ref(false);
function loadOlder() {
    const last = props.logs[props.logs.length - 1];
    if (!last) return;
    loading.value = true;
    router.reload({
        data: { before_ts: last.ts, before_id: last.id },
        only: ['logs', 'older', 'timedOut', 'busy'],
        preserveUrl: true,
        onFinish: () => (loading.value = false),
    });
}

// Live: the newest page every 5 seconds, only without a text search, which can read the whole period.
const canLive = computed(() => !props.filters.query);
const { start, stop, polling } = usePoll(
    5000,
    { only: ['logs', 'older', 'histogram', 'timedOut'], reset: ['logs'] },
    { autoStart: false },
);
watch(canLive, (ok) => {
    if (!ok) stop();
});

const times = computed(() => props.histogram.map((b) => b.t));
const total = computed(() =>
    props.histogram.reduce((s, b) => s + b.trace + b.debug + b.info + b.warn + b.error + b.fatal, 0),
);
const series = computed(() =>
    props.levels.map((level) => ({
        name: level,
        values: props.histogram.map((b) => b[level as keyof Omit<LogBucket, 't'>]),
        color: levelColors[level],
        stack: 's',
    })),
);
const legend = computed(() =>
    ['info', 'warn', 'error'].map((level) => ({
        label: level,
        value: count(props.histogram.reduce((s, b) => s + b[level as 'info' | 'warn' | 'error'], 0)),
        color: levelColors[level],
    })),
);
</script>

<template>
    <Head :title="`Logs · ${project.name}`" />
    <PageHeader title="Logs">
        <SelectField
            :model-value="filters.environment"
            label="Environment"
            name="environment"
            hide-label
            :options="environmentOptions"
            @update:model-value="search({ environment: $event ?? '' })"
        />
        <div role="group" aria-label="Period" class="flex h-9 items-center gap-0.5 rounded-md border bg-card p-0.5">
            <button
                v-for="p in periods"
                :key="p"
                type="button"
                :aria-pressed="p === filters.period"
                class="h-full rounded px-2.5 font-mono text-xs uppercase transition-colors"
                :class="
                    p === filters.period
                        ? 'bg-primary font-semibold text-primary-foreground'
                        : 'text-muted-foreground hover:bg-accent hover:text-foreground'
                "
                @click="search({ period: p })"
            >
                {{ p }}
            </button>
        </div>
        <Button
            :variant="polling ? 'primary' : 'secondary'"
            :disabled="!canLive"
            :title="canLive ? 'Show the newest logs every 5 seconds' : 'Live is off during a text search'"
            @click="polling ? stop() : start()"
        >
            <Radio class="size-4" :class="{ 'animate-pulse': polling }" /> Live
        </Button>
    </PageHeader>

    <form class="flex flex-wrap items-center gap-2" role="search" @submit.prevent="search()">
        <div role="group" aria-label="Levels" class="flex h-9 items-center gap-0.5 rounded-md border bg-card p-0.5">
            <button
                v-for="level in levels"
                :key="level"
                type="button"
                :aria-pressed="selectedLevels.includes(level)"
                class="h-full rounded px-2 font-mono text-xs transition-colors"
                :class="
                    selectedLevels.includes(level)
                        ? 'bg-secondary font-semibold text-foreground'
                        : 'text-muted-foreground hover:text-foreground'
                "
                @click="toggleLevel(level)"
            >
                <span class="mr-1 inline-block size-2 rounded-full" :style="{ background: levelColors[level] }" />{{
                    level
                }}
            </button>
        </div>
        <Input v-model="form.query" class="w-64" placeholder="Search the message" aria-label="Text" maxlength="200" />
        <Input v-model="form.trace" class="w-56 font-mono" placeholder="Trace id" aria-label="Trace id" />
        <span class="flex items-center gap-1">
            <Input v-model="form.attribute" class="w-36" placeholder="attribute" aria-label="Attribute" />
            <span class="text-muted-foreground">=</span>
            <Input v-model="form.value" class="w-36" placeholder="value" aria-label="Attribute value" />
        </span>
        <Button type="submit" variant="secondary">Search</Button>
    </form>

    <ChartPanel
        label="Logs"
        :value="count(total)"
        :legend="legend"
        :times="times"
        :step="range.step"
        unit="count"
        total
        height="h-40"
        :series="series"
    />
    <p class="-mt-2 text-xs text-muted-foreground">The chart counts by environment and level only.</p>

    <p
        v-if="timedOut"
        role="alert"
        class="flex items-center gap-2 rounded-lg border border-data-warn/30 bg-data-warn/10 px-3 py-2 text-sm"
    >
        <TriangleAlert class="size-4 shrink-0 text-data-warn" />
        Search took too long, narrow the period or the filters.
    </p>
    <p
        v-if="busy"
        role="alert"
        class="flex items-center gap-2 rounded-lg border border-data-warn/30 bg-data-warn/10 px-3 py-2 text-sm"
    >
        <TriangleAlert class="size-4 shrink-0 text-data-warn" />
        Too many searches running, try again in a moment.
    </p>

    <LogList :logs="logs">
        <template #empty>No logs match in this period.</template>
    </LogList>
    <div v-if="older" class="flex justify-center">
        <Button variant="secondary" :disabled="loading" @click="loadOlder">Load older</Button>
    </div>
</template>
