<script setup lang="ts">
import { defineAsyncComponent } from 'vue';

import type { ChartSeries } from '@/components/TimeSeriesChart.vue';

// ECharts is large: it loads after the page.
const TimeSeriesChart = defineAsyncComponent(() => import('@/components/TimeSeriesChart.vue'));

// A chart with its headline: a label and a value on the left, each series with its total on the right.
defineProps<{
    label: string;
    value: string;
    legend: { label: string; value: string; color: string }[];
    times: string[];
    step: number;
    series: ChartSeries[];
    unit: 'count' | 'ms';
    total?: boolean;
    height?: string;
}>();
</script>

<template>
    <section class="flex min-w-0 flex-col rounded-xl border bg-card p-5" :aria-label="label">
        <div class="flex flex-wrap items-start justify-between gap-x-8 gap-y-3">
            <div class="min-w-0">
                <p class="font-mono text-[11px] tracking-wider text-muted-foreground uppercase">{{ label }}</p>
                <p class="mt-1 text-2xl font-semibold tabular-nums">{{ value }}</p>
            </div>
            <dl class="flex gap-6 text-right">
                <div v-for="item in legend" :key="item.label">
                    <dt
                        class="flex items-center justify-end gap-1.5 font-mono text-[11px] tracking-wider text-muted-foreground uppercase"
                    >
                        <span class="h-2.5 w-1 rounded-full" :style="{ background: item.color }" aria-hidden="true" />
                        {{ item.label }}
                    </dt>
                    <dd class="mt-1 text-2xl font-semibold tabular-nums">{{ item.value }}</dd>
                </div>
            </dl>
        </div>
        <div class="mt-4">
            <TimeSeriesChart
                :times="times"
                :step="step"
                :unit="unit"
                :series="series"
                :total="total"
                :height="height ?? 'h-56'"
                :label="label"
                hide-legend
            />
        </div>
    </section>
</template>
