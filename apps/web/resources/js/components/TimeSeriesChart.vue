<script setup lang="ts">
import '@/lib/echarts';
import type { EChartsCoreOption } from 'echarts/core';
import { computed, ref, watch } from 'vue';
import VChart from 'vue-echarts';

import { selectRange } from '@/composables/useRange';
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
    /** Fills the area under a line. */
    area?: boolean;
}

const props = withDefaults(
    defineProps<{
        times: string[];
        series: ChartSeries[];
        unit: 'count' | 'ms';
        step: number;
        label: string;
        height?: string;
        /** Adds a total row to the tooltip: for stacked bars. */
        total?: boolean;
        /** Panels show their own legend, with totals. */
        hideLegend?: boolean;
        /** Dragging across the chart shows that range (from and to in the query string). */
        selectable?: boolean;
    }>(),
    { height: 'h-64', selectable: true },
);

// Selecting by dragging: ECharts' brush, horizontal only and always on. It leaves the chart as it is
// while selecting (dataZoom would zoom it in the browser, with the buckets of the old range); on
// release the page reloads with the range, and the server picks the sources and buckets for it.
const chart = ref<InstanceType<typeof VChart>>();
const brushOn = ref(false);
function enableBrush() {
    if (props.selectable && !brushOn.value) {
        chart.value?.dispatchAction({
            type: 'takeGlobalCursor',
            key: 'brush',
            brushOption: { brushType: 'lineX', brushMode: 'single' },
        });
        brushOn.value = true;
    }
}
function onBrushEnd(params: unknown) {
    const range = (params as { areas?: { coordRange?: number[] }[] }).areas?.[0]?.coordRange;
    if (!range || !props.times.length) {
        return;
    }
    const first = Math.max(0, Math.min(...range));
    const last = Math.min(props.times.length - 1, Math.max(...range));
    chart.value?.dispatchAction({ type: 'brush', areas: [] });
    const from = new Date(props.times[first]);
    // The last bucket of a chart ends after now: the range ends now at the latest.
    const to = new Date(Math.min(new Date(props.times[last]).getTime() + props.step * 1000, Date.now()));
    selectRange(from, to);
}
const showLegend = computed(() => !props.hideLegend && props.series.length > 1);

const format = (v: number) => (props.unit === 'ms' ? duration(v) : count(v));

// Axis labels by bucket: times of the day for short ranges, days for long ones.
function axisTime(t: string): string {
    const d = new Date(t);
    if (props.step >= 86400) {
        return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
    }
    const time = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
    return props.step >= 3600 ? `${d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })} ${time}` : time;
}

function tooltipTime(t: string): string {
    const d = new Date(t);
    const end = new Date(d.getTime() + props.step * 1000);
    const day = d.toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });
    const time = (x: Date) => x.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
    return props.step >= 86400 ? day : `${day}, ${time(d)} – ${time(end)}`;
}

const escape = (s: string) =>
    s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);

interface TooltipParam {
    dataIndex: number;
    seriesName: string;
    value: number | null;
    color: string;
}

// The tooltip is ECharts' own HTML: only our series names, formatted numbers and dates go in, escaped.
function tooltip(params: TooltipParam[]): string {
    if (!params.length) {
        return '';
    }
    const row = (marker: string, name: string, value: string, strong = false) =>
        `<div style="display:flex;align-items:center;gap:8px;padding:3px 0;${strong ? 'font-weight:600' : ''}">` +
        marker +
        `<span style="flex:1;text-transform:uppercase;font-size:11px;letter-spacing:.04em">${escape(name)}</span>` +
        `<span style="font-variant-numeric:tabular-nums">${escape(value)}</span></div>`;
    const marker = (color: string) =>
        `<span style="width:3px;height:12px;border-radius:2px;background:${escape(color)}"></span>`;
    const rows = params.map((p) => row(marker(p.color), p.seriesName, p.value == null ? '—' : format(p.value)));
    if (props.total) {
        const sum = params.reduce((s, p) => s + (p.value ?? 0), 0);
        rows.push(
            `<div style="border-top:1px solid ${escape(cssColor('var(--border)'))};margin-top:4px;padding-top:4px">` +
                row('<span style="width:3px"></span>', 'Total', format(sum), true) +
                '</div>',
        );
    }
    return (
        `<div style="min-width:200px;font-family:inherit">` +
        `<div style="padding:8px 12px;border-bottom:1px solid ${escape(cssColor('var(--border)'))};font-size:12px;font-family:ui-monospace,monospace">` +
        escape(tooltipTime(props.times[params[0].dataIndex])) +
        `</div><div style="padding:6px 12px;font-size:12px">${rows.join('')}</div></div>`
    );
}

