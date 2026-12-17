export type IssueStatus = 'unresolved' | 'resolved' | 'ignored';

export interface Point {
    t: string;
    n: number;
}

export interface IssueRow {
    id: number;
    title: string;
    culprit: string;
    level: string;
    platform: string;
    status: IssueStatus;
    first_seen: string;
    last_seen: string;
    times_seen: number;
    assignee_id: number | null;
    assignee_name: string | null;
    environments: string[];
}

export interface CursorPage<T> {
    data: T[];
    next_page_url: string | null;
    prev_page_url: string | null;
}

export interface IssueFilters {
    status: string;
    environment: string;
    period: string;
    query: string;
    sort: string;
    assignee: string;
}

export const levelTones: Record<string, 'gray' | 'indigo' | 'amber' | 'red'> = {
    fatal: 'red',
    error: 'red',
    warning: 'amber',
    info: 'indigo',
    debug: 'gray',
};

/** How an environment reads: events without one are "(none)". */
export function environmentLabel(environment: string): string {
    return environment === '' ? '(none)' : environment;
}

export interface Pair {
    key: string;
    value: string;
}

export interface Frame {
    file: string;
    function: string;
    line: number;
    column: number;
    in_app: boolean;
    pre_context: string[];
    context_line: string | null;
    post_context: string[];
}

export interface Exception {
    type: string;
    value: string;
    handled: boolean | null;
    mechanism: string;
    frames: Frame[];
    frames_omitted: number;
}

export interface Breadcrumb {
    timestamp: string | null;
    type: string;
    category: string;
    level: string;
    message: string;
    data: string;
}

/** The parts of a payload the event and the transaction views share (telemetry.PayloadDetails). */
export interface PayloadDetails {
    sdk: string;
    request: { method: string; url: string; headers: Pair[]; query: Pair[]; data: string } | null;
    user: Pair[];
    tags: Pair[];
    contexts: { name: string; pairs: Pair[] }[];
}

export interface EventView extends PayloadDetails {
    event_id: string;
    ts: string;
    occurred_at: string;
    received_at: string;
    level: string;
    platform: string;
    environment: string;
    release: string;
    exceptions: Exception[];
    minified: boolean;
    message: { formatted: string; template: string; params: string[] } | null;
    breadcrumbs: Breadcrumb[];
    trace_id: string;
    fingerprint_parts: string[];
    /** Framework and runtime, as name and version: Laravel, PHP. */
    versions: Pair[];
    raw: string;
    raw_truncated: boolean;
}

/** One of an issue's latest events (telemetry.Occurrence). */
export interface Occurrence {
    event_id: string;
    ts: string;
    kind: 'request' | 'job' | 'command' | '';
    method: string;
    source: string;
    message: string;
    user: string;
}

export interface Issue {
    id: number;
    title: string;
    culprit: string;
    level: string;
    platform: string;
    status: IssueStatus;
    first_seen: string;
    last_seen: string;
    times_seen: number;
    first_release: string | null;
    last_release: string | null;
    assignee_id: number | null;
    resolved_at: string | null;
    regressed_at: string | null;
    fingerprint_parts: string[];
}

export interface HistoryEntry {
    id: number;
    user_id: number | null;
    user_name: string | null;
    action: 'resolved' | 'ignored' | 'reopened' | 'assigned' | 'merged';
    data: {
        assignee_id?: number | null;
        assignee_name?: string | null;
        merged_issue_id?: number;
        merged_title?: string;
        api_key?: string;
        note?: string;
    } | null;
    created_at: string;
}

export type DeliveryStatus = 'pending' | 'sent' | 'failed';

export interface Delivery {
    id: number;
    test: boolean;
    status: DeliveryStatus;
    attempts: number;
    last_error: string | null;
    created_at: string;
    sent_at: string | null;
    project: string | null;
}

export interface AlertChannel {
    id: number;
    name: string;
    type: 'email' | 'webhook';
    roles: string[] | null;
    format: '' | 'generic' | 'slack' | 'discord';
    url: string;
    deliveries: Delivery[];
    rules: { project: string; project_slug: string; name: string; enabled: boolean }[];
}

export interface ProjectWebhook {
    id: number;
    format: 'generic' | 'slack' | 'discord';
    url: string;
    events: string[];
    deliveries: Delivery[];
}

export const webhookEventLabels: Record<string, string> = {
    regressed: 'Regression',
    assigned: 'Assignment',
    status_changed: 'Status change (resolved, ignored, reopened)',
};

export const deliveryTones: Record<DeliveryStatus, 'gray' | 'green' | 'red'> = {
    pending: 'gray',
    sent: 'green',
    failed: 'red',
};
