<script setup lang="ts">
import { ChevronRight } from '@lucide/vue';
import { ref } from 'vue';

import WaterfallRows from '@/components/WaterfallRows.vue';
import { opColor } from '@/lib/ops';
import { duration, type WaterfallRow } from '@/types/performance';

// Rows of the trace waterfall, as the backend built them: this component only draws.
// logCounts: the logs of each span, by span id.
defineProps<{ rows: WaterfallRow[]; total: number; selected: string; logCounts?: Record<string, number> }>();
const emit = defineEmits<{ select: [row: WaterfallRow] }>();

const expanded = ref<Set<string>>(new Set());
function toggle(id: string) {
    const next = new Set(expanded.value);
    if (!next.delete(id)) {
        next.add(id);
    }
    expanded.value = next;
}

const pct = (ms: number, total: number) => `${Math.max(0, (ms / total) * 100)}%`;
</script>

<template>
    <template v-for="row in rows" :key="row.id">
        <div
            class="group grid grid-cols-[minmax(0,5fr)_minmax(0,7fr)_5.5rem] items-center border-b border-border/60 text-xs last:border-b-0 hover:bg-muted/40"
            :class="{ 'bg-primary/10 hover:bg-primary/10': row.id === selected }"
        >
            <button
                type="button"
                class="flex min-w-0 cursor-pointer items-center gap-1.5 py-1.5 pr-2 text-left"
                :style="{ paddingLeft: `${Math.min(row.depth, 24) * 14 + 12}px` }"
                :aria-label="`${row.op} ${row.description}`"
                :aria-expanded="row.repeat ? expanded.has(row.id) : undefined"
                @click="row.repeat ? toggle(row.id) : emit('select', row)"
            >
                <ChevronRight
                    v-if="row.repeat"
                    class="size-3.5 shrink-0 text-muted-foreground transition-transform"
                    :class="{ 'rotate-90': expanded.has(row.id) }"
                />
                <span class="size-2 shrink-0 rounded-sm" :style="{ background: opColor(row) }" aria-hidden="true" />
                <span class="shrink-0" :class="row.kind === 'transaction' ? 'font-semibold' : 'font-medium'">{{
                    row.op
                }}</span>
                <span class="truncate font-mono text-muted-foreground" :title="row.description">{{
                    row.description
                }}</span>
                <span v-if="row.repeat" class="shrink-0 rounded bg-data-warn/15 px-1.5 font-semibold text-data-warn"
                    >× {{ row.repeat }}</span
                >
                <span v-if="row.parent_missing" class="shrink-0 text-muted-foreground italic">parent missing</span>
                <span
                    v-if="logCounts?.[row.id]"
                    class="shrink-0 rounded-full bg-data-info/15 px-1.5 font-medium text-data-info"
                    :title="`${logCounts[row.id]} log${logCounts[row.id] > 1 ? 's' : ''} on this span`"
                    >{{ logCounts[row.id] }} log{{ logCounts[row.id] > 1 ? 's' : '' }}</span
                >
                <span
                    v-if="row.errors.length"
                    class="shrink-0 rounded-full bg-data-error px-1.5 font-medium text-white"
                    :title="row.errors.map((e) => e.title).join('\n')"
                    >{{ row.errors.length }} error{{ row.errors.length > 1 ? 's' : '' }}</span
                >
            </button>
            <div class="relative h-6 border-l border-border/60" aria-hidden="true">
                <div
                    class="absolute top-1/2 h-2.5 min-w-[2px] -translate-y-1/2 rounded-[3px]"
                    :style="{
                        left: pct(row.offset_ms, total),
                        width: pct(row.duration_ms, total),
                        background: opColor(row),
                    }"
                />
            </div>
            <span class="pr-4 text-right text-muted-foreground tabular-nums group-hover:text-foreground">{{
                duration(row.duration_ms)
            }}</span>
        </div>
        <WaterfallRows
            v-if="row.repeat && expanded.has(row.id)"
            :rows="row.members"
            :total="total"
            :selected="selected"
            :log-counts="logCounts"
            @select="emit('select', $event)"
        />
    </template>
</template>
