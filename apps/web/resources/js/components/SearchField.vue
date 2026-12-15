<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { Search } from '@lucide/vue';
import { ref, watch } from 'vue';

// Searches a list on the server: the text goes in the query string as `query`, a moment after typing.
const props = defineProps<{ query: string; placeholder: string }>();

const page = usePage();
const text = ref(props.query);
let timer: ReturnType<typeof setTimeout> | undefined;

watch(text, (value) => {
    clearTimeout(timer);
    timer = setTimeout(() => {
        const url = new URL(page.url, 'http://localhost');
        url.searchParams.delete('page'); // a page of the results before
        if (value.trim()) {
            url.searchParams.set('query', value.trim());
        } else {
            url.searchParams.delete('query');
        }
        router.get(url.pathname + url.search, {}, { preserveState: true, preserveScroll: true, replace: true });
    }, 300);
});
</script>

<template>
    <div class="relative w-full sm:w-72">
        <Search class="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <input
            v-model="text"
            type="search"
            :aria-label="placeholder"
            :placeholder="placeholder"
            class="h-9 w-full rounded-md border border-input bg-card pr-3 pl-8 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
        />
    </div>
</template>
