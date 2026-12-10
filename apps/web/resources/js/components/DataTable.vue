<script setup lang="ts">
defineProps<{ columns: string[] }>();
</script>

<template>
    <div class="overflow-x-auto rounded-xl border bg-card">
        <table class="w-full text-left text-sm">
            <thead class="border-b bg-muted/40 text-xs text-muted-foreground">
                <tr>
                    <th
                        v-for="column in columns"
                        :key="column"
                        scope="col"
                        class="px-4 py-2.5 font-medium whitespace-nowrap"
                    >
                        {{ column }}
                    </th>
                </tr>
            </thead>
            <tbody class="divide-y [&>tr]:transition-colors [&>tr:hover]:bg-muted/40">
                <slot />
            </tbody>
        </table>
    </div>
</template>
