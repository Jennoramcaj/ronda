<script setup lang="ts">
import '@/lib/echarts';
import type { EChartsCoreOption } from 'echarts/core';
import { computed } from 'vue';
import VChart from 'vue-echarts';

import { isDark } from '@/composables/useTheme';
import { cssColor } from '@/lib/colors';

import type { Point } from '@/types/issues';

const props = defineProps<{ points: Point[]; daily: boolean }>();

const label = (iso: string) =>
    new Date(iso).toLocaleString(
        'en',
        props.daily ? { month: 'short', day: 'numeric' } : { hour: '2-digit', minute: '2-digit' },
    );

const option = computed<EChartsCoreOption>(() => {
    void isDark.value; // redraw with the theme's colours
    return {
        animation: false,
        grid: { left: 40, right: 8, top: 8, bottom: 24 },
        tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
        xAxis: {
            type: 'category',
            data: props.points.map((p) => label(p.t)),
            axisTick: { show: false },
            axisLine: { lineStyle: { color: cssColor('var(--chart-grid)') } },
            axisLabel: { color: cssColor('var(--chart-text)') },
        },
        yAxis: {
            type: 'value',
            minInterval: 1,
            splitLine: { lineStyle: { color: cssColor('var(--chart-grid)') } },
            axisLabel: { color: cssColor('var(--chart-text)') },
        },
        series: [
            {
                name: 'Events',
                type: 'bar',
                data: props.points.map((p) => p.n),
                itemStyle: { color: cssColor('var(--data-info)'), borderRadius: [2, 2, 0, 0] },
            },
        ],
    };
});
</script>

<template>
    <!-- vue-echarts sizes the chart at 100% with unlayered CSS, which wins over Tailwind utilities: the wrapper sets the size. -->
    <div class="h-56 w-full">
        <VChart
            :option="option"
            :init-options="{ renderer: 'svg' }"
            autoresize
            class="h-full w-full"
            role="img"
            :aria-label="`${points.reduce((n, p) => n + p.n, 0)} events`"
        />
    </div>
</template>
