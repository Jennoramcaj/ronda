<script setup lang="ts">
import { Head, Link, router, usePage, usePoll } from '@inertiajs/vue3';
import { Search } from '@lucide/vue';
import { computed, defineAsyncComponent, ref, watch } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import PageHeader from '@/components/PageHeader.vue';
import DataTable from '@/components/DataTable.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SelectField from '@/components/SelectField.vue';
import SetupSnippet from '@/components/SetupSnippet.vue';
import {
    type CursorPage,
    environmentLabel,
    type IssueFilters,
    type IssueRow,
    type IssueStatus,
    levelTones,
    type Point,
} from '@/types/issues';

// ECharts is large: it loads with the deferred sparklines, after the list.
const Sparkline = defineAsyncComponent(() => import('@/components/Sparkline.vue'));

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    started: boolean;
    dsn?: string;
    filters?: IssueFilters;
    issues?: CursorPage<IssueRow>;
    environments?: string[];
    members?: { id: number; name: string }[];
    sparklines?: Record<number, Point[]>;
}>();

const page = usePage();
const org = page.props.organization!;
const base = computed(() => `/orgs/${org.slug}/projects/${props.project.slug}`);

const filters = ref<IssueFilters>({
    ...(props.filters ?? {
        status: 'unresolved',
        environment: '',
        period: 'all',
        query: '',
        sort: 'last_seen',
        assignee: '',
    }),
});
const search = ref(filters.value.query);

function apply() {
    const params = Object.fromEntries(
        Object.entries({ ...filters.value, query: search.value }).filter(([, v]) => v !== ''),
    );
    router.get(base.value, params, { preserveState: true, preserveScroll: true, replace: true });
}
watch(
    () => [
        filters.value.status,
        filters.value.environment,
        filters.value.period,
        filters.value.sort,
        filters.value.assignee,
    ],
    apply,
);

if (props.started) {
    usePoll(15000, { only: ['issues'] }, { background: 'pause' });
}

const selected = ref<Set<number>>(new Set());
const rows = computed(() => props.issues?.data ?? []);
watch(rows, (now) => {
    const ids = new Set(now.map((r) => r.id));
    selected.value = new Set([...selected.value].filter((id) => ids.has(id)));
});
const allSelected = computed(() => rows.value.length > 0 && selected.value.size === rows.value.length);

function toggle(id: number) {
    const next = new Set(selected.value);
    if (!next.delete(id)) {
        next.add(id);
    }
    selected.value = next;
}

function toggleAll() {
    selected.value = allSelected.value ? new Set() : new Set(rows.value.map((r) => r.id));
}

// Merging can't be undone: admins and owners, two issues or more, into the oldest.
const canMerge = computed(() => org.role !== 'member');
function merge() {
    const chosen = rows.value.filter((r) => selected.value.has(r.id));
    const stays = [...chosen].sort((a, b) => a.first_seen.localeCompare(b.first_seen) || a.id - b.id)[0];
    if (
        stays &&
        confirm(
            `Merge ${chosen.length} issues into "${stays.title}", the oldest? The others are deleted and their events, past and future, go to it. A merge can't be undone.`,
        )
    ) {
        router.post(
            `${base.value}/issues/merge`,
            { ids: chosen.map((r) => r.id) },
            { onSuccess: () => (selected.value = new Set()) },
        );
    }
}

function setStatus(status: IssueStatus) {
    router.put(
        `${base.value}/issues`,
        { ids: [...selected.value], status },
        { preserveScroll: true, onSuccess: () => (selected.value = new Set()) },
    );
}

// The select starts on its prompt and goes back to it after each assignment.
const assignTo = ref('');
watch(assignTo, (value) => {
    if (value === '') {
        return;
    }
    router.put(
        `${base.value}/issues/assignee`,
        { ids: [...selected.value], assignee_id: value === 'none' ? null : Number(value) },
        { preserveScroll: true, onSuccess: () => (selected.value = new Set()), onFinish: () => (assignTo.value = '') },
    );
});
const assignOptions = computed(() => [
    { value: '', label: 'Assign…' },
    { value: 'none', label: 'Nobody' },
    ...(props.members ?? []).map((m) => ({ value: String(m.id), label: m.name })),
]);
const assigneeOptions = computed(() => [
    { value: '', label: 'Anyone' },
    { value: 'me', label: 'Assigned to me' },
    { value: 'none', label: 'Unassigned' },
    ...(props.members ?? []).map((m) => ({ value: String(m.id), label: `Assigned to ${m.name}` })),
]);

const statusOptions = [
    { value: 'unresolved', label: 'Unresolved' },
    { value: 'resolved', label: 'Resolved' },
    { value: 'ignored', label: 'Ignored' },
    { value: 'all', label: 'Any status' },
];
const periodOptions = [
    { value: '24h', label: 'Seen in the last 24 hours' },
    { value: '7d', label: 'Seen in the last 7 days' },
    { value: '14d', label: 'Seen in the last 14 days' },
    { value: '30d', label: 'Seen in the last 30 days' },
    { value: 'all', label: 'Seen any time' },
];
const sortOptions = [
    { value: 'last_seen', label: 'Most recent first' },
    { value: 'first_seen', label: 'Newest issues first' },
    { value: 'times_seen', label: 'Most events first' },
];
const environmentOptions = computed(() => [
    { value: '', label: 'All environments' },
    ...(props.environments ?? []).map((e) => ({ value: e === '' ? '(none)' : e, label: environmentLabel(e) })),
]);
</script>

