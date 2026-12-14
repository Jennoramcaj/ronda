<script setup lang="ts">
import { Head, router, usePage } from '@inertiajs/vue3';
import { ref } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import Dialog from '@/components/Dialog.vue';
import PageHeader from '@/components/PageHeader.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import WebhookForm from '@/components/WebhookForm.vue';
import { deliveryTones, type ProjectWebhook, webhookEventLabels } from '@/types/issues';

const props = defineProps<{
    project: { name: string; slug: string };
    webhooks: ProjectWebhook[];
    formats: string[];
    events: string[];
    canManage: boolean;
}>();

const page = usePage();
const org = page.props.organization!;
const action = `/orgs/${org.slug}/projects/${props.project.slug}/settings/notifications`;
const creating = ref(false);
const editing = ref<number | null>(null);

function sendTest(webhook: ProjectWebhook) {
    router.post(`${action}/${webhook.id}/tests`, {}, { preserveScroll: true });
}

function remove(webhook: ProjectWebhook) {
    if (confirm(`Delete this ${webhook.format} webhook? It stops receiving this project's notifications.`)) {
        router.delete(`${action}/${webhook.id}`, { preserveScroll: true });
    }
}
</script>

<template>
    <Head :title="`${project.name} notifications`" />
    <PageHeader
        title="Notifications"
        description="Webhooks of this project: new issues always, and the other events you choose."
    >
        <Button variant="secondary" :href="`/orgs/${org.slug}/projects/${project.slug}/settings`">Settings</Button>
    </PageHeader>

    <Card v-if="page.flash.webhookSecret" title="Signing secret">
        <p class="text-sm">
            Verify the <span class="font-mono">X-Ronda-Signature</span> header with this secret. It's shown only once.
        </p>
        <p class="mt-2 rounded-md bg-muted p-3 font-mono text-sm break-all select-all">
            {{ page.flash.webhookSecret }}
        </p>
    </Card>

    <div class="flex items-center justify-between">
        <p class="text-sm text-muted-foreground">
            The organization's channels and rules are in the Alerts tab and the Alerts page.
        </p>
        <Dialog v-if="canManage" v-model:open="creating" title="New webhook">
            <template #trigger><Button>Add webhook</Button></template>
            <WebhookForm :action="action" :formats="formats" :event-choices="events" @saved="creating = false" />
        </Dialog>
    </div>

    <Card
        v-for="webhook in webhooks"
        :key="webhook.id"
        :title="`${webhook.format[0].toUpperCase()}${webhook.format.slice(1)} webhook`"
    >
        <div class="flex flex-wrap items-start justify-between gap-4">
            <div class="flex flex-col gap-2 text-sm">
                <p class="font-mono">{{ webhook.url }}</p>
                <p class="flex flex-wrap gap-1">
                    <Badge tone="indigo">New issue</Badge>
                    <Badge v-for="event in webhook.events" :key="event" tone="indigo">{{
                        webhookEventLabels[event] ?? event
                    }}</Badge>
                </p>
            </div>
            <div v-if="canManage" class="flex flex-wrap gap-2">
                <Button variant="secondary" @click="sendTest(webhook)">Send test notification</Button>
                <Dialog
                    :open="editing === webhook.id"
                    title="Edit webhook"
                    @update:open="(open) => (editing = open ? webhook.id : null)"
                >
                    <template #trigger><Button variant="secondary">Edit</Button></template>
                    <WebhookForm
                        :action="action"
                        :webhook="webhook"
                        :formats="formats"
                        :event-choices="events"
                        @saved="editing = null"
                    />
                </Dialog>
                <Button variant="danger" @click="remove(webhook)">Delete</Button>
            </div>
        </div>

        <h3 class="mt-4 mb-2 text-sm font-medium">Recent deliveries</h3>
        <ul v-if="webhook.deliveries.length" class="flex flex-col gap-2 text-sm">
            <li v-for="d in webhook.deliveries" :key="d.id" class="flex flex-wrap items-baseline gap-2">
                <Badge :tone="deliveryTones[d.status]">{{ d.status }}</Badge>
                <span>{{ d.test ? 'Test' : 'Notification' }}</span>
                <span class="text-muted-foreground"><RelativeTime :at="d.created_at" /></span>
                <span v-if="d.attempts > 1" class="text-muted-foreground">{{ d.attempts }} attempts</span>
                <span v-if="d.last_error" class="w-full font-mono text-xs break-all text-destructive">{{
                    d.last_error
                }}</span>
            </li>
        </ul>
        <p v-else class="text-sm text-muted-foreground">None yet.</p>
    </Card>

    <Card v-if="!webhooks.length" title="No webhooks">
        <p class="text-sm text-muted-foreground">
            Add a Discord, Slack or signed JSON webhook to hear about this project's issues.
        </p>
    </Card>
</template>
