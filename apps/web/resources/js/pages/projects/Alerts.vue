<script setup lang="ts">
import { Head, Link, router, usePage } from '@inertiajs/vue3';
import { ref } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import Dialog from '@/components/Dialog.vue';
import RuleForm, { type Rule } from '@/components/RuleForm.vue';
import { environmentLabel } from '@/types/issues';

const props = defineProps<{
    project: { name: string; slug: string };
    rules: Rule[];
    channels: { id: number; name: string; type: string }[];
    environments: string[];
    canManage: boolean;
}>();

const page = usePage();
const org = page.props.organization!;
const base = `/orgs/${org.slug}/projects/${props.project.slug}`;
const creating = ref(false);
const editing = ref<number | null>(null);

function channelName(id: number) {
    return props.channels.find((c) => c.id === id)?.name ?? 'Deleted channel';
}

function remove(rule: Rule) {
    if (confirm(`Delete the rule "${rule.name}"?`)) {
        router.delete(`${base}/alerts/${rule.id}`, { preserveScroll: true });
    }
}
</script>

<template>
    <Head :title="`Alerts · ${project.name}`" />
    <nav class="text-sm">
        <Link :href="base" class="underline">{{ project.name }}</Link> /
        <Link :href="`${base}/settings`" class="underline">Settings</Link> / Alerts
    </nav>
    <div class="flex items-center justify-between">
        <h1 class="text-xl font-semibold">Alert rules</h1>
        <Dialog v-if="canManage" v-model:open="creating" title="New rule">
            <template #trigger><Button>New rule</Button></template>
            <RuleForm
                :action="`${base}/alerts`"
                :channels="channels"
                :environments="environments"
                @saved="creating = false"
            />
        </Dialog>
    </div>
    <p class="text-sm text-gray-600 dark:text-gray-400">
        Rules send new issues and regressions of this project to the organization's
        <Link :href="`/orgs/${org.slug}/alerts`" class="underline">alert channels</Link>.
    </p>

    <Card v-for="rule in rules" :key="rule.id" :title="rule.name">
        <div class="flex flex-wrap items-start justify-between gap-4 text-sm">
            <dl class="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1">
                <dt class="text-gray-600 dark:text-gray-400">When</dt>
                <dd>{{ rule.triggers.map((t) => (t === 'new' ? 'new issue' : 'regression')).join(', ') }}</dd>
                <dt class="text-gray-600 dark:text-gray-400">Environments</dt>
                <dd>{{ rule.environments.length ? rule.environments.map(environmentLabel).join(', ') : 'All' }}</dd>
                <dt class="text-gray-600 dark:text-gray-400">Send to</dt>
                <dd>{{ rule.channel_ids.map(channelName).join(', ') || 'Nobody' }}</dd>
            </dl>
            <div class="flex items-center gap-2">
                <Badge :tone="rule.enabled ? 'green' : 'gray'">{{ rule.enabled ? 'enabled' : 'disabled' }}</Badge>
                <template v-if="canManage">
                    <Dialog
                        :open="editing === rule.id"
                        title="Edit rule"
                        @update:open="(open) => (editing = open ? rule.id : null)"
                    >
                        <template #trigger><Button variant="secondary">Edit</Button></template>
                        <RuleForm
                            :action="`${base}/alerts/${rule.id}`"
                            :rule="rule"
                            :channels="channels"
                            :environments="environments"
                            @saved="editing = null"
                        />
                    </Dialog>
                    <Button variant="danger" @click="remove(rule)">Delete</Button>
                </template>
            </div>
        </div>
    </Card>
    <Card v-if="!rules.length" title="No rules">
        <p class="text-sm text-gray-600 dark:text-gray-400">This project sends no alerts.</p>
    </Card>
</template>
