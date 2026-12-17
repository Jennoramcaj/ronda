<script setup lang="ts">
import { Head, Link, router, usePage, usePoll } from '@inertiajs/vue3';
import {
    Archive,
    Check,
    ChevronLeft,
    ChevronRight,
    ChevronsLeft,
    ChevronsRight,
    Copy,
    EyeOff,
    RotateCcw,
    Sparkles,
} from '@lucide/vue';
import { computed, defineAsyncComponent, ref, watch } from 'vue';

import Badge from '@/components/Badge.vue';
import BackLink from '@/components/BackLink.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import EmptyState from '@/components/EmptyState.vue';
import LogList from '@/components/LogList.vue';
import PayloadDetails from '@/components/PayloadDetails.vue';
import PeriodSelect from '@/components/PeriodSelect.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SelectField from '@/components/SelectField.vue';
import StackTrace from '@/components/StackTrace.vue';
import { culpritFrame, issueMarkdown, issuePrompt } from '@/lib/issueReport';
import { absolute, ago } from '@/lib/time';
import type { LogRow } from '@/types/logs';
import type { Range } from '@/types/performance';
import {
    environmentLabel,
    type EventView,
    type HistoryEntry,
    type Issue,
    type IssueStatus,
    levelTones,
    type Occurrence,
    type Point,
} from '@/types/issues';

// ECharts is large: it loads with the deferred chart, after the page.
const TimeSeriesChart = defineAsyncComponent(() => import('@/components/TimeSeriesChart.vue'));

const props = defineProps<{
    project: { name: string; slug: string };
    issue: Issue;
    event: EventView | null;
    eventKept: boolean;
    neighbors: { first: string; previous: string; next: string; latest: string } | null;
    traceUrl: string | null;
    traceLogs: LogRow[];
    members: { id: number; name: string }[];
    environments: { environment: string; times_seen: number; last_seen: string }[];
    history: HistoryEntry[];
    merged: { fingerprint_parts: string[]; title: string; merged_at: string }[];
    chartPeriod: '24h' | '30d';
    range: Range;
    chart?: Point[];
    affectedUsers?: number;
    occurrences?: Occurrence[];
}>();

const page = usePage();
const org = page.props.organization!;
const projectUrl = computed(() => `/orgs/${org.slug}/projects/${props.project.slug}`);
const issueUrl = computed(() => `${projectUrl.value}/issues/${props.issue.id}`);

function setStatus(status: IssueStatus) {
    router.put(`${projectUrl.value}/issues`, { ids: [props.issue.id], status }, { preserveScroll: true });
}

// Status, assignee, history and environments follow what others change, every 10 seconds; the event shown
// stays, so the page doesn't change while it's read.
usePoll(10000, { only: ['issue', 'history', 'environments', 'currentProject'] }, { background: 'pause' });

const assignee = ref(props.issue.assignee_id === null ? '' : String(props.issue.assignee_id));
watch(
    () => props.issue.assignee_id,
    (id) => (assignee.value = id === null ? '' : String(id)),
);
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

// The events of a range chosen on the chart: navigating between them keeps the range.
const rangeQuery = computed(() => {
    const q = new URL(page.url, 'http://localhost').searchParams;
    const kept = new URLSearchParams();
    for (const key of ['chart', 'from', 'to']) {
        const v = q.get(key);
        if (v) kept.set(key, v);
    }
    const s = kept.toString();
    return s ? `?${s}` : '';
});

function eventUrl(id: string) {
    return `${issueUrl.value}/events/${id}${rangeQuery.value}`;
}

