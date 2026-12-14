<script setup lang="ts">
import { X } from '@lucide/vue';
import { computed } from 'vue';

import { resetRange, selectPreset } from '@/composables/useRange';
import type { Range } from '@/types/performance';

// The period of a view: its presets, and the custom range a selection on a chart chose, as text, with
// "Reset" back to the preset it came from. One component for every view with a period.
const props = withDefaults(
    defineProps<{
        periods: { value: string; label?: string }[];
        range: Range;
        /** The preset's name in the query string. */
        param?: string;
    }>(),
    { param: 'period' },
);

const when = (iso: string, withDay: boolean) =>
    new Date(iso).toLocaleString(undefined, {
        ...(withDay ? { day: 'numeric', month: 'short' } : {}),
        hour: '2-digit',
        minute: '2-digit',
    });
const customText = computed(() => {
    if (!props.range.custom) {
        return '';
    }
    const start = new Date(props.range.start);
    const end = new Date(props.range.end);
    const sameDay = start.toDateString() === end.toDateString();
    return `${when(props.range.start, true)} – ${when(props.range.end, !sameDay)}`;
});
</script>

<template>
    <div class="flex items-center gap-2">
        <div role="group" aria-label="Period" class="flex h-9 items-center gap-0.5 rounded-md border bg-card p-0.5">
            <button
                v-for="p in periods"
                :key="p.value"
                type="button"
                :aria-pressed="!range.custom && p.value === range.period"
                :title="p.label"
                class="h-full rounded px-2.5 font-mono text-xs uppercase transition-colors"
                :class="
                    !range.custom && p.value === range.period
                        ? 'bg-primary font-semibold text-primary-foreground'
                        : 'text-muted-foreground hover:bg-accent hover:text-foreground'
                "
                @click="selectPreset(param, p.value)"
            >
                {{ p.value }}
            </button>
        </div>
        <div
            v-if="range.custom"
            class="flex h-9 items-center gap-1 rounded-md border border-primary/60 bg-card pr-1 pl-3 text-xs"
        >
            <span class="font-mono tabular-nums">{{ customText }}</span>
            <button
                type="button"
                class="ml-1 flex h-7 items-center gap-1 rounded px-2 text-muted-foreground hover:bg-accent hover:text-foreground"
                :title="`Back to the last ${range.period}`"
                @click="resetRange()"
            >
                <X class="size-3.5" aria-hidden="true" />
                Reset
            </button>
        </div>
    </div>
</template>
