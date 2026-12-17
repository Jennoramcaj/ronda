<script setup lang="ts">
import { Head, Link, router, usePage } from '@inertiajs/vue3';
import { Copy, EllipsisVertical, KeyRound, Pencil, Plus, Send, Trash2, TriangleAlert } from '@lucide/vue';
import { computed, ref } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ChannelForm from '@/components/ChannelForm.vue';
import Dialog from '@/components/Dialog.vue';
import Dropdown from '@/components/Dropdown.vue';
import EmptyState from '@/components/EmptyState.vue';
import PageHeader from '@/components/PageHeader.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import { DropdownMenuItem, DropdownMenuSeparator } from '@/components/ui/dropdown-menu';
import { channelIcon, formats as formatInfo, rolesText } from '@/lib/alerts';
import type { AlertChannel, Delivery } from '@/types/issues';

const props = defineProps<{ channels: AlertChannel[]; canManage: boolean; roles: string[]; formats: string[] }>();

const page = usePage();
const org = page.props.organization!;
const creating = ref(false);
const editing = ref<AlertChannel | null>(null);
const copied = ref(false);

const unused = computed(() => props.channels.filter((c) => !c.rules.length).length);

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
    const rules = channel.rules.length ? ` ${channel.rules.length} rule(s) stop sending to it.` : '';
    if (confirm(`Delete the "${channel.name}" channel?${rules}`)) {
        router.delete(base(channel), { preserveScroll: true });
    }
}

async function copySecret() {
    await navigator.clipboard.writeText(page.flash.webhookSecret ?? '');
    copied.value = true;
}

function destination(channel: AlertChannel) {
    return channel.type === 'email'
        ? `Email · ${rolesText(channel.roles ?? [])}`
        : `${formatInfo[channel.format]?.label ?? 'Webhook'} · ${channel.url}`;
}

// The latest delivery that was not a test says whether the channel works.
function health(channel: AlertChannel): { tone: 'green' | 'red' | 'gray'; text: string; at?: string } {
    const last: Delivery | undefined = channel.deliveries[0];
    if (!last) return { tone: 'gray', text: 'Nothing sent yet' };
    if (last.status === 'failed') return { tone: 'red', text: 'Last delivery failed', at: last.created_at };
    if (last.status === 'pending') return { tone: 'gray', text: 'Sending', at: last.created_at };
    return { tone: 'green', text: 'Delivering', at: last.sent_at ?? last.created_at };
}

const dot = { green: 'bg-data-ok', red: 'bg-data-error', gray: 'bg-muted-foreground/50' };
</script>

