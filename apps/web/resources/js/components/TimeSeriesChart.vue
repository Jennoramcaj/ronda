<script setup lang="ts">
import '@/lib/echarts';
import type { EChartsCoreOption } from 'echarts/core';
import { computed } from 'vue';
import VChart from 'vue-echarts';

import { count, duration } from '@/types/performance';

export interface ChartSeries {
    name: string;
    values: (number | null)[];
    color: string;
    type?: 'bar' | 'line';
    stack?: string;
}

const props = defineProps<{
    times: string[];
    series: ChartSeries[];
    unit: 'count' | 'ms';
    step: number;
    label: string;
}>();

const format = (v: number) => (props.unit === 'ms' ? duration(v) : count(v));

const option = computed<EChartsCoreOption>(() => ({
    animation: false,
    grid: { left: 56, right: 8, top: props.series.length > 1 ? 28 : 8, bottom: 24 },
    legend:
        props.series.length > 1
            ? { top: 0, left: 0, itemWidth: 12, itemHeight: 8, textStyle: { color: '#6b7280' } }
            : undefined,
    tooltip: {
        trigger: 'axis',
        axisPointer: { type: props.series.some((s) => s.type !== 'line') ? 'shadow' : 'line' },
        valueFormatter: (v: number | null) => (v == null ? '—' : format(v)),
    },
    xAxis: {
        type: 'category',
        data: props.times.map((t) =>
            new Date(t).toLocaleString(
                'en',
                props.step >= 86400
                    ? { month: 'short', day: 'numeric' }
                    : props.step >= 3600
                      ? { month: 'short', day: 'numeric', hour: '2-digit' }
                      : { hour: '2-digit', minute: '2-digit' },
            ),
        ),
        axisTick: { show: false },
    },
    yAxis: {
        type: 'value',
        min: 0,
        splitLine: { lineStyle: { opacity: 0.3 } },
        axisLabel: { formatter: format },
    },
    series: props.series.map((s) => ({
        name: s.name,
        type: s.type ?? 'bar',
        stack: s.stack,
        data: s.values,
        itemStyle: { color: s.color },
        lineStyle: { width: 1.5 },
        showSymbol: false,
        connectNulls: false,
        barCategoryGap: '20%',
    })),
}));
</script>

<template>
    <!-- vue-echarts sizes the chart at 100% with unlayered CSS, which wins over Tailwind utilities: the wrapper sets the size. -->
    <div class="h-44 w-full">
        <VChart
            :option="option"
            :init-options="{ renderer: 'svg' }"
            autoresize
            class="h-full w-full"
            role="img"
            :aria-label="label"
        />
    </div>
</template>
