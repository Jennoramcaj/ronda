<script setup lang="ts">
import { Head, Link, router, usePage } from '@inertiajs/vue3';
import { computed, defineAsyncComponent, ref } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import PairsTable from '@/components/PairsTable.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SelectField from '@/components/SelectField.vue';
import StackTrace from '@/components/StackTrace.vue';
import { absolute } from '@/lib/time';
import {
    environmentLabel,
    type EventView,
    type HistoryEntry,
    type Issue,
    type IssueStatus,
    levelTones,
    type Point,
} from '@/types/issues';

// ECharts is large: it loads with the deferred chart, after the page.
const IssueChart = defineAsyncComponent(() => import('@/components/IssueChart.vue'));

const props = defineProps<{
    project: { name: string; slug: string };
    issue: Issue;
    event: EventView | null;
    neighbors: { first: string; previous: string; next: string; latest: string } | null;
    members: { id: number; name: string }[];
    environments: { environment: string; times_seen: number; last_seen: string }[];
    history: HistoryEntry[];
    chartPeriod: '24h' | '30d';
    chart?: Point[];
    affectedUsers?: number;
}>();

const page = usePage();
const org = page.props.organization!;
const projectUrl = computed(() => `/orgs/${org.slug}/projects/${props.project.slug}`);
const issueUrl = computed(() => `${projectUrl.value}/issues/${props.issue.id}`);

function setStatus(status: IssueStatus) {
    router.put(`${projectUrl.value}/issues`, { ids: [props.issue.id], status }, { preserveScroll: true });
}

const assignee = ref(props.issue.assignee_id === null ? '' : String(props.issue.assignee_id));
const assigneeOptions = computed(() => [
    { value: '', label: 'Unassigned' },
    ...props.members.map((m) => ({ value: String(m.id), label: m.name })),
]);
function assign() {
    router.put(
        `${issueUrl.value}/assignee`,
        { assignee_id: assignee.value === '' ? null : Number(assignee.value) },
        { preserveScroll: true },
    );
}

function showChart(period: '24h' | '30d') {
    router.reload({ only: ['chart', 'affectedUsers', 'chartPeriod'], data: { chart: period } });
}

function eventUrl(id: string) {
    return `${issueUrl.value}/events/${id}`;
}
const navigation = computed(() => {
    const n = props.neighbors;
    const current = props.event?.event_id;
    return [
        { label: 'First', id: n?.first },
        { label: 'Previous', id: n?.previous },
        { label: 'Next', id: n?.next },
        { label: 'Latest', id: n?.latest },
    ].map((item) => ({ ...item, href: item.id && item.id !== current ? eventUrl(item.id) : undefined }));
});

// Occurred and received apart by more than a minute: a late event, whose ts is its arrival.
const late = computed(
    () =>
        !!props.event &&
        Math.abs(new Date(props.event.received_at).getTime() - new Date(props.event.occurred_at).getTime()) > 60_000,
);

function offset(timestamp: string | null): string {
    if (!timestamp || !props.event) {
        return '';
    }
    const seconds = (new Date(timestamp).getTime() - new Date(props.event.occurred_at).getTime()) / 1000;
    return `${seconds >= 0 ? '+' : ''}${seconds.toFixed(Math.abs(seconds) < 10 ? 2 : 0)}s`;
}

const copied = ref(false);
async function copyRaw() {
    if (props.event) {
        await navigator.clipboard.writeText(props.event.raw);
        copied.value = true;
        setTimeout(() => (copied.value = false), 2000);
    }
}

const timeline = computed(() => {
    const entries: { at: string; text: string }[] = [{ at: props.issue.first_seen, text: 'First seen' }];
    if (props.issue.regressed_at) {
        entries.push({ at: props.issue.regressed_at, text: 'Regressed: a new event after it was resolved' });
    }
    for (const h of props.history) {
        const who = h.user_name ?? 'A removed user';
        const text =
            h.action === 'assigned'
                ? h.data?.assignee_name
                    ? `${who} assigned it to ${h.data.assignee_name}`
                    : `${who} unassigned it`
                : `${who} ${h.action === 'reopened' ? 'reopened' : `marked it ${h.action}`}`;
        entries.push({ at: h.created_at, text });
    }
    return entries.sort((a, b) => b.at.localeCompare(a.at));
});
</script>

