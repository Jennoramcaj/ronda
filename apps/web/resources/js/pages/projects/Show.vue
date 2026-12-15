<script setup lang="ts">
import { Head, Link, router, usePage, usePoll } from '@inertiajs/vue3';
import { ArrowDown, Search } from '@lucide/vue';
import { computed, defineAsyncComponent, ref, watch } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import Segmented from '@/components/Segmented.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SelectField from '@/components/SelectField.vue';
import SetupSnippet from '@/components/SetupSnippet.vue';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuLabel,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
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
    users?: Record<number, number>;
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

// The list refreshes every 5 seconds (and after an action on it). Rows already shown update in place, in
// their order; issues new to the page, or back on it with a new event, wait behind a notice, so the table
// doesn't move under the pointer. Other filters or another page replace the list at once.
if (props.started) {
    usePoll(5000, { only: ['issues', 'currentProject'] }, { background: 'pause' });
}
const rows = ref<IssueRow[]>(props.issues?.data ?? []);
const waiting = ref(0);
let shownUrl = page.url;
watch(
    () => props.issues?.data,
    (fresh = []) => {
        if (page.url !== shownUrl) {
            shownUrl = page.url;
            rows.value = fresh;
            waiting.value = 0;
            return;
        }
        const byId = new Map(fresh.map((r) => [r.id, r]));
        const known = new Set(rows.value.map((r) => r.id));
        rows.value = rows.value.filter((r) => byId.has(r.id)).map((r) => byId.get(r.id)!);
        waiting.value = fresh.filter((r) => !known.has(r.id)).length;
    },
);
function showWaiting() {
    rows.value = props.issues?.data ?? [];
    waiting.value = 0;
    router.reload({ only: ['sparklines', 'users'] });
}

const selected = ref<Set<number>>(new Set());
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
const assigneeOptions = [
    { value: '', label: 'All' },
    { value: 'none', label: 'Unassigned' },
    { value: 'me', label: 'Mine' },
];

const statusOptions = computed(() => [
    { value: 'unresolved', label: 'Open', count: page.props.currentProject?.unresolved },
    { value: 'resolved', label: 'Resolved' },
    { value: 'ignored', label: 'Ignored' },
    { value: 'all', label: 'All' },
]);
const periodOptions = [
    { value: '24h', label: 'Seen in the last 24 hours' },
    { value: '7d', label: 'Seen in the last 7 days' },
    { value: '14d', label: 'Seen in the last 14 days' },
    { value: '30d', label: 'Seen in the last 30 days' },
    { value: 'all', label: 'Seen any time' },
];

// One issue's assignee, from its row: the same action as the issue's page.
function assignOne(id: number, assignee: number | null) {
    router.put(`${base.value}/issues/assignee`, { ids: [id], assignee_id: assignee }, { preserveScroll: true });
}
const initials = (name: string) =>
    name
        .split(/\s+/)
        .map((w) => w[0])
        .join('')
        .slice(0, 2)
        .toUpperCase();
const environmentOptions = computed(() => [
    { value: '', label: 'All environments' },
    ...(props.environments ?? []).map((e) => ({ value: e === '' ? '(none)' : e, label: environmentLabel(e) })),
]);
</script>