<template>
    <Head title="Alert channels" />
    <PageHeader
        title="Alert channels"
        description="Where alerts go. Each project's alert rules choose which of these channels to notify."
    >
        <Button v-if="canManage" @click="creating = true"><Plus class="size-4" /> New channel</Button>
    </PageHeader>

    <Dialog v-model:open="creating" title="New channel" description="Add a place where alerts are sent." size="lg">
        <ChannelForm :roles="roles" :formats="formats" @saved="creating = false" @cancel="creating = false" />
    </Dialog>
    <Dialog
        :open="!!editing"
        :title="`Edit ${editing?.name ?? 'channel'}`"
        size="lg"
        @update:open="(open) => !open && (editing = null)"
    >
        <ChannelForm
            v-if="editing"
            :channel="editing"
            :roles="roles"
            :formats="formats"
            @saved="editing = null"
            @cancel="editing = null"
        />
    </Dialog>

    <Card
        v-if="page.flash.webhookSecret"
        title="Signing secret"
        description="Verify the X-Ronda-Signature header with this secret. It's shown only once: copy it now."
    >
        <div class="flex items-center gap-2">
            <p class="grow rounded-md bg-muted p-3 font-mono text-sm break-all select-all">
                {{ page.flash.webhookSecret }}
            </p>
            <Button variant="secondary" @click="copySecret"
                ><Copy class="size-4" /> {{ copied ? 'Copied' : 'Copy' }}</Button
            >
        </div>
    </Card>

    <p v-if="unused" class="flex items-center gap-2 text-sm text-data-warn">
        <TriangleAlert class="size-4" />
        {{ unused === 1 ? 'One channel is' : `${unused} channels are` }} not used by any rule, so
        {{ unused === 1 ? 'it receives' : 'they receive' }} nothing. Add {{ unused === 1 ? 'it' : 'them' }} to a rule in
        a project's Alerts.
    </p>

    <EmptyState
        v-if="!channels.length"
        title="No channels yet"
        description="Without a channel no alert is sent. Start with an email to owners and admins, or a Discord or Slack webhook."
    >
        <Button v-if="canManage" @click="creating = true"><Plus class="size-4" /> New channel</Button>
    </EmptyState>

    <div class="grid gap-4 xl:grid-cols-2">
        <section v-for="channel in channels" :key="channel.id" class="flex flex-col rounded-xl border bg-card">
            <header class="flex items-start gap-3 p-4">
                <span class="flex size-10 shrink-0 items-center justify-center rounded-lg bg-muted text-foreground">
                    <component :is="channelIcon(channel.type, channel.format)" class="size-5" />
                </span>
                <div class="min-w-0 grow">
                    <h2 class="truncate font-semibold">{{ channel.name }}</h2>
                    <p class="truncate text-sm text-muted-foreground">{{ destination(channel) }}</p>
                </div>
                <div v-if="canManage" class="flex shrink-0 items-center gap-1">
                    <Button variant="secondary" size="sm" @click="sendTest(channel)"
                        ><Send class="size-3.5" /> Test</Button
                    >
                    <Dropdown align="end">
                        <template #trigger>
                            <Button variant="ghost" size="sm" :aria-label="`More for ${channel.name}`"
                                ><EllipsisVertical class="size-4"
                            /></Button>
                        </template>
                        <DropdownMenuItem @select="editing = channel"><Pencil /> Edit</DropdownMenuItem>
                        <DropdownMenuItem v-if="channel.format === 'generic'" @select="regenerate(channel)"
                            ><KeyRound /> New signing secret</DropdownMenuItem
                        >
                        <DropdownMenuSeparator />
                        <DropdownMenuItem variant="destructive" @select="remove(channel)"
                            ><Trash2 /> Delete</DropdownMenuItem
                        >
                    </Dropdown>
                </div>
            </header>

            <div class="flex flex-wrap items-center gap-x-4 gap-y-1 border-t px-4 py-2.5 text-xs">
                <span class="flex items-center gap-1.5">
                    <span class="size-2 rounded-full" :class="dot[health(channel).tone]" />
                    <span class="font-medium">{{ health(channel).text }}</span>
                    <span v-if="health(channel).at" class="text-muted-foreground"
                        ><RelativeTime :at="health(channel).at!"
                    /></span>
                </span>
                <span class="text-muted-foreground">
                    {{
                        channel.rules.length === 1
                            ? 'Used by 1 rule'
                            : channel.rules.length
                              ? `Used by ${channel.rules.length} rules`
                              : 'Not used by any rule'
                    }}
                </span>
            </div>

            <div v-if="channel.rules.length" class="flex flex-wrap gap-1.5 border-t px-4 py-3">
                <Link
                    v-for="rule in channel.rules"
                    :key="`${rule.project_slug}-${rule.name}`"
                    :href="`/orgs/${org.slug}/projects/${rule.project_slug}/alerts`"
                    class="rounded-md focus-visible:ring-3 focus-visible:ring-ring/40 focus-visible:outline-none"
                >
                    <Badge :tone="rule.enabled ? 'indigo' : 'gray'" class="hover:opacity-80">
                        {{ rule.project }} · {{ rule.name }}<template v-if="!rule.enabled"> (off)</template>
                    </Badge>
                </Link>
            </div>

            <div class="mt-auto border-t px-4 py-3">
                <h3 class="mb-2 text-xs font-medium text-muted-foreground">Recent deliveries</h3>
                <ul v-if="channel.deliveries.length" class="flex flex-col gap-1.5 text-sm">
                    <li v-for="d in channel.deliveries" :key="d.id" class="flex flex-col gap-0.5">
                        <div class="flex items-center gap-2">
                            <span
                                class="size-1.5 shrink-0 rounded-full"
                                :class="dot[d.status === 'sent' ? 'green' : d.status === 'failed' ? 'red' : 'gray']"
                            />
                            <span class="truncate">{{
                                d.test ? 'Test notification' : (d.project ?? 'Deleted project')
                            }}</span>
                            <span v-if="d.attempts > 1" class="text-xs text-muted-foreground"
                                >{{ d.attempts }} attempts</span
                            >
                            <span class="ml-auto shrink-0 text-xs text-muted-foreground"
                                ><RelativeTime :at="d.created_at"
                            /></span>
                        </div>
                        <p v-if="d.last_error" class="pl-3.5 font-mono text-xs break-all text-destructive">
                            {{ d.last_error }}
                        </p>
                    </li>
                </ul>
                <p v-else class="text-sm text-muted-foreground">
                    None yet. <template v-if="canManage">Send a test to check it works.</template>
                </p>
            </div>
        </section>
    </div>
</template>
