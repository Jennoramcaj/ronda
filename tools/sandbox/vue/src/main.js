import * as Sentry from '@sentry/vue';
import { createApp } from 'vue';
import { createRouter, createWebHistory } from 'vue-router';

import App from './App.vue';
import About from './pages/About.vue';
import Broken from './pages/Broken.vue';
import Distributed from './pages/Distributed.vue';
import Home from './pages/Home.vue';
import Items from './pages/Items.vue';

const router = createRouter({
    history: createWebHistory(),
    routes: [
        { path: '/', name: 'home', component: Home },
        { path: '/about', name: 'about', component: About },
        { path: '/broken', name: 'broken', component: Broken },
        { path: '/items', name: 'items', component: Items },
        { path: '/distributed', name: 'distributed', component: Distributed },
    ],
});

const app = createApp(App);

// Sandbox only: the capture runner picks sample rate and trace lifecycle per scenario.
const params = new URLSearchParams(location.search);
const sampleRate = Number(params.get('tracesSampleRate') ?? '1');
// SDK 11 defaults to 'stream' (span items); 'static' sends transaction items.
const traceLifecycle = params.get('traceLifecycle') ?? undefined;

Sentry.init({
    app,
    // The runner sets VITE_SENTRY_DSN at build time to send to another DSN, such as a local ingest.
    dsn: import.meta.env.VITE_SENTRY_DSN || 'http://public@127.0.0.1:8099/1',
    environment: 'sandbox',
    release: 'ronda-sandbox-vue@1.0.0',
    integrations: [Sentry.browserTracingIntegration({ router })],
    tracesSampleRate: sampleRate,
    // The Laravel sandbox of the "distributed" scenario gets the trace headers.
    tracePropagationTargets: [/^\//, /^http:\/\/127\.0\.0\.1:8001\//],
    ...(traceLifecycle && { traceLifecycle }),
    // SDK 11 replaced sendDefaultPii with dataCollection, which collects everything by default.
    dataCollection: {
        userInfo: false,
        cookies: false,
        httpHeaders: false,
        httpBodies: [],
        urlQueryParams: false,
    },
});

// Sandbox only: lets the capture runner call Sentry.flush().
window.Sentry = Sentry;

app.use(router).mount('#app');
