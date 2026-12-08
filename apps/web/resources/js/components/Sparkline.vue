<script setup lang="ts">
import '@/lib/echarts';
import type { EChartsCoreOption } from 'echarts/core';
import { computed } from 'vue';
import VChart from 'vue-echarts';

import type { Point } from '@/types/issues';

const props = defineProps<{ points: Point[] }>();

const option = computed<EChartsCoreOption>(() => ({
    animation: false,
    grid: { left: 0, right: 0, top: 2, bottom: 0 },
    xAxis: { type: 'category', show: false, data: props.points.map((p) => p.t) },
    yAxis: { type: 'value', show: false, min: 0, minInterval: 1 },
    series: [
        {
            type: 'bar',
            data: props.points.map((p) => p.n),
            itemStyle: { color: '#6366f1' },
            barCategoryGap: '20%',
            silent: true,
        },
    ],
}));
</script>

<template>
    <VChart
        :option="option"
        :init-options="{ renderer: 'svg' }"
        class="h-6 w-24"
        role="img"
        :aria-label="`${points.reduce((n, p) => n + p.n, 0)} events in the last 24 hours`"
    />
</template>