<template>
    <Head :title="issue.title" />
    <nav class="text-sm">
        <Link :href="projectUrl" class="underline">{{ project.name }}</Link> / Issue #{{ issue.id }}
    </nav>

    <header class="flex flex-col gap-3">
        <div class="flex flex-wrap items-start justify-between gap-4">
            <div class="min-w-0">
                <h1 class="flex items-center gap-2 text-xl font-semibold">
                    <Badge :tone="levelTones[issue.level] ?? 'gray'">{{ issue.level }}</Badge>
                    <span class="break-all">{{ issue.title }}</span>
                </h1>
                <p class="mt-1 font-mono text-sm break-all text-gray-600 dark:text-gray-400">{{ issue.culprit }}</p>
            </div>
            <div class="flex flex-wrap items-end gap-2">
                <Badge :tone="issue.status === 'unresolved' ? 'red' : issue.status === 'resolved' ? 'green' : 'gray'">
                    {{ issue.status }}
                </Badge>
                <Button v-if="issue.status !== 'resolved'" variant="secondary" @click="setStatus('resolved')"
                    >Resolve</Button
                >
                <Button v-if="issue.status !== 'ignored'" variant="secondary" @click="setStatus('ignored')"
                    >Ignore</Button
                >
                <Button v-if="issue.status !== 'unresolved'" variant="secondary" @click="setStatus('unresolved')"
                    >Reopen</Button
                >
                <div class="w-48">
                    <SelectField
                        v-model="assignee"
                        label="Assignee"
                        name="assignee_id"
                        :options="assigneeOptions"
                        :error="page.props.errors?.assignee_id"
                        @change="assign"
                    />
                </div>
            </div>
        </div>

        <dl class="grid grid-cols-2 gap-4 text-sm sm:grid-cols-4">
            <div>
                <dt class="text-gray-600 dark:text-gray-400">Events</dt>
                <dd class="text-lg font-semibold tabular-nums">{{ issue.times_seen.toLocaleString('en') }}</dd>
            </div>
            <div>
                <dt class="text-gray-600 dark:text-gray-400">
                    Users ({{ chartPeriod === '24h' ? '24 hours' : '30 days' }})
                </dt>
                <dd class="text-lg font-semibold tabular-nums">
                    <template v-if="affectedUsers !== undefined">{{ affectedUsers.toLocaleString('en') }}</template>
                    <span v-else class="inline-block h-5 w-10 animate-pulse rounded bg-gray-100 dark:bg-gray-800" />
                </dd>
            </div>
            <div>
                <dt class="text-gray-600 dark:text-gray-400">First seen</dt>
                <dd><RelativeTime :at="issue.first_seen" /></dd>
                <dd v-if="issue.first_release" class="font-mono text-xs break-all">{{ issue.first_release }}</dd>
            </div>
            <div>
                <dt class="text-gray-600 dark:text-gray-400">Last seen</dt>
                <dd><RelativeTime :at="issue.last_seen" /></dd>
                <dd v-if="issue.last_release" class="font-mono text-xs break-all">{{ issue.last_release }}</dd>
            </div>
        </dl>
        <div v-if="environments.length" class="flex flex-wrap gap-2">
            <Badge v-for="env in environments" :key="env.environment" tone="indigo">
                {{ environmentLabel(env.environment) }} · {{ env.times_seen.toLocaleString('en') }}
            </Badge>
        </div>
    </header>

    <Card title="Events over time">
        <div class="mb-2 flex gap-2" role="group" aria-label="Period">
            <Button :variant="chartPeriod === '24h' ? 'primary' : 'secondary'" @click="showChart('24h')"
                >24 hours</Button
            >
            <Button :variant="chartPeriod === '30d' ? 'primary' : 'secondary'" @click="showChart('30d')"
                >30 days</Button
            >
        </div>
        <IssueChart v-if="chart" :points="chart" :daily="chartPeriod === '30d'" />
        <div v-else class="h-40 animate-pulse rounded bg-gray-100 dark:bg-gray-800" />
    </Card>

    <Card v-if="!event" title="No events">
        <p class="text-sm text-gray-600 dark:text-gray-400">This issue's events are older than the retention period.</p>
    </Card>

    <template v-else>
        <div class="flex flex-wrap items-center justify-between gap-2">
            <p class="text-sm">
                Event <span class="font-mono">{{ event.event_id }}</span> ·
                <template v-if="late">
                    occurred at <time :datetime="event.occurred_at">{{ absolute(event.occurred_at) }}</time> · received
                    at <time :datetime="event.received_at">{{ absolute(event.received_at) }}</time>
                </template>
                <time v-else :datetime="event.occurred_at">{{ absolute(event.occurred_at) }}</time>
                <template v-if="event.environment"> · {{ event.environment }}</template>
                <template v-if="event.release"> · <span class="font-mono">{{ event.release }}</span></template>
                <template v-if="event.sdk"> · {{ event.sdk }}</template>
            </p>
            <nav class="flex gap-2" aria-label="Events of this issue">
                <template v-for="item in navigation" :key="item.label">
                    <Button v-if="item.href" variant="secondary" :href="item.href" preserve-scroll>{{
                        item.label
                    }}</Button>
                    <Button v-else variant="secondary" disabled>{{ item.label }}</Button>
                </template>
            </nav>
        </div>

        <Card v-if="event.exceptions.length" title="Exception">
            <p
                v-if="event.minified"
                class="mb-4 rounded-md bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-100"
            >
                This stack trace is minified. Source maps are not supported yet.
            </p>
            <div class="flex flex-col gap-6">
                <StackTrace
                    v-for="(exception, i) in event.exceptions"
                    :key="`${event.event_id}-${i}`"
                    :exception="exception"
                />
            </div>
        </Card>

        <Card v-if="event.message" title="Message">
            <p class="text-sm whitespace-pre-wrap">{{ event.message.formatted }}</p>
            <template v-if="event.message.template">
                <p class="mt-3 font-mono text-xs whitespace-pre-wrap text-gray-600 dark:text-gray-400">
                    {{ event.message.template }}
                </p>
                <ol class="mt-1 list-inside list-decimal font-mono text-xs">
                    <li v-for="(param, i) in event.message.params" :key="i">{{ param }}</li>
                </ol>
            </template>
        </Card>

        <Card v-if="event.request" title="Request">
            <p class="mb-3 font-mono text-sm break-all">
                <span v-if="event.request.method" class="mr-2 font-semibold">{{ event.request.method }}</span>
                <span>{{ event.request.url }}</span>
            </p>
            <h4 v-if="event.request.query.length" class="mt-3 mb-1 text-sm font-medium">Query</h4>
            <PairsTable :pairs="event.request.query" />
            <h4 v-if="event.request.headers.length" class="mt-3 mb-1 text-sm font-medium">Headers</h4>
            <PairsTable :pairs="event.request.headers" />
            <template v-if="event.request.data">
                <h4 class="mt-3 mb-1 text-sm font-medium">Body</h4>
                <pre
                    class="overflow-x-auto rounded bg-gray-50 p-3 font-mono text-xs whitespace-pre-wrap dark:bg-gray-900"
                    >{{ event.request.data }}</pre>
            </template>
        </Card>

        <div class="grid gap-6 lg:grid-cols-2">
            <Card v-if="event.user.length" title="User"><PairsTable :pairs="event.user" /></Card>
            <Card v-if="event.tags.length" title="Tags"><PairsTable :pairs="event.tags" /></Card>
        </div>

        <Card v-if="event.contexts.length" title="Contexts">
            <div class="flex flex-col gap-4">
                <section v-for="section in event.contexts" :key="section.name">
                    <h4 class="mb-1 text-sm font-medium">{{ section.name }}</h4>
                    <PairsTable :pairs="section.pairs" />
                </section>
            </div>
            <p v-if="event.trace_id" class="mt-4 text-sm">Trace <span class="font-mono">{{ event.trace_id }}</span></p>
        </Card>

        <Card v-if="event.breadcrumbs.length" title="Breadcrumbs">
            <ol class="flex flex-col gap-2 border-l border-gray-200 pl-4 dark:border-gray-800">
                <li v-for="(crumb, i) in event.breadcrumbs" :key="i" class="text-sm">
                    <p class="flex flex-wrap items-center gap-2">
                        <span class="w-16 font-mono text-xs text-gray-500 tabular-nums">{{
                            offset(crumb.timestamp)
                        }}</span>
                        <Badge v-if="crumb.category">{{ crumb.category }}</Badge>
                        <Badge v-if="crumb.level && crumb.level !== 'info'" :tone="levelTones[crumb.level] ?? 'gray'">{{
                            crumb.level
                        }}</Badge>
                    </p>
                    <p v-if="crumb.message" class="mt-1 font-mono text-xs break-all whitespace-pre-wrap">
                        {{ crumb.message }}
                    </p>
                    <p v-if="crumb.data" class="mt-1 font-mono text-xs break-all text-gray-600 dark:text-gray-400">
                        {{ crumb.data }}
                    </p>
                </li>
            </ol>
        </Card>

        <Card title="Grouped by">
            <p class="mb-2 text-sm text-gray-600 dark:text-gray-400">
                Events with the same parts belong to this issue.
            </p>
            <ol class="list-inside list-decimal font-mono text-xs">
                <li v-for="(part, i) in issue.fingerprint_parts" :key="i" class="break-all">{{ part }}</li>
            </ol>
        </Card>

        <Card title="Raw event">
            <div class="mb-2 flex items-center gap-3">
                <Button variant="secondary" @click="copyRaw">{{ copied ? 'Copied' : 'Copy JSON' }}</Button>
                <span v-if="event.raw_truncated" class="text-xs text-gray-600 dark:text-gray-400"
                    >Cut: the event is too large to show whole.</span
                >
            </div>
            <details>
                <summary class="cursor-pointer text-sm">Show JSON</summary>
                <pre
                    class="mt-2 max-h-[32rem] overflow-auto rounded bg-gray-50 p-3 font-mono text-xs dark:bg-gray-900"
                    >{{ event.raw }}</pre>
            </details>
        </Card>
    </template>

    <Card title="History">
        <ol class="flex flex-col gap-2 text-sm">
            <li v-for="(entry, i) in timeline" :key="i" class="flex gap-3">
                <span class="w-32 shrink-0 text-gray-600 dark:text-gray-400"><RelativeTime :at="entry.at" /></span>
                <span>{{ entry.text }}</span>
            </li>
        </ol>
    </Card>
</template>