const chartPeriods = [
    { value: '24h', label: 'Last 24 hours' },
    { value: '30d', label: 'Last 30 days' },
];
const navigation = computed(() => {
    const n = props.neighbors;
    const current = props.event?.event_id;
    return [
        { label: 'First', id: n?.first, icon: ChevronsLeft },
        { label: 'Previous', id: n?.previous, icon: ChevronLeft },
        { label: 'Next', id: n?.next, icon: ChevronRight },
        { label: 'Latest', id: n?.latest, icon: ChevronsRight },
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

const releaseUrl = (name: string) =>
    `/orgs/${usePage().props.organization!.slug}/projects/${props.project.slug}/releases/release?${new URLSearchParams({ name })}`;

const usersLabel = computed(() =>
    !props.range.custom
        ? `Users, ${props.chartPeriod === '24h' ? 'last 24 hours' : 'last 30 days'}`
        : new Date(props.range.end).getTime() - new Date(props.range.start).getTime() > 30 * 86400000
          ? 'Users, last 30 days of the range'
          : 'Users, selected range',
);

const first = computed(() => props.event?.exceptions[0]);
const at = computed(() => (first.value ? culpritFrame(first.value) : undefined));

// Copy as Markdown and as a prompt: built here, from what the page already shows.
const copiedWhat = ref('');
async function copyReport(what: 'markdown' | 'prompt') {
    const url = window.location.origin + issueUrl.value;
    const text =
        what === 'markdown' ? issueMarkdown(props.issue, props.event, url) : issuePrompt(props.issue, props.event, url);
    await navigator.clipboard.writeText(text);
    copiedWhat.value = what;
    setTimeout(() => (copiedWhat.value = ''), 2000);
}

const kindLabels: Record<string, string> = { request: 'Request', job: 'Job', command: 'Command' };
const copied = ref(false);
async function copyRaw() {
    if (props.event) {
        await navigator.clipboard.writeText(props.event.raw);
        copied.value = true;
        setTimeout(() => (copied.value = false), 2000);
    }
}

const timeline = computed(() => {
    const entries: { at: string; text: string; note?: string }[] = [{ at: props.issue.first_seen, text: 'First seen' }];
    if (props.issue.regressed_at) {
        entries.push({ at: props.issue.regressed_at, text: 'Regressed: a new event after it was resolved' });
    }
    for (const h of props.history) {
        const who = h.user_name ?? 'A removed user';
        const text =
            h.action === 'merged'
                ? `${who} merged "${h.data?.merged_title ?? 'an issue'}" into it`
                : h.action === 'assigned'
                  ? h.data?.assignee_name
                      ? `${who} assigned it to ${h.data.assignee_name}`
                      : `${who} unassigned it`
                  : `${who} ${h.action === 'reopened' ? 'reopened' : `marked it ${h.action}`}`;
        const via = h.data?.api_key ? ` via API key "${h.data.api_key}"` : '';
        entries.push({ at: h.created_at, text: text + via, note: h.data?.note });
    }
    return entries.sort((a, b) => b.at.localeCompare(a.at));
});
</script>

<template>
    <Head :title="issue.title" />
    <div class="flex flex-col gap-3">
        <BackLink :href="projectUrl" label="All issues" />
        <div class="flex flex-wrap items-start justify-between gap-4">
            <h1 class="min-w-0 flex-1 text-xl font-semibold tracking-tight break-words">{{ issue.title }}</h1>
            <div class="flex flex-wrap items-center gap-2">
                <Button v-if="issue.status !== 'resolved'" @click="setStatus('resolved')"
                    ><Check class="size-4" /> Resolve</Button
                >
                <Button v-if="issue.status !== 'ignored'" variant="secondary" @click="setStatus('ignored')"
                    ><EyeOff class="size-4" /> Ignore</Button
                >
                <Button v-if="issue.status !== 'unresolved'" variant="secondary" @click="setStatus('unresolved')"
                    ><RotateCcw class="size-4" /> Reopen</Button
                >
                <div class="w-48">
                    <SelectField
                        v-model="assignee"
                        label="Assignee"
                        name="assignee_id"
                        hide-label
                        :options="assigneeOptions"
                        :error="page.props.errors?.assignee_id"
                        @change="assign"
                    />
                </div>
            </div>
        </div>
    </div>

    <div class="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <div class="flex min-w-0 flex-col gap-6">
            <EmptyState
                v-if="!event"
                title="No events to show"
                description="This issue's events are older than the retention period."
            />

            <template v-else>
                <p
                    v-if="eventKept"
                    class="flex items-start gap-2 rounded-lg border border-data-info/25 bg-data-info/10 px-4 py-3 text-sm"
                >
                    <Archive class="mt-0.5 size-4 shrink-0 text-data-info" />
                    <span>
                        The issue's latest event, kept from
                        <RelativeTime :at="event.occurred_at" />: its other events, trace and logs are past the
                        retention.
                    </span>
                </p>
                <section class="overflow-hidden rounded-xl border bg-card" aria-label="Exception">
                    <div class="flex flex-col gap-3 p-5">
                        <div class="flex flex-wrap items-center gap-2">
                            <span
                                v-if="first?.handled === false"
                                class="rounded bg-data-error/15 px-2 py-0.5 font-mono text-[11px] font-semibold tracking-wider text-data-error uppercase"
                                >Unhandled</span
                            >
                            <span
                                v-else-if="first?.handled === true"
                                class="rounded bg-data-ok/15 px-2 py-0.5 font-mono text-[11px] font-semibold tracking-wider text-data-ok uppercase"
                                >Handled</span
                            >
                            <Badge v-else :tone="levelTones[issue.level] ?? 'gray'">{{ issue.level }}</Badge>
                            <Badge
                                v-if="issue.status !== 'unresolved'"
                                :tone="issue.status === 'resolved' ? 'green' : 'gray'"
                                >{{ issue.status }}</Badge
                            >
                            <div class="ml-auto flex flex-wrap items-center gap-2">
                                <Button variant="secondary" size="sm" @click="copyReport('markdown')"
                                    ><Copy class="size-3.5" />
                                    {{ copiedWhat === 'markdown' ? 'Copied' : 'Copy as Markdown' }}</Button
                                >
                                <Button size="sm" @click="copyReport('prompt')"
                                    ><Sparkles class="size-3.5" />
                                    {{ copiedWhat === 'prompt' ? 'Copied' : 'Copy AI prompt' }}</Button
                                >
                                <span
                                    v-for="v in event.versions"
                                    :key="v.key"
                                    class="rounded border px-2 py-1 font-mono text-[11px] tracking-wider text-muted-foreground uppercase"
                                    >{{ v.key }} {{ v.value }}</span
                                >
                            </div>
                        </div>

                        <template v-if="first">
                            <h2 class="font-mono text-lg font-semibold break-all text-data-error">
                                {{ first.type || 'Exception' }}
                            </h2>
                            <p v-if="first.value" class="text-sm break-words whitespace-pre-wrap">{{ first.value }}</p>
                            <p v-if="at" class="font-mono text-xs break-all text-muted-foreground">
                                File: {{ at.file || '?' }}<template v-if="at.line">:{{ at.line }}</template>
                            </p>
                        </template>
                        <p v-else-if="event.message" class="text-sm whitespace-pre-wrap">
                            {{ event.message.formatted }}
                        </p>
                        <p
                            v-if="event.minified"
                            class="rounded-md border border-data-warn/30 bg-data-warn/10 p-3 text-sm"
                        >
                            This stack trace is minified. Source maps are not supported yet.
                        </p>
                    </div>

                    <div v-if="first" class="flex flex-col gap-4 border-t bg-muted/20 p-5">
                        <div class="flex items-center justify-between gap-2">
                            <h3 class="text-sm font-semibold">Stack trace</h3>
                            <RelativeTime :at="event.occurred_at" class="text-xs text-muted-foreground" />
                        </div>
                        <StackTrace :key="`${event.event_id}-0`" :exception="first" bare />
                        <template
                            v-for="(exception, i) in event.exceptions.slice(1)"
                            :key="`${event.event_id}-${i + 1}`"
                        >
                            <p class="font-mono text-[11px] tracking-wider text-muted-foreground uppercase">
                                Previous exception
                            </p>
                            <StackTrace :exception="exception" />
                        </template>
                    </div>
                </section>

                <section class="flex flex-col gap-2" aria-label="Occurrences">
                    <div class="flex flex-wrap items-center justify-between gap-2">
                        <h2 class="flex items-baseline gap-2 text-base font-semibold">
                            {{ issue.times_seen.toLocaleString('en') }}
                            {{ issue.times_seen === 1 ? 'occurrence' : 'occurrences' }}
                            <span v-if="occurrences?.length" class="text-xs font-normal text-muted-foreground"
                                >the latest {{ occurrences.length
                                }}{{ range.custom ? ' in the selected range' : '' }}</span
                            >
                        </h2>
                        <nav class="flex gap-1" aria-label="Events of this issue">
                            <template v-for="item in navigation" :key="item.label">
                                <Button
                                    v-if="item.href"
                                    variant="ghost"
                                    size="sm"
                                    :href="item.href"
                                    preserve-scroll
                                    :aria-label="`${item.label} event`"
                                >
                                    <component :is="item.icon" class="size-4" />
                                </Button>
                                <Button v-else variant="ghost" size="sm" disabled :aria-label="`${item.label} event`"
                                    ><component :is="item.icon" class="size-4"
                                /></Button>
                            </template>
                        </nav>
                    </div>
                    <div class="overflow-x-auto rounded-xl border bg-card">
                        <table class="w-full text-left text-sm">
                            <thead
                                class="border-b bg-muted/40 font-mono text-[11px] tracking-wider text-muted-foreground uppercase"
                            >
                                <tr>
                                    <th scope="col" class="px-4 py-2.5 font-medium">Time</th>
                                    <th scope="col" class="px-3 py-2.5 font-medium">Source</th>
                                    <th scope="col" class="w-full px-3 py-2.5 font-medium">Message</th>
                                    <th scope="col" class="px-4 py-2.5 text-right font-medium">User</th>
                                </tr>
                            </thead>
                            <tbody v-if="occurrences" class="divide-y">
                                <tr
                                    v-for="o in occurrences"
                                    :key="o.event_id"
                                    class="transition-colors hover:bg-muted/40"
                                    :class="{ 'bg-primary/5': o.event_id === event.event_id }"
                                >
                                    <td class="px-4 py-2.5 text-xs whitespace-nowrap">
                                        <Link
                                            :href="eventUrl(o.event_id)"
                                            preserve-scroll
                                            class="hover:underline"
                                            :aria-current="o.event_id === event.event_id ? 'true' : undefined"
                                            ><RelativeTime :at="o.ts"
                                        /></Link>
                                    </td>
                                    <td class="max-w-72 px-3 py-2.5">
                                        <div class="flex min-w-0 items-center gap-2">
                                            <span
                                                v-if="o.kind"
                                                class="shrink-0 rounded border px-1.5 py-0.5 font-mono text-[10px] tracking-wider text-muted-foreground uppercase"
                                                >{{ kindLabels[o.kind] }}</span
                                            >
                                            <span class="truncate font-mono text-xs" :title="o.source"
                                                ><template v-if="o.method">{{ o.method }} </template
                                                >{{ o.source || '—' }}</span
                                            >
                                        </div>
                                    </td>
                                    <td class="max-w-0 px-3 py-2.5">
                                        <p class="truncate" :title="o.message">{{ o.message }}</p>
                                    </td>
                                    <td class="px-4 py-2.5 text-right text-xs whitespace-nowrap text-muted-foreground">
                                        {{ o.user || 'Guest' }}
                                    </td>
                                </tr>
                            </tbody>
                            <tbody v-else>
                                <tr>
                                    <td colspan="4" class="p-4">
                                        <span class="block h-24 animate-pulse rounded bg-muted" />
                                    </td>
                                </tr>
                            </tbody>
                        </table>
                    </div>
                </section>
            </template>

            <Card title="Events over time" flush>
                <template #actions>
                    <PeriodSelect :periods="chartPeriods" :range="range" param="chart" />
                </template>
                <div class="px-3 pb-3">
                    <TimeSeriesChart
                        v-if="chart"
                        :times="chart.map((p) => p.t)"
                        :series="[{ name: 'Events', values: chart.map((p) => p.n), color: 'var(--data-info)' }]"
                        unit="count"
                        :step="range.step"
                        label="Events over time"
                        height="h-48"
                    />
                    <div v-else class="h-48 animate-pulse rounded bg-muted" />
                </div>
            </Card>

            <template v-if="event">
                <Card v-if="event.message && event.exceptions.length" title="Message">
                    <p class="text-sm whitespace-pre-wrap">{{ event.message.formatted }}</p>
                    <template v-if="event.message.template">
                        <p class="mt-3 font-mono text-xs whitespace-pre-wrap text-muted-foreground">
                            {{ event.message.template }}
                        </p>
                        <ol class="mt-1 list-inside list-decimal font-mono text-xs">
                            <li v-for="(param, i) in event.message.params" :key="i">{{ param }}</li>
                        </ol>
                    </template>
                </Card>

                <PayloadDetails :details="event" only="request" />

                <Card
                    v-if="event.breadcrumbs.length"
                    title="Breadcrumbs"
                    description="What happened before the error, oldest first."
                >
                    <ol class="flex flex-col gap-2.5 border-l border-border pl-4">
                        <li v-for="(crumb, i) in event.breadcrumbs" :key="i" class="text-sm">
                            <p class="flex flex-wrap items-center gap-2">
                                <span class="w-16 font-mono text-xs text-muted-foreground tabular-nums">{{
                                    offset(crumb.timestamp)
                                }}</span>
                                <Badge v-if="crumb.category">{{ crumb.category }}</Badge>
                                <Badge
                                    v-if="crumb.level && crumb.level !== 'info'"
                                    :tone="levelTones[crumb.level] ?? 'gray'"
                                    >{{ crumb.level }}</Badge
                                >
                            </p>
                            <p v-if="crumb.message" class="mt-1 font-mono text-xs break-all whitespace-pre-wrap">
                                {{ crumb.message }}
                            </p>
                            <p v-if="crumb.data" class="mt-1 font-mono text-xs break-all text-muted-foreground">
                                {{ crumb.data }}
                            </p>
                        </li>
                    </ol>
                </Card>

                <Card title="Raw event">
                    <template #actions>
                        <Button variant="secondary" size="sm" @click="copyRaw"
                            ><Copy class="size-4" /> {{ copied ? 'Copied' : 'Copy JSON' }}</Button
                        >
                    </template>
                    <p v-if="event.raw_truncated" class="mb-2 text-xs text-muted-foreground">
                        Cut: the event is too large to show whole.
                    </p>
                    <details>
                        <summary class="cursor-pointer text-sm text-muted-foreground hover:text-foreground">
                            Show JSON
                        </summary>
                        <pre class="mt-2 max-h-[32rem] overflow-auto rounded-md bg-muted/50 p-3 font-mono text-xs">{{
                            event.raw
                        }}</pre>
                    </details>
                </Card>
                <section v-if="traceLogs.length" class="flex flex-col gap-2">
                    <h2 class="text-base font-semibold">Logs in this trace</h2>
                    <LogList :logs="traceLogs" />
                </section>
            </template>
        </div>

        <aside class="flex min-w-0 flex-col gap-6">
            <Card title="Details">
                <dl class="flex flex-col gap-2.5 text-sm">
                    <div class="flex justify-between gap-4">
                        <dt class="text-muted-foreground">Events</dt>
                        <dd class="font-mono tabular-nums">{{ issue.times_seen.toLocaleString('en') }}</dd>
                    </div>
                    <div class="flex justify-between gap-4">
                        <dt class="text-muted-foreground">{{ usersLabel }}</dt>
                        <dd class="font-mono tabular-nums">
                            {{ affectedUsers === undefined ? '…' : affectedUsers.toLocaleString('en') }}
                        </dd>
                    </div>
                    <div class="flex justify-between gap-4">
                        <dt class="text-muted-foreground">First seen</dt>
                        <dd class="text-right font-medium">
                            <RelativeTime :at="issue.first_seen" />
                            <Link
                                v-if="issue.first_release"
                                :href="releaseUrl(issue.first_release)"
                                class="block font-mono text-xs font-normal text-muted-foreground hover:underline"
                                >{{ issue.first_release }}</Link
                            >
                        </dd>
                    </div>
                    <div class="flex justify-between gap-4">
                        <dt class="text-muted-foreground">Last seen</dt>
                        <dd class="text-right font-medium">
                            <RelativeTime :at="issue.last_seen" />
                            <Link
                                v-if="issue.last_release"
                                :href="releaseUrl(issue.last_release)"
                                class="block font-mono text-xs font-normal text-muted-foreground hover:underline"
                                >{{ issue.last_release }}</Link
                            >
                        </dd>
                    </div>
                    <template v-if="event">
                        <div class="flex justify-between gap-4 border-t pt-2.5">
                            <dt class="text-muted-foreground">This event</dt>
                            <dd class="font-mono">{{ event.event_id.slice(0, 8) }}</dd>
                        </div>
                        <template v-if="late">
                            <div class="flex justify-between gap-4">
                                <dt class="text-muted-foreground">Occurred at</dt>
                                <dd class="text-right">
                                    <time :datetime="event.occurred_at">{{ absolute(event.occurred_at) }}</time>
                                </dd>
                            </div>
                            <div class="flex justify-between gap-4">
                                <dt class="text-muted-foreground">Received at</dt>
                                <dd class="text-right">
                                    <time :datetime="event.received_at">{{ absolute(event.received_at) }}</time>
                                </dd>
                            </div>
                        </template>
                        <div v-else class="flex justify-between gap-4">
                            <dt class="text-muted-foreground">At</dt>
                            <dd class="text-right">
                                <time :datetime="event.occurred_at">{{ absolute(event.occurred_at) }}</time>
                            </dd>
                        </div>
                        <div v-if="event.release" class="flex justify-between gap-4">
                            <dt class="text-muted-foreground">Release</dt>
                            <dd class="truncate font-mono">
                                <Link :href="releaseUrl(event.release)" class="hover:underline">{{
                                    event.release
                                }}</Link>
                            </dd>
                        </div>
                        <div v-if="event.sdk" class="flex justify-between gap-4">
                            <dt class="text-muted-foreground">SDK</dt>
                            <dd class="truncate text-right">{{ event.sdk }}</dd>
                        </div>
                    </template>
                </dl>
            </Card>

            <Card v-if="environments.length" title="Occurrences">
                <ul class="flex flex-col gap-2 text-sm">
                    <li v-for="env in environments" :key="env.environment" class="flex items-center gap-2">
                        <span class="size-2 rounded-sm bg-data-error" aria-hidden="true" />
                        <span class="flex-1 truncate">{{ environmentLabel(env.environment) }}</span>
                        <span class="font-mono tabular-nums">{{ env.times_seen.toLocaleString('en') }}</span>
                    </li>
                </ul>
            </Card>

            <template v-if="event">
                <Card v-if="event.trace_id" title="Trace">
                    <p class="font-mono text-xs break-all text-muted-foreground">{{ event.trace_id }}</p>
                    <Button v-if="traceUrl" variant="secondary" size="sm" :href="traceUrl" class="mt-3"
                        >View trace</Button
                    >
                    <p v-else class="mt-2 text-xs text-muted-foreground">No transaction of this trace was received.</p>
                </Card>
                <PayloadDetails :details="event" only="context" />
            </template>
            <Card title="Grouped by" description="Events with the same parts belong to this issue.">
                <ol class="list-inside list-decimal font-mono text-xs">
                    <li v-for="(part, i) in issue.fingerprint_parts" :key="i" class="break-all">{{ part }}</li>
                </ol>
            </Card>
            <Card
                v-if="merged.length"
                title="Merged fingerprints"
                description="Issues merged into this one: their events, and new ones with their fingerprint, are here."
            >
                <div v-for="(m, i) in merged" :key="i" class="mb-3 last:mb-0">
                    <p class="text-sm">{{ m.title }}</p>
                    <ol class="list-inside list-decimal font-mono text-xs text-muted-foreground">
                        <li v-for="(part, j) in m.fingerprint_parts" :key="j" class="break-all">{{ part }}</li>
                    </ol>
                </div>
            </Card>
            <Card title="History">
                <ol class="flex flex-col gap-2 text-sm">
                    <li v-for="(entry, i) in timeline" :key="i">
                        <p>{{ entry.text }}</p>
                        <p
                            v-if="entry.note"
                            class="mt-1 border-l-2 pl-2 text-xs break-words whitespace-pre-wrap text-muted-foreground"
                        >
                            {{ entry.note }}
                        </p>
                        <p class="text-xs text-muted-foreground"><RelativeTime :at="entry.at" /></p>
                    </li>
                </ol>
            </Card>
        </aside>
    </div>
</template>
