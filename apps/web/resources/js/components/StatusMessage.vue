<script setup lang="ts">
import { usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

const page = usePage();
const message = computed(() => page.flash.status ?? page.props.status);
</script>

<template>
    <p
        v-if="message"
        role="status"
        class="rounded-md border border-indigo-200 bg-indigo-50 px-3 py-2 text-sm text-indigo-900 dark:border-indigo-900 dark:bg-indigo-950 dark:text-indigo-100"
    >
        {{ message }}
    </p>
</template>
