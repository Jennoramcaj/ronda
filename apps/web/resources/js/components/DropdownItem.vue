<script setup lang="ts">
import { Link } from '@inertiajs/vue3';
import { DropdownMenuItem } from 'reka-ui';

defineProps<{ href: string; method?: 'get' | 'post'; active?: boolean }>();
</script>

<template>
    <DropdownMenuItem as-child>
        <Link
            :href="href"
            :method="method ?? 'get'"
            :as="method === 'post' ? 'button' : 'a'"
            class="flex w-full cursor-pointer items-center justify-between gap-2 rounded px-2 py-1.5 text-left outline-none data-highlighted:bg-gray-100 dark:data-highlighted:bg-gray-800"
            :class="{ 'font-medium': active }"
        >
            <slot />
        </Link>
    </DropdownMenuItem>
</template>
