<script setup lang="ts">
import BrandMark from '@/components/BrandMark.vue';

defineProps<{
    error: {
        status: number;
        message: string;
    };
}>();
</script>

<template>
    <div class="flex min-h-screen flex-col items-center justify-center gap-6 bg-background px-6 text-foreground">
        <BrandMark />
        <main class="flex items-center gap-4">
            <span class="border-r pr-4 text-2xl font-semibold tabular-nums">{{ error.status }}</span>
            <p class="text-sm text-muted-foreground">{{ error.message }}</p>
        </main>
        <a href="/" class="text-sm text-muted-foreground underline hover:text-foreground">Back to Ronda</a>
    </div>
</template>
