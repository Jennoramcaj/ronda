<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue';

import Card from '@/components/Card.vue';
import type { StatPoint } from '@/types/performance';

// ECharts is large: it loads after the page.
const TimeSeriesChart = defineAsyncComponent(() => import('@/components/TimeSeriesChart.vue'));

// Requests by status class, stacked, and their p50 and p95: the two charts of a set of requests.
const props = defineProps<{ series: StatPoint[]; step: number }>();
const times = computed(() => props.series.map((p) => p.t));
</script>

<template>
    <div class="grid gap-4 xl:grid-cols-2">
        <Card title="Requests" description="By response status class." flush>
            <div class="px-3 pb-3">
                <TimeSeriesChart
                    :times="times"
                    :step="step"
                    unit="count"
                    height="h-72"
                    label="Requests by status class over time"
                    :series="[
                        { name: '2xx', values: series.map((p) => p.status_2xx), color: 'var(--data-ok)', stack: 's' },
                        { name: '3xx', values: series.map((p) => p.status_3xx), color: 'var(--data-info)', stack: 's' },
                        { name: '4xx', values: series.map((p) => p.status_4xx), color: 'var(--data-warn)', stack: 's' },
                        {
                            name: '5xx',
                            values: series.map((p) => p.status_5xx),
                            color: 'var(--data-error)',
                            stack: 's',
                        },
                    ]"
                />
            </div>
        </Card>
        <Card title="Duration" description="Median and 95th percentile." flush>
            <div class="px-3 pb-3">
                <TimeSeriesChart
                    :times="times"
                    :step="step"
                    unit="ms"
                    height="h-72"
                    label="p50 and p95 durations over time"
                    :series="[
                        { name: 'p50', values: series.map((p) => p.p50), color: 'var(--data-info)', type: 'line' },
                        { name: 'p95', values: series.map((p) => p.p95), color: 'var(--data-p95)', type: 'line' },
                    ]"
                />
            </div>
        </Card>
    </div>
</template>
