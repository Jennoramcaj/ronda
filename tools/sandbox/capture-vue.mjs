#!/usr/bin/env node
// Captures envelopes from the Vue sandbox with headless Chromium into
// fixtures/_captured/sentry.javascript.vue/. Development only.
import { execFileSync, spawn } from 'node:child_process';
import { existsSync, mkdtempSync, openSync, rmSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '../..');
const app = path.join(here, 'vue');
const captures = path.join(root, 'fixtures', '_captured');
const RECORDER = 'http://127.0.0.1:8099';
const WEB = 'http://127.0.0.1:4173';
// The Laravel sandbox, called by the "distributed" scenarios (capture-laravel.sh starts it the same way).
const LARAVEL = 'http://127.0.0.1:8001';
const compose = (...args) => execFileSync('docker', ['compose', '-f', path.join(here, 'compose.yml'), ...args], { stdio: 'ignore' });
let laravelStarted = false;
const TIMEOUT_MS = Number(process.env.TIMEOUT ?? 30) * 1000;
// SANDBOX_DSN sends the scenarios to another DSN (such as a local ingest) instead of the recorder.
// Nothing is captured or verified then.
const DSN = process.env.SANDBOX_DSN;

const tmp = mkdtempSync(path.join(tmpdir(), 'ronda-capture-vue-'));
const children = [];
let browser;

async function cleanup() {
    await browser?.close().catch(() => {});
    if (laravelStarted) {
        try {
            compose('down', '--timeout', '2');
        } catch {}
    }
    for (const child of children) child.kill();
    rmSync(tmp, { recursive: true, force: true });
}
process.on('SIGINT', () => cleanup().then(() => process.exit(130)));
process.on('SIGTERM', () => cleanup().then(() => process.exit(143)));

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function reachable(url) {
    try {
        await fetch(url);
        return true;
    } catch {
        return false;
    }
}

async function waitFor(url) {
    const deadline = Date.now() + 30_000;
    while (!(await reachable(url))) {
        if (Date.now() > deadline) throw new Error(`timeout waiting for ${url}`);
        await sleep(200);
    }
}

function start(command, args, options = {}) {
    const log = openSync(path.join(tmp, `${path.basename(command)}.log`), 'a');
    const child = spawn(command, args, { stdio: ['ignore', log, log], ...options });
    children.push(child);
    return child;
}

async function setScenario(name) {
    if (DSN) return;
    const res = await fetch(`${RECORDER}/_ronda/scenario`, { method: 'POST', body: JSON.stringify({ name }) });
    if (!res.ok) throw new Error(`set scenario ${name}: ${res.status}`);
}

async function received(name) {
    const res = await fetch(`${RECORDER}/_ronda/captures?scenario=${name}`);
    const { captures } = await res.json();
    return captures.flatMap((c) => c.types).sort();
}

function missing(required, got) {
    const pool = [...got];
    return required.filter((type) => {
        const i = pool.indexOf(type);
        if (i < 0) return true;
        pool.splice(i, 1);
        return false;
    });
}

const rows = [];
let failed = false;

async function scenario(name, required, optional, run) {
    console.log(`==> ${name}`);
    await setScenario(name);
    await run();
    if (DSN) {
        await sleep(1000);
        rows.push([name, '-', 'sent']);
        return;
    }

    const deadline = Date.now() + TIMEOUT_MS;
    let got = await received(name);
    while (missing(required, got).length > 0 && Date.now() < deadline) {
        await sleep(500);
        got = await received(name);
    }
    await sleep(1000);
    got = await received(name);

    const lacking = missing(required, got);
    let status = 'OK';
    if (lacking.length > 0) {
        status = `MISSING: ${lacking.join(' ')}`;
        failed = true;
    }
    for (const type of optional) {
        if (!got.includes(type)) status += ` (optional missing: ${type})`;
    }
    const counts = Object.entries(Object.groupBy(got, (t) => t)).map(([t, list]) => `${t}×${list.length}`);
    rows.push([name, counts.join(', '), status]);
}

// Hiding the page (by navigating away) makes the SDK send client reports and flush.
async function leave(page) {
    await page.evaluate(() => window.Sentry.flush(2000));
    await page.goto('about:blank');
    await page.close();
}

