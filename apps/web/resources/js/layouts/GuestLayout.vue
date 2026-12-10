<script setup lang="ts">
import { usePage } from '@inertiajs/vue3';

import BrandMark from '@/components/BrandMark.vue';
import StatusMessage from '@/components/StatusMessage.vue';

const page = usePage();
</script>

<template>
    <div class="grid min-h-screen lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]">
        <!-- The round of the night watch: arcs of a lantern's light over the dark, the one ornament of the app. -->
        <aside
            class="relative hidden overflow-hidden bg-[#0b1422] p-10 text-[#e4e9f1] lg:flex lg:flex-col lg:justify-between"
        >
            <svg
                class="pointer-events-none absolute -right-40 -bottom-40 size-[44rem] opacity-90"
                viewBox="0 0 400 400"
                fill="none"
                aria-hidden="true"
            >
                <circle cx="200" cy="200" r="190" stroke="#1c2a42" stroke-width="1" />
                <circle cx="200" cy="200" r="150" stroke="#1c2a42" stroke-width="1" />
                <circle cx="200" cy="200" r="110" stroke="#1c2a42" stroke-width="1" />
                <circle cx="200" cy="200" r="70" stroke="#1c2a42" stroke-width="1" />
                <path d="M200 10a190 190 0 0 1 190 190" stroke="#f2b03d" stroke-width="2" stroke-linecap="round" />
                <path
                    d="M200 90a110 110 0 0 1 110 110"
                    stroke="#f2b03d"
                    stroke-opacity=".5"
                    stroke-width="2"
                    stroke-linecap="round"
                />
                <circle cx="200" cy="200" r="7" fill="#f2b03d" />
            </svg>
            <p class="relative flex items-center gap-2 text-lg font-semibold tracking-tight">
                <BrandMark /> {{ page.props.name }}
            </p>
            <div class="relative max-w-sm">
                <p class="text-2xl leading-snug font-semibold tracking-tight">
                    Errors and performance of your apps, on your own server.
                </p>
                <p class="mt-3 text-sm text-[#8b98ad]">
                    Issues, slow routes and queries, N+1 and traces, from the Sentry SDKs you already use.
                </p>
            </div>
        </aside>
        <div class="flex flex-col items-center justify-center gap-6 px-4 py-12">
            <p class="flex items-center gap-2 text-lg font-semibold tracking-tight lg:hidden">
                <BrandMark /> {{ page.props.name }}
            </p>
            <main class="flex w-full max-w-sm flex-col gap-4">
                <StatusMessage />
                <div class="rounded-xl border bg-card p-6 shadow-xs">
                    <slot />
                </div>
            </main>
        </div>
    </div>
</template>
