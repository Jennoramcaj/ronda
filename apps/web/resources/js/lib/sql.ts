// SQL from the SDKs, read for display only: tokens to colour it, its kind (read, write…), and a layout
// with one clause per line. It never runs or validates anything: a query it doesn't understand still
// comes out whole, as plain tokens.

export type TokenKind =
    | 'keyword'
    | 'function'
    | 'string'
    | 'identifier'
    | 'number'
    | 'param'
    | 'comment'
    | 'punct'
    | 'word'
    | 'space';
export interface Token {
    text: string;
    kind: TokenKind;
}

const keywords = new Set(
    `select from where and or not in is null like ilike between join left right inner outer full cross on as group by
    order having limit offset insert into values update set delete returning with recursive union all distinct case
    when then else end exists asc desc nulls first last create table alter drop index begin commit rollback lock for
    share nowait skip locked conflict do nothing true false default primary key references cascade if replace truncate
    show pragma savepoint release explain analyze using natural over partition window interval cast any some except
    intersect lateral only start transaction isolation level read write`
        .split(/\s+/)
        .filter(Boolean),
);

const patterns: [TokenKind, RegExp][] = [
    ['space', /^\s+/],
    ['comment', /^(--[^\n]*|\/\*[\s\S]*?(\*\/|$))/],
    ['string', /^'(?:[^']|'')*'?/],
    ['identifier', /^("(?:[^"]|"")*"?|`[^`]*`?|\[[^\]]*\]?)/],
    ['number', /^\d+(\.\d+)?\b/],
    ['param', /^(\?|\$\d+|:[A-Za-z_]\w*)/],
    ['word', /^[A-Za-z_][\w$]*/],
];

export function tokenize(sql: string): Token[] {
    const out: Token[] = [];
    let rest = sql;
    while (rest) {
        let kind: TokenKind = 'punct';
        let text = rest[0];
        for (const [k, re] of patterns) {
            const m = re.exec(rest);
            if (m && m[0]) {
                kind = k;
                text = m[0];
                break;
            }
        }
        if (kind === 'word') {
            const lower = text.toLowerCase();
            kind = keywords.has(lower) ? 'keyword' : /^\s*\(/.test(rest.slice(text.length)) ? 'function' : 'word';
        }
        out.push({ text, kind });
        rest = rest.slice(text.length);
    }
    return out;
}

export type QueryType = 'read' | 'write' | 'schema' | 'transaction' | 'other';

const firstWords: Record<string, QueryType> = {
    select: 'read',
    show: 'read',
    explain: 'read',
    pragma: 'read',
    describe: 'read',
    values: 'read',
    insert: 'write',
    update: 'write',
    delete: 'write',
    merge: 'write',
    replace: 'write',
    upsert: 'write',
    truncate: 'write',
    create: 'schema',
    alter: 'schema',
    drop: 'schema',
    rename: 'schema',
    begin: 'transaction',
    start: 'transaction',
    commit: 'transaction',
    rollback: 'transaction',
    savepoint: 'transaction',
    release: 'transaction',
};

/** What a query does, from its first word; a WITH is a write when its statement, at the top level, writes. */
export function queryType(sql: string): QueryType {
    const words = tokenize(sql).filter((t) => t.kind === 'keyword' || t.kind === 'word');
    const first = words[0]?.text.toLowerCase() ?? '';
    if (first === 'with') {
        let depth = 0;
        for (const t of tokenize(sql)) {
            if (t.text === '(') depth++;
            else if (t.text === ')') depth--;
            else if (depth === 0 && /^(insert|update|delete|merge)$/i.test(t.text)) return 'write';
        }
        return 'read';
    }
    return firstWords[first] ?? 'other';
}

const clauses = new Set([
    'select',
    'from',
    'where',
    'having',
    'limit',
    'offset',
    'values',
    'set',
    'returning',
    'union',
    'insert',
    'update',
    'delete',
    'with',
    'group',
    'order',
]);
const joinStarts = new Set(['join', 'left', 'right', 'inner', 'outer', 'full', 'cross', 'natural']);

/**
 * One clause per line, its content indented below it: joins and the ANDs of a condition on lines of their
 * own, the columns of a SELECT one per line. Only at the top level: what's in parentheses stays inline.
 */
export function formatSql(sql: string): Token[][] {
    const lines: Token[][] = [[]];
    const line = () => lines[lines.length - 1];
    const newline = (indent: boolean) => {
        if (line().length) lines.push([]);
        if (indent) line().push({ text: '  ', kind: 'space' });
    };
    const space = () => {
        const last = line()[line().length - 1];
        if (last && last.kind !== 'space') line().push({ text: ' ', kind: 'space' });
    };
    let depth = 0;
    let clause = '';
    let previous = '';
    for (const t of tokenize(sql)) {
        if (t.kind === 'space') {
            space();
            continue;
        }
        const word = t.kind === 'keyword' ? t.text.toLowerCase() : '';
        if (depth === 0 && word === 'from' && previous === 'delete') {
            space();
            line().push(t);
            newline(true);
        } else if (depth === 0 && clauses.has(word)) {
            newline(false);
            line().push(t);
            clause = word;
            if (word !== 'group' && word !== 'order' && word !== 'union' && word !== 'insert' && word !== 'delete') {
                newline(true);
            }
        } else if (depth === 0 && word === 'by' && (previous === 'group' || previous === 'order')) {
            space();
            line().push(t);
            newline(true);
        } else if (depth === 0 && joinStarts.has(word) && !joinStarts.has(previous)) {
            newline(true);
            line().push(t);
        } else if (depth === 0 && (word === 'and' || word === 'or') && (clause === 'where' || clause === 'having')) {
            newline(true);
            line().push(t);
        } else if (
            depth === 0 &&
            t.text === ',' &&
            (clause === 'select' || clause === 'set' || clause === 'group' || clause === 'order')
        ) {
            line().push(t);
            newline(true);
        } else {
            line().push(t);
            if (t.text === '(') depth++;
            if (t.text === ')') depth = Math.max(0, depth - 1);
        }
        if (t.kind !== 'comment') previous = word || t.text.toLowerCase();
    }
    // No line ends, or is only, a space.
    return lines
        .map((l) => {
            while (l.length && l[l.length - 1].kind === 'space') l.pop();
            return l;
        })
        .filter((l) => l.some((t) => t.kind !== 'space'));
}
