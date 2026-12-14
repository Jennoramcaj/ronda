<script setup lang="ts">
import { computed } from 'vue';

import ChartPanel from '@/components/ChartPanel.vue';
import { count, duration, type StatPoint, type Stats } from '@/types/performance';

// The two charts of a set of requests: how many by status class, and how long.
const props = defineProps<{ series: StatPoint[]; stats: Stats; step: number }>();

const times = computed(() => props.series.map((p) => p.t));
const sum = (pick: (p: StatPoint) => number) => props.series.reduce((s, p) => s + pick(p), 0);
const ok = (p: StatPoint) => p.count - p.status_4xx - p.status_5xx;
const classes = computed(() => [
    { label: '1/2/3xx', value: count(sum(ok)), color: 'var(--data-muted)' },
    { label: '4xx', value: count(sum((p) => p.status_4xx)), color: 'var(--data-warn)' },
    { label: '5xx', value: count(sum((p) => p.status_5xx)), color: 'var(--data-error)' },
]);
</script>

<template>
    <div class="grid gap-4 xl:grid-cols-2">
        <ChartPanel
            label="Requests"
            :value="count(stats.count)"
            :legend="classes"
            :times="times"
            :step="step"
            unit="count"
            total
            :series="[
                { name: '1/2/3xx', values: series.map(ok), color: 'var(--data-muted)', stack: 's' },
                { name: '4xx', values: series.map((p) => p.status_4xx), color: 'var(--data-warn)', stack: 's' },
                { name: '5xx', values: series.map((p) => p.status_5xx), color: 'var(--data-error)', stack: 's' },
            ]"
        />
        <ChartPanel
            label="Duration · p50 – p99"
            :value="`${duration(stats.p50)} – ${duration(stats.p99)}`"
            :legend="[
                { label: 'Avg', value: duration(stats.avg), color: 'var(--data-muted)' },
                { label: 'p95', value: duration(stats.p95), color: 'var(--data-p95)' },
            ]"
            :times="times"
            :step="step"
            unit="ms"
            :series="[
                { name: 'Avg', values: series.map((p) => p.avg), color: 'var(--data-muted)', type: 'line' },
                { name: 'p95', values: series.map((p) => p.p95), color: 'var(--data-p95)', type: 'line', area: true },
            ]"
        />
    </div>
</template>
