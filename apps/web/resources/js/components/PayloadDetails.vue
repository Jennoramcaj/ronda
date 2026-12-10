<script setup lang="ts">
import Card from '@/components/Card.vue';
import PairsTable from '@/components/PairsTable.vue';
import type { PayloadDetails } from '@/types/issues';

// Request, user, tags and contexts of an event or a transaction: all text. `only` picks the
// request, or the rest (for a side column).
withDefaults(defineProps<{ details: PayloadDetails; only?: 'request' | 'context' }>(), { only: undefined });
</script>

<template>
    <Card v-if="details.request && only !== 'context'" title="Request">
        <p class="mb-3 font-mono text-sm break-all">
            <span v-if="details.request.method" class="mr-2 font-semibold">{{ details.request.method }}</span>
            <span>{{ details.request.url }}</span>
        </p>
        <h4 v-if="details.request.query.length" class="mt-3 mb-1 text-xs font-medium text-muted-foreground">Query</h4>
        <PairsTable :pairs="details.request.query" />
        <h4 v-if="details.request.headers.length" class="mt-3 mb-1 text-xs font-medium text-muted-foreground">
            Headers
        </h4>
        <PairsTable :pairs="details.request.headers" />
        <template v-if="details.request.data">
            <h4 class="mt-3 mb-1 text-xs font-medium text-muted-foreground">Body</h4>
            <pre class="overflow-x-auto rounded-md bg-muted/50 p-3 font-mono text-xs whitespace-pre-wrap">{{
                details.request.data
            }}</pre>
        </template>
    </Card>

    <template v-if="only !== 'request'">
        <Card v-if="details.user.length" title="User"><PairsTable :pairs="details.user" /></Card>
        <Card v-if="details.tags.length" title="Tags"><PairsTable :pairs="details.tags" /></Card>
        <Card v-if="details.contexts.length" title="Contexts">
            <div class="flex flex-col gap-4">
                <section v-for="section in details.contexts" :key="section.name">
                    <h4 class="mb-1 text-xs font-medium text-muted-foreground">{{ section.name }}</h4>
                    <PairsTable :pairs="section.pairs" />
                </section>
            </div>
        </Card>
    </template>
</template>
