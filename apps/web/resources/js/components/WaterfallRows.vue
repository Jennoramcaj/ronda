<script setup lang="ts">
import { ref } from 'vue';

import WaterfallRows from '@/components/WaterfallRows.vue';
import { duration, type WaterfallRow } from '@/types/performance';

// Rows of the trace waterfall, as the backend built them: this component only draws.
defineProps<{ rows: WaterfallRow[]; total: number; selected: string }>();
const emit = defineEmits<{ select: [row: WaterfallRow] }>();

const expanded = ref<Set<string>>(new Set());
function toggle(id: string) {
    const next = new Set(expanded.value);
    if (!next.delete(id)) {
        next.add(id);
    }
    expanded.value = next;
}

/** The colour of an op family: db, http, cache, view, queue, other; transactions apart. */
function family(row: WaterfallRow): string {
    if (row.kind === 'transaction') return 'bg-emerald-500';
    const op = row.op;
    if (op.startsWith('db')) return 'bg-indigo-500';
    if (op.startsWith('http') || op.startsWith('resource')) return 'bg-sky-500';
    if (op.startsWith('cache')) return 'bg-amber-500';
    if (op.startsWith('view') || op.startsWith('ui') || op.startsWith('render')) return 'bg-purple-500';
    if (op.startsWith('queue')) return 'bg-pink-500';
    return 'bg-gray-400';
}

const pct = (ms: number, total: number) => `${Math.max(0, (ms / total) * 100)}%`;
</script>

<template>
    <template v-for="row in rows" :key="row.id">
        <div
            class="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_5rem] items-center gap-2 border-b border-gray-100 text-xs hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-gray-900"
            :class="{ 'bg-indigo-50 dark:bg-indigo-950/40': row.id === selected }"
        >
            <button
                type="button"
                class="flex min-w-0 items-center gap-1 py-1 text-left"
                :style="{ paddingLeft: `${Math.min(row.depth, 24) * 12 + 4}px` }"
                :aria-label="`${row.op} ${row.description}`"
                @click="row.repeat ? toggle(row.id) : emit('select', row)"
            >
                <span v-if="row.repeat" class="shrink-0 font-mono text-gray-500" aria-hidden="true">{{
                    expanded.has(row.id) ? '▾' : '▸'
                }}</span>
                <span
                    class="shrink-0 font-medium"
                    :class="row.kind === 'transaction' ? 'text-emerald-700 dark:text-emerald-300' : ''"
                    >{{ row.op }}</span
                >
                <span class="truncate font-mono text-gray-600 dark:text-gray-400" :title="row.description">{{
                    row.description
                }}</span>
                <span
                    v-if="row.repeat"
                    class="shrink-0 rounded bg-amber-100 px-1 font-semibold text-amber-800 dark:bg-amber-950 dark:text-amber-200"
                    >× {{ row.repeat }}</span
                >
                <span v-if="row.parent_missing" class="shrink-0 text-gray-500 italic">parent missing</span>
                <span
                    v-if="row.errors.length"
                    class="shrink-0 rounded-full bg-red-600 px-1.5 text-white"
                    :title="row.errors.map((e) => e.title).join('\n')"
                    >{{ row.errors.length }} error{{ row.errors.length > 1 ? 's' : '' }}</span
                >
            </button>
            <div class="relative h-3" aria-hidden="true">
                <div
                    class="absolute top-0 h-3 min-w-px rounded-sm"
                    :class="family(row)"
                    :style="{ left: pct(row.offset_ms, total), width: pct(row.duration_ms, total) }"
                />
            </div>
            <span class="pr-2 text-right tabular-nums">{{ duration(row.duration_ms) }}</span>
        </div>
        <WaterfallRows
            v-if="row.repeat && expanded.has(row.id)"
            :rows="row.members"
            :total="total"
            :selected="selected"
            @select="emit('select', $event)"
        />
    </template>
</template>
