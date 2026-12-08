<script setup lang="ts">
import { computed, ref } from 'vue';

import Badge from '@/components/Badge.vue';
import type { Exception, Frame } from '@/types/issues';

const props = defineProps<{ exception: Exception }>();

const hasAppFrames = computed(() => props.exception.frames.some((f) => f.in_app));
const onlyApp = ref(hasAppFrames.value);
const frames = computed(() =>
    onlyApp.value ? props.exception.frames.filter((f) => f.in_app) : props.exception.frames,
);
// The innermost frame of the shown list starts open.
const open = ref(new Set<Frame>(frames.value.slice(0, 1)));

function toggle(frame: Frame) {
    const next = new Set(open.value);
    if (!next.delete(frame)) {
        next.add(frame);
    }
    open.value = next;
}

function hasContext(frame: Frame) {
    return frame.context_line !== null || frame.pre_context.length > 0 || frame.post_context.length > 0;
}

/** Context lines with their numbers; the error line is the frame's line. */
function lines(frame: Frame) {
    const first = frame.line - frame.pre_context.length;
    return [
        ...frame.pre_context.map((text, i) => ({ n: first + i, text, current: false })),
        ...(frame.context_line === null ? [] : [{ n: frame.line, text: frame.context_line, current: true }]),
        ...frame.post_context.map((text, i) => ({ n: frame.line + 1 + i, text, current: false })),
    ];
}
</script>

<template>
    <section class="flex flex-col gap-3">
        <header class="flex flex-wrap items-start justify-between gap-2">
            <div class="min-w-0">
                <h3 class="flex items-center gap-2 font-semibold">
                    <span class="break-all">{{ exception.type || 'Exception' }}</span>
                    <Badge v-if="exception.handled === true" tone="green">handled</Badge>
                    <Badge v-else-if="exception.handled === false" tone="red">unhandled</Badge>
                    <Badge v-if="exception.mechanism">{{ exception.mechanism }}</Badge>
                </h3>
                <p class="mt-1 text-sm break-words whitespace-pre-wrap">{{ exception.value }}</p>
            </div>
            <label v-if="hasAppFrames" class="flex items-center gap-2 text-sm whitespace-nowrap">
                <input v-model="onlyApp" type="checkbox" class="rounded border-gray-300 dark:border-gray-700" />
                Only app frames
            </label>
        </header>

        <ol
            class="divide-y divide-gray-200 rounded-md border border-gray-200 dark:divide-gray-800 dark:border-gray-800"
        >
            <li v-for="(frame, i) in frames" :key="i">
                <button
                    type="button"
                    class="flex w-full items-start gap-2 px-3 py-2 text-left font-mono text-xs hover:bg-gray-50 disabled:cursor-default dark:hover:bg-gray-900"
                    :class="{ 'text-gray-500': !frame.in_app }"
                    :disabled="!hasContext(frame)"
                    :aria-expanded="hasContext(frame) ? open.has(frame) : undefined"
                    @click="toggle(frame)"
                >
                    <span class="break-all">
                        <span class="font-semibold">{{ frame.file || '?' }}</span>
                        <template v-if="frame.function"> in {{ frame.function }}</template>
                        <template v-if="frame.line">
                            at line {{ frame.line
                            }}<template v-if="frame.column">:{{ frame.column }}</template></template
                        >
                    </span>
                </button>
                <pre
                    v-if="open.has(frame) && hasContext(frame)"
                    class="overflow-x-auto bg-gray-50 py-2 font-mono text-xs dark:bg-gray-900"
                ><code><span
                    v-for="line in lines(frame)"
                    :key="line.n"
                    class="block px-3"
                    :class="{ 'bg-red-100 dark:bg-red-950': line.current }"
                ><span class="mr-4 inline-block w-10 text-right text-gray-500 select-none">{{ line.n }}</span>{{ line.text }}</span></code></pre>
            </li>
            <li v-if="!frames.length" class="px-3 py-2 text-sm text-gray-600 dark:text-gray-400">No frames.</li>
        </ol>
        <p v-if="exception.frames_omitted" class="text-xs text-gray-600 dark:text-gray-400">
            {{ exception.frames_omitted }} more frames not shown.
        </p>
    </section>
</template>
