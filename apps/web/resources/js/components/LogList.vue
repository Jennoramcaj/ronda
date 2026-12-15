<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';
import { ChevronRight } from '@lucide/vue';
import { computed, ref } from 'vue';

import Badge from '@/components/Badge.vue';
import PairsTable from '@/components/PairsTable.vue';
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { absolute } from '@/lib/time';
import { type LogRow, logLevelTones } from '@/types/logs';

// Logs as a list: level, time, the body on one line (expandable), environment; a log opens its details.
// Bodies and attributes are text, never HTML.
const props = withDefaults(defineProps<{ logs: LogRow[]; showEnvironment?: boolean; showTraceLink?: boolean }>(), {
    showEnvironment: true,
    showTraceLink: true,
});

const org = usePage().props.organization!;
const expanded = ref<Set<string>>(new Set());
const selected = ref<LogRow | null>(null);
const open = computed({
    get: () => selected.value !== null,
    set: (v: boolean) => {
        if (!v) selected.value = null;
    },
});

function toggle(id: string) {
    const next = new Set(expanded.value);
    if (!next.delete(id)) next.add(id);
    expanded.value = next;
}

const time = (ts: string) =>
    new Date(ts).toLocaleTimeString(undefined, {
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        fractionalSecondDigits: 3,
    } as Intl.DateTimeFormatOptions);

// Inside a project, its trace page keeps the project's navigation.
const project = usePage().props.currentProject;
const traceUrl = (l: LogRow, span = false) =>
    `/orgs/${org.slug}${project ? `/projects/${project.slug}` : ''}/traces/${l.trace_id}?ts=${Math.floor(new Date(l.ts).getTime() / 1000)}${span && l.span_id ? `&span=${l.span_id}` : ''}`;

const fields = computed(() => {
    const l = selected.value;
    if (!l) return [];
    return [
        { key: 'time', value: absolute(l.ts) },
        { key: 'level', value: l.level },
        { key: 'environment', value: l.environment || '(none)' },
        { key: 'release', value: l.release || '—' },
        { key: 'template', value: l.template || '—' },
        { key: 'trace', value: l.trace_id || '—' },
        { key: 'span', value: l.span_id || '—' },
    ];
});
const attributes = computed(() =>
    Object.entries(selected.value?.attributes ?? {})
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([key, value]) => ({ key, value: value === null ? 'null' : String(value) })),
);
</script>

<template>
    <ul class="divide-y overflow-hidden rounded-xl border bg-card text-[13px]" aria-label="Logs">
        <li v-for="l in props.logs" :key="l.id" class="hover:bg-muted/40">
            <div class="flex items-start gap-2 px-3 py-1.5">
                <button
                    type="button"
                    class="mt-0.5 shrink-0 text-muted-foreground hover:text-foreground"
                    :aria-label="expanded.has(l.id) ? 'Collapse' : 'Expand'"
                    :aria-expanded="expanded.has(l.id)"
                    @click="toggle(l.id)"
                >
                    <ChevronRight class="size-3.5 transition-transform" :class="{ 'rotate-90': expanded.has(l.id) }" />
                </button>
                <Badge :tone="logLevelTones[l.level] ?? 'gray'" class="w-12 justify-center">{{ l.level }}</Badge>
                <time
                    :datetime="l.ts"
                    :title="absolute(l.ts)"
                    class="shrink-0 font-mono text-xs text-muted-foreground"
                    >{{ time(l.ts) }}</time
                >
                <button
                    type="button"
                    class="min-w-0 flex-1 cursor-pointer text-left font-mono"
                    :class="expanded.has(l.id) ? 'break-all whitespace-pre-wrap' : 'truncate'"
                    @click="selected = l"
                >
                    {{ l.body }}
                </button>
                <span v-if="showEnvironment && l.environment" class="shrink-0 text-xs text-muted-foreground">{{
                    l.environment
                }}</span>
            </div>
        </li>
        <li v-if="!props.logs.length" class="px-4 py-8 text-center text-sm text-muted-foreground">
            <slot name="empty">No logs.</slot>
        </li>
    </ul>

    <Sheet v-model:open="open">
        <SheetContent class="w-full gap-0 overflow-y-auto sm:max-w-xl">
            <template v-if="selected">
                <SheetHeader class="border-b">
                    <SheetTitle class="flex items-center gap-2">
                        <Badge :tone="logLevelTones[selected.level] ?? 'gray'">{{ selected.level }}</Badge>
                        Log
                    </SheetTitle>
                    <SheetDescription>{{ absolute(selected.ts) }}</SheetDescription>
                </SheetHeader>
                <div class="flex flex-col gap-5 p-4">
                    <pre
                        class="rounded-lg border bg-muted/40 p-3 font-mono text-[13px] break-all whitespace-pre-wrap"
                        >{{ selected.body }}</pre>
                    <div v-if="showTraceLink && selected.trace_id" class="flex flex-wrap gap-2 text-sm">
                        <Link :href="traceUrl(selected)" class="hover:underline">Open the trace</Link>
                        <Link v-if="selected.span_id" :href="traceUrl(selected, true)" class="hover:underline"
                            >Open the span</Link
                        >
                    </div>
                    <PairsTable :pairs="fields" />
                    <section>
                        <h3 class="mb-2 text-sm font-semibold">Attributes</h3>
                        <PairsTable v-if="attributes.length" :pairs="attributes" />
                        <p v-else class="text-sm text-muted-foreground">None.</p>
                    </section>
                </div>
            </template>
        </SheetContent>
    </Sheet>
</template>
