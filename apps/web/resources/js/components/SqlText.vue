<script setup lang="ts">
import { computed } from 'vue';

import { formatSql, type TokenKind, tokenize } from '@/lib/sql';

// SQL coloured by token, always as text (never markup): on one line, cut with an ellipsis, or laid out with
// one clause per line.
const props = defineProps<{ text: string; format?: boolean }>();

const lines = computed(() => (props.format ? formatSql(props.text) : [tokenize(props.text.replace(/\s+/g, ' '))]));

const colors: Partial<Record<TokenKind, string>> = {
    keyword: 'text-data-p95',
    function: 'text-data-info',
    string: 'text-data-ok',
    identifier: 'text-data-ok',
    number: 'text-data-warn',
    param: 'text-data-warn',
    comment: 'text-muted-foreground italic',
    punct: 'text-muted-foreground',
};
</script>

<template>
    <code v-if="!format" class="block truncate font-mono text-xs"
        ><span v-for="(t, i) in lines[0]" :key="i" :class="colors[t.kind]">{{ t.text }}</span></code
    >
    <pre v-else class="overflow-x-auto font-mono text-xs leading-relaxed"><code><span
        v-for="(line, n) in lines"
        :key="n"
        class="block whitespace-pre"
    ><span v-for="(t, i) in line" :key="i" :class="colors[t.kind]">{{ t.text }}</span></span></code></pre>
</template>