<template>
    <Head :title="project.name" />
    <PageHeader
        title="Issues"
        :description="started ? 'Errors grouped by their cause. The list refreshes on its own.' : undefined"
    />

    <template v-if="!started">
        <Card title="No events yet">
            <p class="text-sm text-muted-foreground">
                Set up the SDK with this project's DSN, then trigger an error. Issues show up here as events arrive.
            </p>
        </Card>
        <Card v-if="dsn" title="Send your first event">
            <p class="mb-4 font-mono text-sm break-all select-all">{{ dsn }}</p>
            <SetupSnippet :platform="project.platform" :dsn="dsn" />
        </Card>
    </template>

    <template v-else>
        <form class="flex flex-wrap items-center gap-2" role="search" @submit.prevent="apply">
            <div class="relative min-w-56 flex-1">
                <Search
                    class="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
                />
                <label for="issue-search" class="sr-only">Search issues</label>
                <input
                    id="issue-search"
                    v-model="search"
                    name="query"
                    type="search"
                    placeholder="Search by title or culprit, then press Enter"
                    class="h-9 w-full rounded-md border border-input bg-card pr-3 pl-8 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
                />
            </div>
            <SelectField v-model="filters.status" label="Status" name="status" hide-label :options="statusOptions" />
            <SelectField
                v-model="filters.environment"
                label="Environment"
                name="environment"
                hide-label
                :options="environmentOptions"
            />
            <SelectField
                v-model="filters.assignee"
                label="Assignee"
                name="assignee"
                hide-label
                :options="assigneeOptions"
            />
            <SelectField v-model="filters.period" label="Last seen" name="period" hide-label :options="periodOptions" />
            <SelectField v-model="filters.sort" label="Sort by" name="sort" hide-label :options="sortOptions" />
        </form>

        <div v-if="selected.size" class="flex items-center gap-2 text-sm" role="toolbar" aria-label="Selected issues">
            <span class="text-muted-foreground">{{ selected.size }} selected</span>
            <Button variant="secondary" @click="setStatus('resolved')">Resolve</Button>
            <Button variant="secondary" @click="setStatus('ignored')">Ignore</Button>
            <Button variant="secondary" @click="setStatus('unresolved')">Reopen</Button>
            <SelectField v-model="assignTo" label="Assign" name="assign" hide-label :options="assignOptions" />
            <Button v-if="canMerge && selected.size >= 2" variant="secondary" @click="merge">Merge</Button>
        </div>

        <DataTable v-if="rows.length" :columns="['', 'Issue', 'Last 24h', 'Events', 'Seen']">
            <tr v-for="issue in rows" :key="issue.id" class="align-top">
                <td class="w-8 px-4 py-3">
                    <input
                        type="checkbox"
                        :checked="selected.has(issue.id)"
                        :aria-label="`Select ${issue.title}`"
                        class="size-4 rounded border-input accent-[var(--primary)]"
                        @change="toggle(issue.id)"
                    />
                </td>
                <td class="w-full max-w-0 px-4 py-3">
                    <div class="flex items-center gap-2">
                        <Badge :tone="levelTones[issue.level] ?? 'gray'">{{ issue.level }}</Badge>
                        <Badge v-if="issue.status !== 'unresolved'">{{ issue.status }}</Badge>
                        <Link :href="`${base}/issues/${issue.id}`" class="truncate font-medium hover:underline">{{
                            issue.title
                        }}</Link>
                    </div>
                    <p class="mt-1 truncate font-mono text-xs text-muted-foreground">{{ issue.culprit }}</p>
                    <div
                        v-if="issue.environments.length || issue.assignee_name"
                        class="mt-1 flex flex-wrap items-center gap-1"
                    >
                        <Badge v-for="env in issue.environments.slice(0, 3)" :key="env" tone="indigo">{{
                            environmentLabel(env)
                        }}</Badge>
                        <span v-if="issue.environments.length > 3" class="text-xs text-muted-foreground"
                            >+{{ issue.environments.length - 3 }}</span
                        >
                        <span v-if="issue.assignee_name" class="ml-2 text-xs text-muted-foreground"
                            >Assigned to {{ issue.assignee_name }}</span
                        >
                    </div>
                </td>
                <td class="px-4 py-3">
                    <Sparkline v-if="sparklines?.[issue.id]" :points="sparklines[issue.id]" />
                    <span v-else class="block h-6 w-24 animate-pulse rounded bg-muted" />
                </td>
                <td class="px-4 py-3 tabular-nums">{{ issue.times_seen.toLocaleString('en') }}</td>
                <td class="px-4 py-3 text-xs whitespace-nowrap text-muted-foreground">
                    <RelativeTime :at="issue.last_seen" /><br />
                    first <RelativeTime :at="issue.first_seen" />
                </td>
            </tr>
        </DataTable>
        <Card v-else title="No issues match">
            <p class="text-sm text-muted-foreground">Try another status, environment or period.</p>
        </Card>

        <div class="flex items-center justify-between">
            <label v-if="rows.length" class="flex items-center gap-2 text-sm">
                <input
                    type="checkbox"
                    :checked="allSelected"
                    class="size-4 rounded border-input accent-[var(--primary)]"
                    @change="toggleAll"
                />
                Select all on this page
            </label>
            <span v-else />
            <nav class="flex gap-2" aria-label="Pages">
                <Button v-if="issues?.prev_page_url" variant="secondary" :href="issues.prev_page_url">Previous</Button>
                <Button v-if="issues?.next_page_url" variant="secondary" :href="issues.next_page_url">Next</Button>
            </nav>
        </div>
    </template>
</template>
