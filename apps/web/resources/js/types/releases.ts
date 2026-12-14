// The props of the release views, as apps/web/telemetry sends them.

export interface SessionStats {
    started: number;
    exited: number;
    errored: number;
    crashed: number;
    abnormal: number;
    unhandled: number;
    users: number;
    crashed_users: number;
    crash_free_sessions: number | null;
    crash_free_users: number | null;
}

export interface ReleaseRow extends SessionStats {
    release: string;
    first_seen: string | null;
    last_seen: string | null;
    adoption: number | null;
    new_issues: number;
}

export interface SessionPoint extends SessionStats {
    t: string;
}

export interface ReleaseIssue {
    issue_id: number;
    title: string;
    level: string;
    status: string;
    times_seen: number;
    first_seen: string;
    regressed_at: string | null;
}

/** A crash-free rate as a percentage with two decimals: 99.95% and 100% read apart. */
export function crashFree(rate: number | null): string {
    return rate === null ? '—' : `${(Math.floor(rate * 10000) / 100).toFixed(2)}%`;
}
