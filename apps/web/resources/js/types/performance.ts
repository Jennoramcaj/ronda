import type { PayloadDetails } from '@/types/issues';

// The props of the performance views, as apps/web/telemetry sends them.

export interface PerformanceFilters {
    environment: string;
    period: string;
    sort: string;
    user: string;
    query: string;
    /** The queries view's connection (a query's database). */
    connection?: string;
    from?: string;
    to?: string;
}

export interface Range {
    period: string;
    start: string;
    end: string;
    step: number;
    /** Chosen by dragging on a chart (from and to), rather than a preset. */
    custom?: boolean;
}

export interface Tabs {
    releases: boolean;
    requests: boolean;
    jobs: boolean;
    commands: boolean;
    scheduler: boolean;
    logs: boolean;
    queries: boolean;
    n_plus_one: boolean;
    outgoing_http: boolean;
    cache: boolean;
}

export interface Stats {
    count: number;
    errors: number;
    total_time: number;
    avg: number | null;
    p50: number | null;
    p95: number | null;
    p99: number | null;
}

export interface StatPoint {
    t: string;
    count: number;
    errors: number;
    avg: number | null;
    p50: number | null;
    p95: number | null;
    status_2xx: number;
    status_3xx: number;
    status_4xx: number;
    status_5xx: number;
}

export interface Route {
    method: string;
    name: string;
}

export interface RouteRow extends Route, Stats {
    error_rate: number;
    status_ok: number;
    status_4xx: number;
    status_5xx: number;
}

export interface UserRow {
    id: string;
    name: string;
    email: string;
    requests: number;
    exceptions: number;
    last_seen: string;
}

export interface UserPoint {
    t: string;
    users: number;
    authenticated: number;
    guests: number;
}

export interface TopIssue {
    issue_id: number;
    title: string;
    level: string;
    events: number;
    users: number;
    last_seen: string;
}

export interface JobStats {
    t: string;
    jobs: number;
    attempts: number;
    failed: number;
    avg: number | null;
    p95: number | null;
}

/** A user as the SDK names it: its name, else its email, else its id. */
export function userLabel(u: Pick<UserRow, 'id' | 'name' | 'email'>): string {
    return u.name || u.email || u.id;
}

export interface SpanGroup extends Stats {
    group_hash: string;
    op: string;
    description: string;
    /** A query's database, when the SDK named it. */
    connection: string | null;
    routes: number;
}

export interface RouteSpans {
    queries: SpanGroup[];
    outgoing_http: SpanGroup[];
    cache: SpanGroup[];
}

export interface GroupRoute extends Stats {
    segment_op: string;
    segment_name: string;
}

export interface SlowTransaction {
    ts: string;
    trace_id: string;
    duration_ms: number;
    http_status: number | null;
    status: string;
    environment: string;
}

export interface SlowSpan {
    ts: string;
    trace_id: string;
    duration_ms: number;
    segment_name: string;
    environment: string;
}

export interface RepeatRow {
    segment_op: string;
    segment_name: string;
    group_hash: string;
    description: string;
    occurrences: number;
    avg_repeats: number;
    max_repeats: number;
    total_time: number;
    last_seen: string;
    trace_id: string;
    trace_ts: string;
}

export interface Host extends Stats {
    host: string;
    error_rate: number;
    endpoints: SpanGroup[];
}

export interface CacheKey {
    key: string;
    reads: number;
    writes: number;
    deletes: number;
    hits: number;
    lookups: number;
    hit_rate: number | null;
    total_time: number;
}

export interface RouteIssue {
    issue_id: number;
    title: string;
    level: string;
    events: number;
    last_seen: string;
}

export interface TraceProject {
    id: number;
    name: string;
    slug: string;
}

export interface TraceError {
    project_id: number;
    event_id: string;
    issue_id: number | null;
    title: string;
    level: string;
    ts: string;
}

export interface WaterfallRow {
    id: string;
    depth: number;
    kind: 'transaction' | 'span';
    project_id: number;
    op: string;
    description: string;
    group_hash: string;
    offset_ms: number;
    duration_ms: number;
    self_ms: number;
    status: string;
    http_status: number | null;
    cache_hit: boolean | null;
    parent_missing: boolean;
    errors: TraceError[];
    repeat: number;
    members: WaterfallRow[];
}

export interface TransactionView extends PayloadDetails {
    id: string;
    project_id: number;
    ts: string;
    name: string;
    op: string;
    status: string;
    http_method: string;
    http_status: number | null;
    duration_ms: number;
    environment: string;
    release: string;
    /** The host that served it (server_name). */
    server: string;
}

/** One request of a route (telemetry.RequestRow). */
export interface RequestRow {
    ts: string;
    trace_id: string;
    method: string;
    url: string;
    http_status: number | null;
    duration_ms: number;
    environment: string;
    user: string;
}

export interface RequestCounts {
    ok: number;
    '4xx': number;
    '5xx': number;
}

export interface RequestFilter {
    slower: '' | 'avg' | 'p50' | 'p95' | 'p99';
    status: '' | 'ok' | '4xx' | '5xx';
    page: number;
}

export interface TraceView {
    trace_id: string;
    start: string;
    duration_ms: number;
    projects: TraceProject[];
    spans: number;
    errors: number;
    rows: WaterfallRow[];
    missing: number;
    spans_dropped: number;
    transactions: TransactionView[];
}

/** The periods of the views, short labels for the period switch. */
export const periods = [
    { value: '1h', label: 'Last hour' },
    { value: '6h', label: 'Last 6 hours' },
    { value: '24h', label: 'Last 24 hours' },
    { value: '7d', label: 'Last 7 days' },
    { value: '30d', label: 'Last 30 days' },
];

/** A path with the shared environment, period (or custom range) and user, plus extra query values. */
export function withFilters(
    path: string,
    filters: Pick<PerformanceFilters, 'environment' | 'period' | 'from' | 'to'> & { user?: string },
    extra: Record<string, string> = {},
): string {
    const query = new URLSearchParams();
    const shared = {
        environment: filters.environment,
        period: filters.period,
        user: filters.user ?? '',
        from: filters.from ?? '',
        to: filters.to ?? '',
    };
    for (const [k, v] of Object.entries({ ...shared, ...extra })) {
        if (v) {
            query.set(k, v);
        }
    }
    const s = query.toString();
    return s ? `${path}?${s}` : path;
}

/** 0.42 ms, 12 ms, 1.4 s, 2.1 min. */
export function duration(ms: number | null | undefined): string {
    if (ms == null) {
        return '—';
    }
    if (ms === 0) {
        return '0 ms';
    }
    if (ms < 1) {
        return `${ms.toFixed(2)} ms`;
    }
    if (ms < 1000) {
        return `${ms < 10 ? ms.toFixed(1) : Math.round(ms)} ms`;
    }
    if (ms < 60_000) {
        return `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)} s`;
    }
    return `${(ms / 60_000).toFixed(1)} min`;
}

/** Weighted counts are fractional with sampling: whole numbers, compact past 10,000. */
export function count(n: number): string {
    return Math.round(n).toLocaleString('en', n >= 10_000 ? { notation: 'compact', maximumFractionDigits: 1 } : {});
}

export function percent(ratio: number | null | undefined): string {
    if (ratio == null) {
        return '—';
    }
    const p = ratio * 100;
    return `${p > 0 && p < 0.1 ? '<0.1' : p.toFixed(p < 10 ? 1 : 0)}%`;
}
