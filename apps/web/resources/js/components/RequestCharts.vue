<script setup lang="ts">
import { computed } from 'vue';

import ChartPanel from '@/components/ChartPanel.vue';
import { count, duration, type StatPoint, type Stats } from '@/types/performance';

// The two charts of a set of requests: how many by status class, and how long. Commands have no
// status: their runs are ok or failed.
const props = defineProps<{ series: StatPoint[]; stats: Stats; step: number; commands?: boolean }>();

const times = computed(() => props.series.map((p) => p.t));
const sum = (pick: (p: StatPoint) => number) => props.series.reduce((s, p) => s + pick(p), 0);
const ok = (p: StatPoint) => p.count - p.status_4xx - p.status_5xx;
const classes = computed(() =>
    props.commands
        ? [
              { label: 'ok', value: count(sum((p) => p.count - p.errors)), color: 'var(--data-muted)' },
              { label: 'failed', value: count(sum((p) => p.errors)), color: 'var(--data-error)' },
          ]
        : [
              { label: '1/2/3xx', value: count(sum(ok)), color: 'var(--data-muted)' },
              { label: '4xx', value: count(sum((p) => p.status_4xx)), color: 'var(--data-warn)' },
              { label: '5xx', value: count(sum((p) => p.status_5xx)), color: 'var(--data-error)' },
          ],
);
const bars = computed(() =>
    props.commands
        ? [
              {
                  name: 'ok',
                  values: props.series.map((p) => p.count - p.errors),
                  color: 'var(--data-muted)',
                  stack: 's',
              },
              { name: 'failed', values: props.series.map((p) => p.errors), color: 'var(--data-error)', stack: 's' },
          ]
        : [
              { name: '1/2/3xx', values: props.series.map(ok), color: 'var(--data-muted)', stack: 's' },
              { name: '4xx', values: props.series.map((p) => p.status_4xx), color: 'var(--data-warn)', stack: 's' },
              { name: '5xx', values: props.series.map((p) => p.status_5xx), color: 'var(--data-error)', stack: 's' },
          ],
);
</script>

<template>
    <div class="grid gap-4 xl:grid-cols-2">
        <ChartPanel
            :label="commands ? 'Runs' : 'Requests'"
            :value="count(stats.count)"
            :legend="classes"
            :times="times"
            :step="step"
            unit="count"
            total
            :series="bars"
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
