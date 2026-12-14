// The props of the log views, as apps/web/telemetry sends them.

export interface LogRow {
    id: string;
    ts: string;
    level: string;
    body: string;
    template: string;
    environment: string;
    release: string;
    trace_id: string;
    span_id: string;
    attributes: Record<string, string | number | boolean | null>;
}

export interface LogFilters {
    environment: string;
    period: string;
    level: string;
    query: string;
    trace: string;
    attribute: string;
    value: string;
    before_ts: string;
    before_id: string;
    from: string;
    to: string;
}

export interface LogBucket {
    t: string;
    trace: number;
    debug: number;
    info: number;
    warn: number;
    error: number;
    fatal: number;
}

export const logLevels = ['trace', 'debug', 'info', 'warn', 'error', 'fatal'] as const;

export const levelColors: Record<string, string> = {
    trace: 'var(--data-muted)',
    debug: 'var(--data-muted)',
    info: 'var(--data-info)',
    warn: 'var(--data-warn)',
    error: 'var(--data-error)',
    fatal: 'var(--data-error)',
};

export const logLevelTones: Record<string, 'gray' | 'indigo' | 'amber' | 'red'> = {
    trace: 'gray',
    debug: 'gray',
    info: 'indigo',
    warn: 'amber',
    error: 'red',
    fatal: 'red',
};
