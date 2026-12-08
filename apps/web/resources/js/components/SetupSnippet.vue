<script setup lang="ts">
import { computed } from 'vue';

// SDK setup for each platform, with the personal-data defaults that
// docs/architecture.md ("Dati personali") asks for.
const props = defineProps<{ platform: string; dsn: string }>();

const steps = computed(() => {
    switch (props.platform) {
        case 'laravel':
            return [
                { title: 'Install the SDK', code: 'composer require sentry/sentry-laravel' },
                {
                    title: 'Add the DSN to .env, without personal data',
                    code: `SENTRY_LARAVEL_DSN=${props.dsn}\nSENTRY_SEND_DEFAULT_PII=false`,
                },
                {
                    title: "Keep 'send_default_pii' off in config/sentry.php",
                    code: "'send_default_pii' => env('SENTRY_SEND_DEFAULT_PII', false),",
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
                    title: 'Allow your site to send events',
                    code: "Add your site's origin under Allowed origins in the project settings.",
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
            <pre class="overflow-x-auto rounded-md bg-gray-100 p-3 font-mono text-xs dark:bg-gray-800">{{
                step.code
            }}</pre>
        </li>
    </ol>
</template>
