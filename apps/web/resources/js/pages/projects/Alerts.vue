<script setup lang="ts">
import { Head, Link, router, usePage } from '@inertiajs/vue3';
import { BellOff, EllipsisVertical, Globe, Pencil, Plus, Trash2 } from '@lucide/vue';
import { ref } from 'vue';

import Button from '@/components/Button.vue';
import Dialog from '@/components/Dialog.vue';
import Dropdown from '@/components/Dropdown.vue';
import EmptyState from '@/components/EmptyState.vue';
import PageHeader from '@/components/PageHeader.vue';
import RuleForm, { type ChannelOption, type Rule } from '@/components/RuleForm.vue';
import { DropdownMenuItem } from '@/components/ui/dropdown-menu';
import { Switch } from '@/components/ui/switch';
import { channelIcon, triggers } from '@/lib/alerts';
import { environmentLabel } from '@/types/issues';

const props = defineProps<{
    project: { name: string; slug: string };
    rules: Rule[];
    channels: ChannelOption[];
    environments?: string[];
    canManage: boolean;
}>();

const page = usePage();
const org = page.props.organization!;
const base = `/orgs/${org.slug}/projects/${props.project.slug}`;
const creating = ref(false);
const editing = ref<Rule | null>(null);

// The environments seen in the project are a deferred prop: loaded when a form opens.
function open(rule: Rule | null) {
    if (rule) editing.value = rule;
    else creating.value = true;
    if (!props.environments) router.reload({ only: ['environments'] });
}

function channel(id: number) {
    return props.channels.find((c) => c.id === id);
}

function setEnabled(rule: Rule, enabled: boolean) {
    router.put(
        `${base}/alerts/${rule.id}`,
        { ...rule, enabled, environments: rule.environments.map((e) => (e === '' ? '(none)' : e)) },
        { preserveScroll: true },
    );
}

function remove(rule: Rule) {
    if (confirm(`Delete the rule "${rule.name}"?`)) {
        router.delete(`${base}/alerts/${rule.id}`, { preserveScroll: true });
    }
}
</script>

<template>
    <Head :title="`Alerts · ${project.name}`" />
    <PageHeader
        title="Alerts"
        description="Rules decide which events of this project are sent, and to which of the organization's channels."
    >
        <Button v-if="canManage" @click="open(null)"><Plus class="size-4" /> New rule</Button>
    </PageHeader>

    <Dialog v-model:open="creating" title="New rule" size="lg">
        <RuleForm
            :action="`${base}/alerts`"
            :channels="channels"
            :environments="environments"
            @saved="creating = false"
            @cancel="creating = false"
        />
    </Dialog>
    <Dialog :open="!!editing" title="Edit rule" size="lg" @update:open="(o) => !o && (editing = null)">
        <RuleForm
            v-if="editing"
            :action="`${base}/alerts/${editing.id}`"
            :rule="editing"
            :channels="channels"
            :environments="environments"
            @saved="editing = null"
            @cancel="editing = null"
        />
    </Dialog>

    <EmptyState
        v-if="!rules.length"
        title="This project sends no alerts"
        description="Add a rule to hear about new issues, regressions and scheduled tasks that miss or fail a run."
    >
        <Button v-if="canManage" @click="open(null)"><Plus class="size-4" /> New rule</Button>
    </EmptyState>

    <div class="flex flex-col gap-3">
        <section
            v-for="rule in rules"
            :key="rule.id"
            class="rounded-xl border bg-card transition-opacity"
            :class="{ 'opacity-60': !rule.enabled }"
        >
            <header class="flex items-center gap-3 px-4 pt-4">
                <Switch
                    v-if="canManage"
                    :model-value="rule.enabled"
                    :aria-label="rule.enabled ? `Turn off ${rule.name}` : `Turn on ${rule.name}`"
                    @update:model-value="(v: boolean) => setEnabled(rule, v)"
                />
                <BellOff v-else-if="!rule.enabled" class="size-4 text-muted-foreground" />
                <h2 class="min-w-0 grow truncate font-semibold">{{ rule.name }}</h2>
                <span v-if="!rule.enabled" class="text-xs text-muted-foreground">Off</span>
                <template v-if="canManage">
                    <Button variant="secondary" size="sm" @click="open(rule)"><Pencil class="size-3.5" /> Edit</Button>
                    <Dropdown align="end">
                        <template #trigger>
                            <Button variant="ghost" size="sm" :aria-label="`More for ${rule.name}`"
                                ><EllipsisVertical class="size-4"
                            /></Button>
                        </template>
                        <DropdownMenuItem variant="destructive" @select="remove(rule)"
                            ><Trash2 /> Delete</DropdownMenuItem
                        >
                    </Dropdown>
                </template>
            </header>

            <dl class="grid gap-x-6 gap-y-3 p-4 text-sm md:grid-cols-[max-content_1fr]">
                <dt class="text-xs font-medium tracking-wide text-muted-foreground uppercase md:pt-1">When</dt>
                <dd class="flex flex-wrap gap-1.5">
                    <span
                        v-for="t in triggers.filter((t) => rule.triggers.includes(t.value))"
                        :key="t.value"
                        class="inline-flex items-center gap-1.5 rounded-md border bg-muted/40 px-2 py-1 text-xs"
                    >
                        <component :is="t.icon" class="size-3.5 text-muted-foreground" /> {{ t.short }}
                    </span>
                </dd>

                <dt class="text-xs font-medium tracking-wide text-muted-foreground uppercase md:pt-1">Where</dt>
                <dd class="flex flex-wrap gap-1.5">
                    <span
                        v-if="!rule.environments.length"
                        class="inline-flex items-center gap-1.5 rounded-md border bg-muted/40 px-2 py-1 text-xs"
                    >
                        <Globe class="size-3.5 text-muted-foreground" /> All environments
                    </span>
                    <span
                        v-for="env in rule.environments"
                        :key="env"
                        class="inline-flex items-center rounded-md border bg-muted/40 px-2 py-1 text-xs"
                        >{{ environmentLabel(env) }}</span
                    >
                </dd>

                <dt class="text-xs font-medium tracking-wide text-muted-foreground uppercase md:pt-1">Notify</dt>
                <dd class="flex flex-wrap gap-1.5">
                    <span
                        v-for="id in rule.channel_ids"
                        :key="id"
                        class="inline-flex items-center gap-1.5 rounded-md border bg-muted/40 px-2 py-1 text-xs"
                    >
                        <component
                            :is="channelIcon(channel(id)?.type ?? 'webhook', channel(id)?.format)"
                            class="size-3.5 text-muted-foreground"
                        />
                        {{ channel(id)?.name ?? 'Deleted channel' }}
                    </span>
                    <span v-if="!rule.channel_ids.length" class="text-xs text-data-warn">Nobody</span>
                </dd>
            </dl>
        </section>
    </div>

    <p v-if="rules.length" class="text-sm text-muted-foreground">
        Channels are shared by every project:
        <Link :href="`/orgs/${org.slug}/alerts`" class="underline">manage them in the organization</Link>.
    </p>
</template>
