<script setup lang="ts">
import { Check, Copy } from '@lucide/vue';
import { computed, ref } from 'vue';

import Button from '@/components/Button.vue';

// SDK setup for each platform; docs/architecture.md ("Dati personali") wants
// what each one sends about users said where it is set.
const props = defineProps<{ platform: string; dsn: string }>();

const copied = ref<number | null>(null);
async function copy(i: number, code: string) {
    await navigator.clipboard.writeText(code);
    copied.value = i;
    setTimeout(() => copied.value === i && (copied.value = null), 2000);
}

const steps = computed((): { title: string; code?: string }[] => {
    switch (props.platform) {
        case 'laravel':
            return [
                { title: 'Install the SDK', code: 'composer require sentry/sentry-laravel' },
                {
                    title: 'Report exceptions in bootstrap/app.php: without it, requests and jobs are traced but no error reaches Ronda',
                    code: `use Sentry\\Laravel\\Integration;

->withExceptions(function (Exceptions $exceptions): void {
    Integration::handles($exceptions);
})`,
                },
                {
                    title: "Add to .env: requests, jobs and 404s traced; SENTRY_SEND_DEFAULT_PII sends the user's id and email (false keeps them out)",
                    code: `SENTRY_LARAVEL_DSN=${props.dsn}
SENTRY_SEND_DEFAULT_PII=true
SENTRY_TRACES_SAMPLE_RATE=1.0
SENTRY_TRACE_MISSING_ROUTES_ENABLED=true
SENTRY_ENVIRONMENT=production`,
                },
                {
                    title: 'Apply it: PHP-FPM (or Octane) and the queue workers keep the old config until reloaded',
                    code: `php artisan config:cache
sudo systemctl reload php8.4-fpm   # your PHP version; with Octane: php artisan octane:reload
php artisan queue:restart`,
                },
            ];
        case 'javascript':
            return [
                { title: 'Install the SDK (version 11)', code: 'npm install @sentry/browser' },
                {
                    title: 'Initialize it, collecting no personal data: dataCollection collects everything unless restricted',
                    code: `import * as Sentry from '@sentry/browser';

Sentry.init({
    dsn: '${props.dsn}',
    dataCollection: {
        userInfo: false,
        cookies: false,
        httpHeaders: false,
        httpBodies: [],
        urlQueryParams: false,
    },
});`,
                },
                {
                    title: 'Allow your site to send events: add its origin under Allowed origins in the project settings',
                },
            ];
        case 'react-native':
            return [
                { title: 'Install the SDK', code: 'npx expo install @sentry/react-native' },
                {
                    title: 'Initialize it without personal data',
                    code: `import * as Sentry from '@sentry/react-native';

Sentry.init({
    dsn: '${props.dsn}',
    sendDefaultPii: false,
});`,
                },
            ];
        default:
            return [{ title: 'Point any Sentry SDK at this DSN, with personal data off', code: props.dsn }];
    }
});
</script>

<template>
    <ol class="flex flex-col gap-4">
        <li v-for="(step, i) in steps" :key="i" class="flex flex-col gap-2">
            <p class="text-sm font-medium">{{ i + 1 }}. {{ step.title }}</p>
            <div v-if="step.code" class="relative">
                <pre class="overflow-x-auto rounded-md bg-muted p-3 pr-20 font-mono text-xs">{{ step.code }}</pre>
                <Button variant="secondary" size="sm" class="absolute top-1.5 right-1.5" @click="copy(i, step.code)">
                    <component :is="copied === i ? Check : Copy" class="size-3.5" />
                    {{ copied === i ? 'Copied' : 'Copy' }}
                </Button>
            </div>
        </li>
    </ol>
</template>
