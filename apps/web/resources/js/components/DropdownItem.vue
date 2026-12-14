<script setup lang="ts">
import { Link } from '@inertiajs/vue3';

import { DropdownMenuItem } from '@/components/ui/dropdown-menu';

defineProps<{ href: string; method?: 'get' | 'post'; active?: boolean }>();
</script>

<template>
    <DropdownMenuItem as-child>
        <Link
            :href="href"
            :method="method ?? 'get'"
            :as="method === 'post' ? 'button' : 'a'"
            class="flex w-full items-center justify-between gap-2"
            :class="{ 'font-medium': active }"
        >
            <slot />
        </Link>
    </DropdownMenuItem>
</template>