<template>
    <Head :title="project.name" />
    <h1 class="sr-only">Issues</h1>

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
            <Segmented v-model="filters.status" label="Status" :options="statusOptions" />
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
            <SelectField
                v-model="filters.environment"
                label="Environment"
                name="environment"
                hide-label
                :options="environmentOptions"
            />
            <SelectField v-model="filters.period" label="Last seen" name="period" hide-label :options="periodOptions" />
            <Segmented v-model="filters.assignee" label="Assignee" :options="assigneeOptions" />
        </form>

        <div v-if="selected.size" class="flex items-center gap-2 text-sm" role="toolbar" aria-label="Selected issues">
            <span class="text-muted-foreground">{{ selected.size }} selected</span>
            <Button variant="secondary" @click="setStatus('resolved')">Resolve</Button>
            <Button variant="secondary" @click="setStatus('ignored')">Ignore</Button>
            <Button variant="secondary" @click="setStatus('unresolved')">Reopen</Button>
            <SelectField v-model="assignTo" label="Assign" name="assign" hide-label :options="assignOptions" />
            <Button v-if="canMerge && selected.size >= 2" variant="secondary" @click="merge">Merge</Button>
        </div>

        <button
            v-if="waiting"
            type="button"
            class="flex items-center justify-center gap-2 rounded-lg border border-primary/40 bg-primary/10 px-4 py-2 text-sm font-medium text-primary hover:bg-primary/15"
            @click="showWaiting"
        >
            {{ waiting }} {{ waiting === 1 ? 'issue' : 'issues' }} new or with new events · Show
        </button>

        <div v-if="rows.length" class="overflow-x-auto rounded-xl border bg-card">
            <table class="w-full text-left text-sm">
                <thead
                    class="border-b bg-muted/40 font-mono text-[11px] tracking-wider text-muted-foreground uppercase"
                >
                    <tr>
                        <th scope="col" class="w-10 py-2.5 pl-4">
                            <input
                                type="checkbox"
                                :checked="allSelected"
                                aria-label="Select all on this page"
                                class="size-4 rounded border-input accent-[var(--primary)]"
                                @change="toggleAll"
                            />
                        </th>
                        <th scope="col" class="px-3 py-2.5 font-medium">ID</th>
                        <th scope="col" class="px-3 py-2.5 font-medium">Level</th>
                        <th scope="col" class="w-full px-3 py-2.5 font-medium">Issue</th>
                        <th scope="col" class="hidden px-3 py-2.5 font-medium whitespace-nowrap xl:table-cell">
                            Last 24h
                        </th>
                        <th
                            v-for="col in [
                                { sort: 'times_seen', label: 'Count' },
                                { sort: '', label: 'Users' },
                                { sort: 'first_seen', label: 'First seen' },
                                { sort: 'last_seen', label: 'Last seen' },
                            ]"
                            :key="col.label"
                            scope="col"
                            class="px-3 py-2.5 text-right font-medium whitespace-nowrap"
                            :aria-sort="col.sort && filters.sort === col.sort ? 'descending' : undefined"
                        >
                            <button
                                v-if="col.sort"
                                type="button"
                                class="inline-flex items-center gap-1 uppercase hover:text-foreground"
                                :class="{ 'text-foreground': filters.sort === col.sort }"
                                @click="filters.sort = col.sort"
                            >
                                {{ col.label }}
                                <ArrowDown v-if="filters.sort === col.sort" class="size-3" aria-hidden="true" />
                            </button>
                            <span v-else :title="'Distinct users in the events kept'">{{ col.label }}</span>
                        </th>
                        <th scope="col" class="py-2.5 pr-4 pl-3 text-center font-medium">Assigned</th>
                    </tr>
                </thead>
                <tbody class="divide-y">
                    <tr
                        v-for="issue in rows"
                        :key="issue.id"
                        class="transition-colors hover:bg-muted/40"
                        :class="{ 'bg-primary/5': selected.has(issue.id) }"
                    >
                        <td class="py-3 pl-4">
                            <input
                                type="checkbox"
                                :checked="selected.has(issue.id)"
                                :aria-label="`Select ${issue.title}`"
                                class="size-4 rounded border-input accent-[var(--primary)]"
                                @change="toggle(issue.id)"
                            />
                        </td>
                        <td class="px-3 py-3 font-mono text-xs whitespace-nowrap text-muted-foreground">
                            #{{ issue.id }}
                        </td>
                        <td class="px-3 py-3">
                            <Badge
                                :tone="levelTones[issue.level] ?? 'gray'"
                                class="font-mono text-[10px] tracking-wider uppercase"
                                >{{ issue.level }}</Badge
                            >
                        </td>
                        <td class="max-w-0 px-3 py-3">
                            <div class="flex items-center gap-2">
                                <Link
                                    :href="`${base}/issues/${issue.id}`"
                                    class="truncate font-medium hover:underline"
                                    :title="issue.title"
                                    >{{ issue.title }}</Link
                                >
                                <Badge v-if="issue.status !== 'unresolved'">{{ issue.status }}</Badge>
                            </div>
                            <div class="mt-0.5 flex min-w-0 items-center gap-2">
                                <span v-if="issue.culprit" class="truncate font-mono text-xs text-muted-foreground">{{
                                    issue.culprit
                                }}</span>
                                <Badge
                                    v-for="env in issue.environments.slice(0, 2)"
                                    :key="env"
                                    tone="indigo"
                                    class="text-[10px]"
                                    >{{ environmentLabel(env) }}</Badge
                                >
                                <span v-if="issue.environments.length > 2" class="text-xs text-muted-foreground"
                                    >+{{ issue.environments.length - 2 }}</span
                                >
                            </div>
                        </td>
                        <td class="hidden px-3 py-3 xl:table-cell">
                            <Sparkline v-if="sparklines?.[issue.id]" :points="sparklines[issue.id]" />
                            <span v-else class="block h-6 w-24 animate-pulse rounded bg-muted" />
                        </td>
                        <td class="px-3 py-3 text-right font-mono tabular-nums">
                            {{ issue.times_seen.toLocaleString('en') }}
                        </td>
                        <td class="px-3 py-3 text-right font-mono tabular-nums">
                            <template v-if="users">{{ (users[issue.id] ?? 0).toLocaleString('en') }}</template>
                            <span v-else class="ml-auto block h-4 w-6 animate-pulse rounded bg-muted" />
                        </td>
                        <td class="px-3 py-3 text-right text-xs whitespace-nowrap text-muted-foreground">
                            <RelativeTime :at="issue.first_seen" />
                        </td>
                        <td class="px-3 py-3 text-right text-xs whitespace-nowrap">
                            <RelativeTime :at="issue.last_seen" />
                        </td>
                        <td class="py-3 pr-4 pl-3 text-center">
                            <DropdownMenu>
                                <DropdownMenuTrigger
                                    class="inline-grid size-8 place-items-center rounded-full text-[11px] font-semibold focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                                    :class="
                                        issue.assignee_name
                                            ? 'bg-primary/15 text-primary ring-1 ring-primary/30 hover:bg-primary/25'
                                            : 'border border-dashed border-muted-foreground/40 text-muted-foreground hover:border-foreground hover:text-foreground'
                                    "
                                    :title="issue.assignee_name ? `Assigned to ${issue.assignee_name}` : 'Unassigned'"
                                    :aria-label="
                                        issue.assignee_name
                                            ? `Assigned to ${issue.assignee_name}, change`
                                            : `Assign ${issue.title}`
                                    "
                                >
                                    {{ issue.assignee_name ? initials(issue.assignee_name) : '' }}
                                </DropdownMenuTrigger>
                                <DropdownMenuContent align="end" class="w-56">
                                    <DropdownMenuLabel class="text-xs font-normal text-muted-foreground"
                                        >Assign to</DropdownMenuLabel
                                    >
                                    <DropdownMenuItem
                                        v-for="m in members ?? []"
                                        :key="m.id"
                                        class="flex items-center gap-2"
                                        @select="assignOne(issue.id, m.id)"
                                    >
                                        <span
                                            class="grid size-6 place-items-center rounded-full bg-secondary text-[10px] font-semibold"
                                            >{{ initials(m.name) }}</span
                                        >
                                        <span class="flex-1 truncate">{{ m.name }}</span>
                                        <span v-if="m.id === issue.assignee_id" class="text-xs text-primary">✓</span>
                                    </DropdownMenuItem>
                                    <template v-if="issue.assignee_id">
                                        <DropdownMenuSeparator />
                                        <DropdownMenuItem @select="assignOne(issue.id, null)"
                                            >Unassign</DropdownMenuItem
                                        >
                                    </template>
                                </DropdownMenuContent>
                            </DropdownMenu>
                        </td>
                    </tr>
                </tbody>
            </table>
        </div>
        <Card v-else title="No issues match">
            <p class="text-sm text-muted-foreground">Try another status, environment or period.</p>
        </Card>

        <nav v-if="issues?.prev_page_url || issues?.next_page_url" class="flex justify-end gap-2" aria-label="Pages">
            <Button v-if="issues?.prev_page_url" variant="secondary" :href="issues.prev_page_url">Previous</Button>
            <Button v-if="issues?.next_page_url" variant="secondary" :href="issues.next_page_url">Next</Button>
        </nav>
    </template>
</template>
