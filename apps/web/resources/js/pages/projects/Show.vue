<script setup lang="ts">
import { Head, Link, usePage } from '@inertiajs/vue3';

import Badge from '@/components/Badge.vue';
import Card from '@/components/Card.vue';
import SetupSnippet from '@/components/SetupSnippet.vue';

defineProps<{
    project: { name: string; slug: string; platform: string };
    receivedEvents: boolean;
    dsn?: string;
}>();

const page = usePage();
const org = page.props.organization!;
</script>

<template>
    <Head :title="project.name" />
    <div class="flex items-center justify-between">
        <h1 class="flex items-center gap-2 text-xl font-semibold">
            {{ project.name }} <Badge>{{ project.platform }}</Badge>
        </h1>
        <Link :href="`/orgs/${org.slug}/projects/${project.slug}/settings`" class="text-sm underline">Settings</Link>
    </div>

    <Card title="Issues arrive in the next phase">
        <p class="text-sm text-gray-600 dark:text-gray-400">
            {{
                receivedEvents
                    ? 'Events are arriving. The issue list comes with the next release.'
                    : 'No events yet. Set up the SDK with this DSN, then trigger an error.'
            }}
        </p>
    </Card>

    <Card v-if="!receivedEvents && dsn" title="Send your first event">
        <p class="mb-4 font-mono text-sm break-all select-all">{{ dsn }}</p>
        <SetupSnippet :platform="project.platform" :dsn="dsn" />
    </Card>
</template>
