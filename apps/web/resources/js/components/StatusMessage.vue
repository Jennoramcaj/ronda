<script setup lang="ts">
import { usePage } from '@inertiajs/vue3';
import { CircleCheck } from '@lucide/vue';
import { computed } from 'vue';

const page = usePage();
const message = computed(() => page.flash.status ?? page.props.status);
</script>

<template>
    <p
        v-if="message"
        role="status"
        class="flex items-center gap-2 rounded-lg border border-data-ok/30 bg-data-ok/10 px-3 py-2 text-sm"
    >
        <CircleCheck class="size-4 shrink-0 text-data-ok" />
        {{ message }}
    </p>
</template>
