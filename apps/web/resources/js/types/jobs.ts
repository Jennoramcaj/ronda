import { duration } from '@/types/performance';

// The props of the job and scheduler views, as apps/web/telemetry and handlers/monitors send them.

export interface Job {
    name: string;
    queue: string;
}

export interface JobRow extends Job {
    jobs: number;
    attempts: number;
    failed_attempts: number;
    failure_rate: number;
    p50: number | null;
    p95: number | null;
    p99: number | null;
    latency: number | null;
}

export interface JobPoint {
    t: string;
    jobs: number;
    attempts: number;
    failed_attempts: number;
    p50: number | null;
    p95: number | null;
    latency: number | null;
}

export type AttemptOutcome = 'ok' | 'failed' | 'released' | 'not_reported';

export interface JobAttempt {
    retry_count: number;
    outcome: AttemptOutcome;
    ts: string | null;
    duration_ms: number | null;
    trace_id: string;
    issues: { issue_id: number; title: string; level: string }[];
}

export interface RecentJob {
    message_id: string;
    started: string;
    outcome: 'ok' | 'failed';
    environment: string;
    /** Attempts before the first known one found in no stored row. */
    earlier_not_found: number;
    attempts: JobAttempt[];
}

export const outcomeLabels: Record<AttemptOutcome, string> = {
    ok: 'ok',
    failed: 'failed',
    released: 'released',
    not_reported: 'not reported',
};

export const outcomeTones: Record<AttemptOutcome, 'green' | 'red' | 'amber' | 'gray'> = {
    ok: 'green',
    failed: 'red',
    released: 'amber',
    not_reported: 'gray',
};

export type MonitorState = 'unknown' | 'ok' | 'missed' | 'failed' | 'timeout';

export interface MonitorRow {
    id: number;
    environment: string;
    slug: string;
    schedule_type: string | null;
    schedule_value: string | null;
    schedule_unit: string | null;
    timezone: string;
    checkin_margin: number;
    max_runtime: number;
    state: MonitorState;
    last_checkin_at: string | null;
    last_status: string | null;
    next_expected_at: string | null;
    muted: boolean;
    created_at: string;
    schedule: string;
    last_duration_ms: number | null;
}

export type RunStatus = 'ok' | 'error' | 'running' | 'timeout' | 'missed';

export interface MonitorRun {
    check_in_id: string;
    status: RunStatus;
    start: string;
    end: string | null;
    duration_ms: number | null;
    trace_id: string;
}

export const stateTones: Record<MonitorState, 'gray' | 'green' | 'amber' | 'red'> = {
    unknown: 'gray',
    ok: 'green',
    missed: 'amber',
    failed: 'red',
    timeout: 'red',
};

export const runColors: Record<RunStatus, string> = {
    ok: 'var(--data-ok)',
    error: 'var(--data-error)',
    timeout: 'var(--data-error)',
    missed: 'var(--data-warn)',
    running: 'var(--data-info)',
};

/** A run's duration: from the check-ins' sent_at, which has seconds, 0 is under a second. */
export function runDuration(ms: number | null): string {
    return ms === 0 ? '< 1 s' : duration(ms);
}
