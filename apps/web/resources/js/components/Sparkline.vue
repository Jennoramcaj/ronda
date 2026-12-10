<script setup lang="ts">
import '@/lib/echarts';
import type { EChartsCoreOption } from 'echarts/core';
import { computed } from 'vue';
import VChart from 'vue-echarts';

import { isDark } from '@/composables/useTheme';
import { cssColor } from '@/lib/colors';

import type { Point } from '@/types/issues';

const props = defineProps<{ points: Point[] }>();

const option = computed<EChartsCoreOption>(() => {
    void isDark.value; // redraw with the theme's colours
    return {
        animation: false,
        grid: { left: 0, right: 0, top: 2, bottom: 0 },
        xAxis: { type: 'category', show: false, data: props.points.map((p) => p.t) },
        yAxis: { type: 'value', show: false, min: 0, minInterval: 1 },
        series: [
            {
                type: 'bar',
                data: props.points.map((p) => p.n),
                itemStyle: { color: cssColor('var(--data-info)'), borderRadius: [2, 2, 0, 0] },
                barCategoryGap: '20%',
                silent: true,
            },
        ],
    };
});
</script>

<template>
    <!-- vue-echarts sizes the chart at 100% with unlayered CSS, which wins over Tailwind utilities: the wrapper sets the size. -->
    <div class="h-7 w-28">
        <VChart
            :option="option"
            :init-options="{ renderer: 'svg' }"
            class="h-full w-full"
            role="img"
            :aria-label="`${points.reduce((n, p) => n + p.n, 0)} events in the last 24 hours`"
        />
    </div>
</template>
