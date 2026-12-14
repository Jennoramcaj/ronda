<script setup lang="ts">
import { Head } from '@inertiajs/vue3';

import Badge from '@/components/Badge.vue';
import DataTable from '@/components/DataTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import { bytes } from '@/types/admin';

defineProps<{
    tables: {
        name: string;
        aggregate: boolean;
        total_bytes: number;
        before_compression_bytes: number | null;
        after_compression_bytes: number | null;
        uncompressed_bytes: number;
        chunks: number;
        compressed_chunks: number;
        oldest: string | null;
        newest: string | null;
    }[];
    databaseBytes: number;
    elapsedMs: number;
}>();

const ratio = (before: number | null, after: number | null) =>
    before && after ? `${(before / after).toFixed(1)}×` : '—';
const day = (t: string | null) => (t ? new Date(t).toLocaleDateString() : '—');
</script>

<template>
    <Head title="Storage" />
    <PageHeader
        title="Storage"
        :description="`The database takes ${bytes(databaseBytes)}. Space per hypertable and continuous aggregate, indexes included.`"
    />
    <DataTable :columns="['Table', 'Total', 'Compressed', 'Uncompressed', 'Ratio', 'Chunks', 'Covers']">
        <tr v-for="t in tables" :key="t.name">
            <td class="px-4 py-2 font-mono text-xs">
                {{ t.name }} <Badge v-if="t.aggregate" tone="gray">aggregate</Badge>
            </td>
            <td class="px-4 py-2 tabular-nums">{{ bytes(t.total_bytes) }}</td>
            <td class="px-4 py-2 tabular-nums">{{ bytes(t.after_compression_bytes) }}</td>
            <td class="px-4 py-2 tabular-nums">{{ bytes(t.uncompressed_bytes) }}</td>
            <td class="px-4 py-2 tabular-nums" title="Size before compression over size after">
                {{ ratio(t.before_compression_bytes, t.after_compression_bytes) }}
            </td>
            <td class="px-4 py-2 tabular-nums">{{ t.chunks }} ({{ t.compressed_chunks }} compressed)</td>
            <td class="px-4 py-2 whitespace-nowrap">{{ t.chunks ? `${day(t.oldest)} – ${day(t.newest)}` : '—' }}</td>
        </tr>
    </DataTable>
    <p class="mt-2 text-xs text-muted-foreground">Read in {{ elapsedMs }} ms.</p>
</template>
