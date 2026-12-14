<script setup lang="ts">
// An HTTP method, coloured by what it does: reads muted, writes green, deletes red, updates amber.
const props = defineProps<{ method: string }>();

const tone = (m: string) =>
    m === 'POST'
        ? 'text-data-ok'
        : m === 'DELETE'
          ? 'text-data-error'
          : m === 'PUT' || m === 'PATCH'
            ? 'text-data-warn'
            : 'text-muted-foreground';
</script>

<template>
    <span class="font-mono text-xs font-semibold" :class="tone(props.method)">{{ props.method || '—' }}</span>
</template>