try {
    for (const url of DSN ? [WEB, LARAVEL] : [RECORDER, WEB, LARAVEL]) {
        if (await reachable(url)) throw new Error(`something is already listening on ${url}: stop it first`);
    }

    if (DSN) {
        console.log(`==> sending to ${DSN} (no recorder, nothing verified)`);
    } else {
        console.log('==> recorder');
        execFileSync('go', ['build', '-o', path.join(tmp, 'recorder'), './apps/ingest/cmd/recorder'], { cwd: root });
        rmSync(path.join(captures, 'sentry.javascript.vue'), { recursive: true, force: true });
        start(path.join(tmp, 'recorder'), ['-dir', captures]);
        await waitFor(`${RECORDER}/_ronda/captures`);
    }

    // The Laravel sandbox sends to the same recorder (host.docker.internal:8099) or SANDBOX_DSN.
    console.log('==> laravel sandbox (container)');
    compose('build', '--quiet');
    compose('run', '--rm', '-T', 'laravel', 'sh', '-c',
        'composer install --no-interaction --quiet && ([ -f .env ] || (cp .env.example .env && php artisan key:generate --quiet)) && php artisan migrate:fresh --seed --force --quiet');
    laravelStarted = true;
    compose('up', '-d', 'laravel');
    await waitFor(`${LARAVEL}/up`);

    console.log('==> sandbox app');
    if (!existsSync(path.join(app, 'node_modules'))) execFileSync('npm', ['ci'], { cwd: app, stdio: 'ignore' });
    execFileSync('npm', ['run', 'build'], {
        cwd: app,
        stdio: 'ignore',
        env: { ...process.env, ...(DSN && { VITE_SENTRY_DSN: DSN }) },
    });
    start(path.join(app, 'node_modules', '.bin', 'vite'), ['preview', '--host', '127.0.0.1', '--port', '4173', '--strictPort'], {
        cwd: app,
    });
    await waitFor(WEB);

    const { chromium } = createRequire(path.join(app, 'package.json'))('playwright');
    browser = await chromium.launch({ headless: true });

    let page = await browser.newPage();
    await scenario('error-component', ['event'], [], async () => {
        await page.goto(`${WEB}/broken`);
        await page.evaluate(() => window.Sentry.flush(2000));
    });
    await leave(page);

    page = await browser.newPage();
    await page.goto(`${WEB}/`);
    await scenario('error-handler', ['event'], [], async () => {
        await page.click('#throw-handler');
        await page.evaluate(() => window.Sentry.flush(2000));
    });
    await leave(page);

    // traceLifecycle 'static' sends transaction items; the SDK default 'stream' sends span items.
    for (const [suffix, lifecycle, item] of [
        ['', 'static', 'transaction'],
        ['-stream', null, 'span'],
    ]) {
        const query = lifecycle ? `?traceLifecycle=${lifecycle}` : '';
        page = await browser.newPage();
        await scenario(`pageload${suffix}`, [item], [], async () => {
            await page.goto(`${WEB}/${query}`);
        });
        await scenario(`navigation${suffix}`, [item], [], async () => {
            await page.click('#link-about');
            await page.waitForURL(`${WEB}/about`);
        });
        await leave(page);

        // fetch: a pageload with two requests to the sandbox, with ids and query strings in their URLs.
        page = await browser.newPage();
        await scenario(`fetch${suffix}`, [item], [], async () => {
            await page.goto(`${WEB}/items${query}`);
            await page.waitForFunction(() => document.querySelectorAll('#items li').length === 2);
        });
        await leave(page);
    }

    // distributed: the page calls the Laravel sandbox with sentry-trace and baggage, and its
    // transaction joins the browser's trace (the Laravel one in sentry.php.laravel).
    for (const [suffix, lifecycle, item] of [
        ['', 'static', 'transaction'],
        ['-stream', null, 'span'],
    ]) {
        const query = lifecycle ? `?traceLifecycle=${lifecycle}` : '';
        page = await browser.newPage();
        await scenario(`distributed${suffix}`, [item, 'transaction'], [], async () => {
            await page.goto(`${WEB}/distributed${query}`);
            await page.waitForFunction(() => document.querySelector('#distributed')?.textContent !== '');
        });
        await leave(page);
    }

    // logs: Sentry.logger, one log with a template (logger.fmt), one without and one with a sensitive key.
    page = await browser.newPage();
    await page.goto(`${WEB}/?traceLifecycle=static`);
    await scenario('logs', ['log'], [], async () => {
        await page.evaluate(() => {
            const { logger } = window.Sentry;
            logger.info(logger.fmt`Cart ${'cart-42'} checked out with ${3} items`, { 'cart.total': 59.9, 'checkout.express': true });
            logger.warn('Slow render of the items list', { 'render.ms': 812, password: 'not-a-real-password' });
            return window.Sentry.flush(2000);
        });
    });
    await leave(page);

    await scenario('sample-rate', ['transaction'], ['client_report'], async () => {
        for (let i = 0; i < 20; i++) {
            const p = await browser.newPage();
            await p.goto(`${WEB}/?tracesSampleRate=0.25&traceLifecycle=static`);
            await sleep(1500);
            await leave(p);
        }
    });

    await setScenario('unsorted');
} catch (err) {
    console.error(err.message);
    failed = true;
} finally {
    await cleanup();
}

const table = [['SCENARIO', 'RECEIVED', 'STATUS'], ...rows];
const widths = [0, 1].map((i) => Math.max(...table.map((r) => r[i].length)));
console.log();
for (const r of table) console.log(`${r[0].padEnd(widths[0])}  ${r[1].padEnd(widths[1])}  ${r[2]}`);
console.log(`\ncaptures: ${path.join(captures, 'sentry.javascript.vue')}`);
process.exit(failed ? 1 : 0);
