<script setup lang="ts">
import '@/lib/echarts';
import type { EChartsCoreOption } from 'echarts/core';
import { computed } from 'vue';
import VChart from 'vue-echarts';

import { isDark } from '@/composables/useTheme';
import { cssColor } from '@/lib/colors';
import { count, duration } from '@/types/performance';

export interface ChartSeries {
    name: string;
    values: (number | null)[];
    /** A CSS colour or a variable such as var(--data-ok). */
    color: string;
    type?: 'bar' | 'line';
    stack?: string;
}

const props = withDefaults(
    defineProps<{
        times: string[];
        series: ChartSeries[];
        unit: 'count' | 'ms';
        step: number;
        label: string;
        height?: string;
    }>(),
    { height: 'h-64' },
);

const format = (v: number) => (props.unit === 'ms' ? duration(v) : count(v));

const option = computed<EChartsCoreOption>(() => {
    void isDark.value; // redraw with the theme's colours
    const text = cssColor('var(--chart-text)');
    const grid = cssColor('var(--chart-grid)');
    return {
        animation: false,
        textStyle: { fontFamily: 'inherit' },
        grid: { left: 8, right: 8, top: props.series.length > 1 ? 32 : 12, bottom: 4, containLabel: true },
        legend:
            props.series.length > 1
                ? { top: 0, left: 0, icon: 'roundRect', itemWidth: 10, itemHeight: 10, textStyle: { color: text } }
                : undefined,
        tooltip: {
            trigger: 'axis',
            axisPointer: { type: props.series.some((s) => s.type !== 'line') ? 'shadow' : 'line' },
            backgroundColor: cssColor('var(--popover)'),
            borderColor: cssColor('var(--border)'),
            textStyle: { color: cssColor('var(--popover-foreground)') },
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
            axisLine: { lineStyle: { color: grid } },
            axisLabel: { color: text, hideOverlap: true },
        },
        yAxis: {
            type: 'value',
            min: 0,
            splitNumber: 4,
            splitLine: { lineStyle: { color: grid } },
            axisLabel: { formatter: format, color: text },
        },
        series: props.series.map((s) => ({
            name: s.name,
            type: s.type ?? 'bar',
            stack: s.stack,
            data: s.values,
            itemStyle: { color: cssColor(s.color), borderRadius: s.stack ? 0 : [2, 2, 0, 0] },
            lineStyle: { width: 2 },
            showSymbol: false,
            connectNulls: false,
            barCategoryGap: '25%',
        })),
    };
});
</script>

<template>
    <!-- vue-echarts sizes the chart at 100% with unlayered CSS, which wins over Tailwind utilities: the wrapper sets the size. -->
    <div class="w-full" :class="height">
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