// A point between two empty buckets draws no line: it gets a dot.
const isolated = (values: (number | null)[], i: number) =>
    values[i] != null && values[i - 1] == null && values[i + 1] == null;

const option = computed<EChartsCoreOption>(() => {
    void isDark.value; // redraw with the theme's colours
    const text = cssColor('var(--chart-text)');
    const grid = cssColor('var(--chart-grid)');
    const hasBars = props.series.some((s) => s.type !== 'line');
    return {
        animation: false,
        textStyle: { fontFamily: 'inherit' },
        brush: props.selectable
            ? {
                  xAxisIndex: 0,
                  brushType: 'lineX',
                  brushMode: 'single',
                  transformable: false,
                  brushStyle: { color: cssColor('var(--primary)'), opacity: 0.15, borderWidth: 0 },
                  outOfBrush: { colorAlpha: 1 },
              }
            : undefined,
        grid: { left: 4, right: 4, top: showLegend.value ? 32 : 8, bottom: 0, containLabel: true },
        legend: showLegend.value
            ? { top: 0, left: 0, icon: 'roundRect', itemWidth: 10, itemHeight: 10, textStyle: { color: text } }
            : undefined,
        tooltip: {
            trigger: 'axis',
            confine: true,
            padding: 0,
            axisPointer: hasBars
                ? { type: 'shadow', shadowStyle: { color: cssColor('var(--chart-grid)'), opacity: 0.5 } }
                : { type: 'line', lineStyle: { color: text, type: 'dashed' } },
            backgroundColor: cssColor('var(--popover)'),
            borderColor: cssColor('var(--border)'),
            textStyle: { color: cssColor('var(--popover-foreground)') },
            extraCssText: 'border-radius:8px;box-shadow:0 8px 24px rgb(0 0 0 / .25)',
            formatter: tooltip,
        },
        xAxis: {
            type: 'category',
            data: props.times.map(axisTime),
            boundaryGap: hasBars,
            axisTick: { show: false },
            axisLine: { lineStyle: { color: grid } },
            axisLabel: {
                color: text,
                fontSize: 11,
                margin: 10,
                interval: Math.max(0, Math.ceil(props.times.length / 6) - 1),
                showMinLabel: true,
                showMaxLabel: true,
                hideOverlap: true,
            },
        },
        yAxis: {
            type: 'value',
            min: 0,
            minInterval: props.unit === 'count' ? 1 : undefined,
            splitNumber: 3,
            splitLine: { lineStyle: { color: grid, type: 'dashed' } },
            axisLabel: { formatter: format, color: text, fontSize: 11 },
        },
        series: props.series.map((s) => {
            const color = cssColor(s.color);
            return {
                name: s.name,
                type: s.type ?? 'bar',
                stack: s.stack,
                data: s.values,
                itemStyle: { color, borderRadius: s.stack ? 0 : [2, 2, 0, 0] },
                lineStyle: { width: 1.5 },
                areaStyle: s.area ? { color, opacity: 0.12 } : undefined,
                symbol: 'circle',
                showSymbol: true,
                symbolSize: (_: unknown, p: { dataIndex: number }) => (isolated(s.values, p.dataIndex) ? 5 : 0),
                emphasis: { focus: 'none' },
                connectNulls: false,
                barMaxWidth: 14,
                barCategoryGap: '35%',
            };
        }),
    };
});
// A new option resets the chart's cursor: take the brush again after it draws.
watch(option, () => (brushOn.value = false));
</script>

<template>
    <!-- vue-echarts sizes the chart at 100% with unlayered CSS, which wins over Tailwind utilities: the wrapper sets the size. -->
    <div
        class="w-full"
        :class="[height, { 'cursor-crosshair': selectable }]"
        :title="selectable ? 'Drag across the chart to show that range' : undefined"
    >
        <VChart
            ref="chart"
            :option="option"
            @finished="enableBrush"
            @brush-end="onBrushEnd"
            :init-options="{ renderer: 'svg' }"
            autoresize
            class="h-full w-full"
            role="img"
            :aria-label="label"
        />
    </div>
</template>
