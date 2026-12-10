<script setup lang="ts">
import { Head, router, usePage } from '@inertiajs/vue3';
import { ref } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ChannelForm from '@/components/ChannelForm.vue';
import Dialog from '@/components/Dialog.vue';
import PageHeader from '@/components/PageHeader.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import { type AlertChannel, deliveryTones } from '@/types/issues';

defineProps<{ channels: AlertChannel[]; canManage: boolean; roles: string[]; formats: string[] }>();

const page = usePage();
const org = page.props.organization!;
const creating = ref(false);
const editing = ref<number | null>(null);

function base(channel: AlertChannel) {
    return `/orgs/${org.slug}/alerts/channels/${channel.id}`;
}

function sendTest(channel: AlertChannel) {
    router.post(`${base(channel)}/tests`, {}, { preserveScroll: true });
}

function regenerate(channel: AlertChannel) {
    if (confirm(`Replace the signing secret of "${channel.name}"? The current one stops working at once.`)) {
        router.post(`${base(channel)}/secret`, {}, { preserveScroll: true });
    }
}

function remove(channel: AlertChannel) {
    if (confirm(`Delete the "${channel.name}" channel? Its rules stop sending to it.`)) {
        router.delete(base(channel), { preserveScroll: true });
    }
}
</script>

<template>
    <Head title="Alerts" />
    <PageHeader
        title="Alert channels"
        description="Where alerts go: email to roles, or webhooks. Each project picks its channels in its alert rules."
    />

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
            Channels receive the alerts of the rules in each project's settings.
        </p>
        <Dialog v-if="canManage" v-model:open="creating" title="New channel">
            <template #trigger><Button>New channel</Button></template>
            <ChannelForm :roles="roles" :formats="formats" @saved="creating = false" />
        </Dialog>
    </div>

    <Card v-for="channel in channels" :key="channel.id" :title="channel.name">
        <div class="flex flex-wrap items-start justify-between gap-4">
            <div class="flex flex-col gap-1 text-sm">
                <p class="flex items-center gap-2">
                    <Badge tone="indigo">{{ channel.type }}</Badge>
                    <template v-if="channel.type === 'email'">to {{ (channel.roles ?? []).join(', ') }}</template>
                    <template v-else>
                        <Badge>{{ channel.format }}</Badge>
                        <span class="font-mono">{{ channel.url }}</span>
                    </template>
                </p>
            </div>
            <div v-if="canManage" class="flex flex-wrap gap-2">
                <Button variant="secondary" @click="sendTest(channel)">Send test notification</Button>
                <Dialog
                    :open="editing === channel.id"
                    title="Edit channel"
                    @update:open="(open) => (editing = open ? channel.id : null)"
                >
                    <template #trigger><Button variant="secondary">Edit</Button></template>
                    <ChannelForm :channel="channel" :roles="roles" :formats="formats" @saved="editing = null" />
                </Dialog>
                <Button v-if="channel.format === 'generic'" variant="secondary" @click="regenerate(channel)"
                    >New secret</Button
                >
                <Button variant="danger" @click="remove(channel)">Delete</Button>
            </div>
        </div>

        <h3 class="mt-4 mb-2 text-sm font-medium">Recent deliveries</h3>
        <ul v-if="channel.deliveries.length" class="flex flex-col gap-2 text-sm">
            <li v-for="d in channel.deliveries" :key="d.id" class="flex flex-wrap items-baseline gap-2">
                <Badge :tone="deliveryTones[d.status]">{{ d.status }}</Badge>
                <span>{{ d.test ? 'Test' : (d.project ?? 'Deleted project') }}</span>
                <span class="text-muted-foreground"><RelativeTime :at="d.created_at" /></span>
                <span v-if="d.attempts > 1" class="text-muted-foreground">{{ d.attempts }} attempts</span>
                <span v-if="d.last_error" class="w-full font-mono text-xs break-all text-destructive">{{
                    d.last_error
                }}</span>
            </li>
        </ul>
        <p v-else class="text-sm text-muted-foreground">None yet.</p>
    </Card>

    <Card v-if="!channels.length" title="No channels">
        <p class="text-sm text-muted-foreground">Without a channel, no alert is sent.</p>
    </Card>
</template>
