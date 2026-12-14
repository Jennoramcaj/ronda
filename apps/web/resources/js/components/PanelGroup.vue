<script setup lang="ts">
import { Link } from '@inertiajs/vue3';
import { ArrowUpRight } from '@lucide/vue';
import type { Component } from 'vue';

// A section of the dashboard: a titled frame around its panels, with a link to the full view.
defineProps<{ title: string; icon: Component; href?: string; linkLabel?: string }>();
</script>

<template>
    <section class="rounded-2xl border bg-muted/20 p-2" :aria-label="title">
        <header class="flex items-center justify-between gap-4 px-2 pt-1 pb-3">
            <h2 class="flex items-center gap-2.5 text-base font-semibold">
                <span class="flex size-7 items-center justify-center rounded-md border bg-card">
                    <component :is="icon" class="size-4 text-muted-foreground" />
                </span>
                {{ title }}
            </h2>
            <Link
                v-if="href"
                :href="href"
                class="inline-flex h-8 items-center gap-1.5 rounded-md border bg-card px-3 text-sm text-muted-foreground hover:text-foreground"
            >
                {{ linkLabel ?? title }} <ArrowUpRight class="size-3.5" />
            </Link>
        </header>
        <slot />
    </section>
</template>
