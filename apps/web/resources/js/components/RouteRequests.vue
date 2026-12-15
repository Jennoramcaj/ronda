<script setup lang="ts">
import { Link, router, usePage } from '@inertiajs/vue3';
import { Globe } from '@lucide/vue';
import { computed } from 'vue';

import MethodTag from '@/components/MethodTag.vue';
import SearchField from '@/components/SearchField.vue';
import Segmented from '@/components/Segmented.vue';
import { duration, type RequestCounts, type RequestFilter, type RequestRow, type Stats } from '@/types/performance';

// The requests of a route, newest first: slower than one of its measures, of a status class, with a text in
// their URL, 50 a page. Each opens its trace, with its headers, user, queries and cache.
const props = defineProps<{
    requests: RequestRow[];
    counts: RequestCounts;
    filter: RequestFilter;
    more: boolean;
    stats: Stats;
    query: string;
    trace: (id: string, ts: string) => string;
}>();

const page = usePage();
function set(key: string, value: string | number) {
    const url = new URL(page.url, 'http://localhost');
    if (value) {
        url.searchParams.set(key, String(value));
    } else {
        url.searchParams.delete(key);
    }
    if (key !== 'page') {
        url.searchParams.delete('page');
    }
    router.get(url.pathname + url.search, {}, { preserveScroll: true, preserveState: true });
}

const slower = computed({ get: () => props.filter.slower, set: (v: string) => set('slower', v) });
const status = computed({ get: () => props.filter.status, set: (v: string) => set('status', v) });
const total = computed(() => props.counts.ok + props.counts['4xx'] + props.counts['5xx']);

const when = (iso: string) =>
    new Date(iso).toLocaleString(undefined, {
        day: 'numeric',
        month: 'short',
        year: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
    });
const statusColor = (s: number | null) =>
    s === null ? 'text-muted-foreground' : s >= 500 ? 'text-data-error' : s >= 400 ? 'text-data-warn' : 'text-data-ok';
const durationColor = (ms: number) =>
    props.stats.p99 != null && ms >= props.stats.p99
        ? 'text-data-error'
        : props.stats.p95 != null && ms >= props.stats.p95
          ? 'text-data-warn'
          : '';
</script>

<template>
    <section class="flex flex-col gap-2" aria-label="Requests">
        <div class="flex flex-wrap items-center gap-2">
            <h2 class="mr-auto flex items-center gap-2 text-base font-semibold">
                <Globe class="size-4 text-muted-foreground" />
                {{ total.toLocaleString('en') }} Requests
            </h2>
            <SearchField :query="query" placeholder="Search requests by URL" />
            <Segmented
                v-model="slower"
                label="Duration"
                :options="[
                    { value: '', label: 'All' },
                    { value: 'avg', label: '≥ Avg' },
                    { value: 'p50', label: '≥ P50' },
                    { value: 'p95', label: '≥ P95' },
                    { value: 'p99', label: '≥ P99' },
                ]"
            />
            <Segmented
                v-model="status"
                label="Status"
                :options="[
                    { value: '', label: 'All' },
                    { value: 'ok', label: '1/2/3xx', count: counts.ok },
                    { value: '4xx', label: '4xx', count: counts['4xx'] },
                    { value: '5xx', label: '5xx', count: counts['5xx'] },
                ]"
            />
        </div>
        <div class="overflow-x-auto rounded-xl border bg-card">
            <table class="w-full text-left text-sm">
                <thead
                    class="border-b bg-muted/40 font-mono text-[11px] tracking-wider text-muted-foreground uppercase"
                >
                    <tr>
                        <th scope="col" class="px-4 py-2.5 font-medium">Date</th>
                        <th scope="col" class="px-3 py-2.5 font-medium">Method</th>
                        <th scope="col" class="w-full px-3 py-2.5 font-medium">URL</th>
                        <th scope="col" class="px-3 py-2.5 font-medium">User</th>
                        <th scope="col" class="px-3 py-2.5 text-right font-medium">Status</th>
                        <th scope="col" class="px-4 py-2.5 text-right font-medium">Duration</th>
                    </tr>
                </thead>
                <tbody class="divide-y">
                    <tr v-for="r in requests" :key="r.trace_id + r.ts" class="transition-colors hover:bg-muted/40">
                        <td class="px-4 py-2.5 text-xs whitespace-nowrap">
                            <Link :href="trace(r.trace_id, r.ts)" class="hover:underline">{{ when(r.ts) }}</Link>
                        </td>
                        <td class="px-3 py-2.5"><MethodTag :method="r.method" /></td>
                        <td class="max-w-0 px-3 py-2.5">
                            <Link
                                :href="trace(r.trace_id, r.ts)"
                                class="block truncate font-mono text-xs hover:underline"
                                :title="r.url"
                                >{{ r.url || '—' }}</Link
                            >
                        </td>
                        <td class="max-w-48 truncate px-3 py-2.5 text-xs text-muted-foreground" :title="r.user">
                            {{ r.user || 'Guest' }}
                        </td>
                        <td class="px-3 py-2.5 text-right font-mono tabular-nums" :class="statusColor(r.http_status)">
                            {{ r.http_status ?? '—' }}
                        </td>
                        <td
                            class="px-4 py-2.5 text-right font-mono whitespace-nowrap tabular-nums"
                            :class="durationColor(r.duration_ms)"
                        >
                            {{ duration(r.duration_ms) }}
                        </td>
                    </tr>
                    <tr v-if="!requests.length">
                        <td colspan="6" class="px-4 py-8 text-center text-sm text-muted-foreground">
                            No requests match.
                        </td>
                    </tr>
                </tbody>
            </table>
        </div>
        <nav v-if="filter.page > 1 || more" class="flex items-center justify-end gap-2 text-sm" aria-label="Pages">
            <span class="text-muted-foreground">Page {{ filter.page }}</span>
            <button
                type="button"
                class="h-8 rounded-md border px-3 disabled:opacity-40"
                :disabled="filter.page <= 1"
                @click="set('page', filter.page - 1)"
            >
                Newer
            </button>
            <button
                type="button"
                class="h-8 rounded-md border px-3 disabled:opacity-40"
                :disabled="!more"
                @click="set('page', filter.page + 1)"
            >
                Older
            </button>
        </nav>
    </section>
</template>
