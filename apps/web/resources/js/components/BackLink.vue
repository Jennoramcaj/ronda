<script setup lang="ts">
import { Link } from '@inertiajs/vue3';
import { ArrowLeft } from '@lucide/vue';

defineProps<{ href: string; label: string }>();
</script>

<template>
    <Link :href="href" class="mb-1 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground">
        <ArrowLeft class="size-3.5" /> {{ label }}
    </Link>
</template>
