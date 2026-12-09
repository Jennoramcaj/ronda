<script setup lang="ts">
import { Head } from '@inertiajs/vue3';

import Card from '@/components/Card.vue';
import DataTable from '@/components/DataTable.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import type { TraceTransaction } from '@/types/performance';

defineProps<{
    project: { name: string; slug: string; platform: string };
    traceId: string;
    transactions: TraceTransaction[];
}>();
</script>

<template>
    <Head :title="`Trace · ${project.name}`" />
    <h1 class="text-xl font-semibold">Trace <span class="font-mono text-base">{{ traceId }}</span></h1>
    <Card title="Waterfall coming soon">
        <p class="text-sm text-gray-600 dark:text-gray-400">
            The spans of this trace, with the errors linked to it, will show here. For now, its transactions:
        </p>
    </Card>
    <DataTable :columns="['When', 'Transaction', 'Op', 'Status', 'Duration', 'Environment']">
        <tr v-for="t in transactions" :key="t.ts + t.name">
            <td class="px-4 py-2 text-xs whitespace-nowrap"><RelativeTime :at="t.ts" /></td>
            <td class="max-w-0 min-w-64 px-4 py-2 font-mono text-xs">
                <span class="block truncate">{{ t.http_method }} {{ t.name }}</span>
            </td>
            <td class="px-4 py-2 text-xs">{{ t.op }}</td>
            <td class="px-4 py-2 tabular-nums">{{ t.http_status ?? (t.status || '—') }}</td>
            <td class="px-4 py-2"><DurationBadge :ms="t.duration_ms" :slow="300" :very-slow="1000" /></td>
            <td class="px-4 py-2">{{ t.environment || '(none)' }}</td>
        </tr>
    </DataTable>
</template>
