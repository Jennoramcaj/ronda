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
