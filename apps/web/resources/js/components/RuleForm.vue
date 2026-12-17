<script setup lang="ts">
import { Link, router, usePage } from '@inertiajs/vue3';
import { Plus, X } from '@lucide/vue';
import { computed, reactive, ref } from 'vue';

import Button from '@/components/Button.vue';
import ChoiceCard from '@/components/ChoiceCard.vue';
import Segmented from '@/components/Segmented.vue';
import TextField from '@/components/TextField.vue';
import { Switch } from '@/components/ui/switch';
import { channelIcon, formats, rolesText, triggers } from '@/lib/alerts';
import { environmentLabel } from '@/types/issues';

export interface Rule {
    id: number;
    name: string;
    triggers: string[];
    environments: string[];
    enabled: boolean;
    channel_ids: number[];
}

export interface ChannelOption {
    id: number;
    name: string;
    type: string;
    format: string;
    roles: string[] | null;
}

const props = defineProps<{
    action: string;
    rule?: Rule;
    channels: ChannelOption[];
    environments?: string[];
}>();
const emit = defineEmits<{ saved: []; cancel: [] }>();

const page = usePage();
const org = page.props.organization!;
const errors = computed(() => page.props.errors ?? {});
const processing = ref(false);

const form = reactive({
    name: props.rule?.name ?? 'New issues and regressions',
    triggers: [...(props.rule?.triggers ?? ['new', 'regressed'])],
    environments: [...(props.rule?.environments ?? [])],
    channel_ids: [...(props.rule?.channel_ids ?? props.channels.slice(0, 1).map((c) => c.id))],
    enabled: props.rule?.enabled ?? true,
});
const scope = ref<'all' | 'some'>(form.environments.length ? 'some' : 'all');
const custom = ref('');

// The environments seen in the project, and the rule's own even when none came yet.
const known = computed(() => [...new Set([...(props.environments ?? []), ...form.environments])].sort());

function toggle<T>(list: T[], value: T): T[] {
    return list.includes(value) ? list.filter((v) => v !== value) : [...list, value];
}

function addCustom() {
    const value = custom.value.trim();
    if (value && !form.environments.includes(value)) {
        form.environments = [...form.environments, value];
    }
    custom.value = '';
}

function channelDetail(c: ChannelOption) {
    return c.type === 'email'
        ? `Email to ${rolesText(c.roles ?? []).toLowerCase()}`
        : `${formats[c.format]?.label ?? 'Webhook'} webhook`;
}

function list(items: string[], last = 'or') {
    return items.length > 1 ? `${items.slice(0, -1).join(', ')} ${last} ${items.at(-1)}` : (items[0] ?? '');
}

// The rule in one sentence, as it will behave.
const summary = computed(() => {
    const who = list(
        props.channels.filter((c) => form.channel_ids.includes(c.id)).map((c) => c.name),
        'and',
    );
    const when = list(triggers.filter((t) => form.triggers.includes(t.value)).map((t) => t.label.toLowerCase()));
    if (!who || !when) return '';
    const where =
        scope.value === 'all' || !form.environments.length
            ? 'in any environment'
            : `in ${list(form.environments.map(environmentLabel))}`;
    return `Notify ${who} when ${when}, ${where}.`;
});

function submit() {
    const environments = scope.value === 'all' ? [] : form.environments;
    router.visit(props.action, {
        method: props.rule ? 'put' : 'post',
        data: { ...form, environments: environments.map((e) => (e === '' ? '(none)' : e)) },
        preserveScroll: true,
        onStart: () => (processing.value = true),
        onFinish: () => (processing.value = false),
        onSuccess: () => emit('saved'),
    });
}
</script>

<template>
    <form class="flex flex-col gap-6" @submit.prevent="submit">
        <section class="flex flex-col gap-3">
            <div>
                <h3 class="text-sm font-medium">When</h3>
                <p class="text-xs text-muted-foreground">Pick one or more events.</p>
            </div>
            <div v-for="group in ['issues', 'monitors'] as const" :key="group" class="flex flex-col gap-2">
                <p class="text-xs font-medium tracking-wide text-muted-foreground uppercase">
                    {{ group === 'issues' ? 'Issues' : 'Scheduled tasks' }}
                </p>
                <div class="grid gap-2 sm:grid-cols-2">
                    <ChoiceCard
                        v-for="t in triggers.filter((t) => t.group === group)"
                        :key="t.value"
                        :checked="form.triggers.includes(t.value)"
                        :icon="t.icon"
                        :title="t.short"
                        :description="t.label"
                        @change="form.triggers = toggle(form.triggers, t.value)"
                    />
                </div>
            </div>
            <p v-if="errors.triggers" class="text-sm text-destructive">{{ errors.triggers }}</p>
        </section>

        <section class="flex flex-col gap-3">
            <div class="flex flex-wrap items-center justify-between gap-2">
                <h3 class="text-sm font-medium">Environments</h3>
                <Segmented
                    v-model="scope"
                    label="Environments"
                    :options="[
                        { value: 'all', label: 'All' },
                        { value: 'some', label: 'Only some' },
                    ]"
                />
            </div>
            <template v-if="scope === 'some'">
                <div class="flex flex-wrap gap-1.5">
                    <button
                        v-for="env in known"
                        :key="env"
                        type="button"
                        :aria-pressed="form.environments.includes(env)"
                        class="rounded-full border px-3 py-1 text-xs transition-colors hover:bg-muted aria-pressed:border-primary aria-pressed:bg-primary/10 aria-pressed:text-primary"
                        @click="form.environments = toggle(form.environments, env)"
                    >
                        {{ environmentLabel(env) }}
                    </button>
                    <span v-if="!known.length" class="text-xs text-muted-foreground"
                        >No environment has sent data yet: add one by name.</span
                    >
                </div>
                <div class="flex max-w-sm gap-2">
                    <input
                        v-model="custom"
                        aria-label="Another environment"
                        placeholder="Another environment, e.g. staging"
                        class="h-8 min-w-0 grow rounded-md border border-input bg-card px-3 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
                        @keydown.enter.prevent="addCustom"
                    />
                    <Button variant="secondary" size="sm" @click="addCustom"><Plus class="size-3.5" /> Add</Button>
                </div>
            </template>
            <p v-else class="text-xs text-muted-foreground">
                Every environment, including ones that start sending data later.
            </p>
            <p v-if="errors.environments" class="text-sm text-destructive">{{ errors.environments }}</p>
        </section>

        <section class="flex flex-col gap-3">
            <div>
                <h3 class="text-sm font-medium">Notify</h3>
                <p class="text-xs text-muted-foreground">
                    The organization's
                    <Link :href="`/orgs/${org.slug}/alerts`" class="underline">alert channels</Link>.
                </p>
            </div>
            <div v-if="channels.length" class="grid gap-2 sm:grid-cols-2">
                <ChoiceCard
                    v-for="c in channels"
                    :key="c.id"
                    :checked="form.channel_ids.includes(c.id)"
                    :icon="channelIcon(c.type, c.format)"
                    :title="c.name"
                    :description="channelDetail(c)"
                    @change="form.channel_ids = toggle(form.channel_ids, c.id)"
                />
            </div>
            <p v-else class="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">
                The organization has no channels yet.
                <Link :href="`/orgs/${org.slug}/alerts`" class="text-foreground underline">Create one</Link>, then come
                back.
            </p>
            <p v-if="errors.channel_ids" class="text-sm text-destructive">{{ errors.channel_ids }}</p>
        </section>

        <section class="grid items-end gap-4 sm:grid-cols-[1fr_auto]">
            <TextField v-model="form.name" label="Rule name" name="name" :error="errors.name" required />
            <label class="flex h-9 items-center gap-2 text-sm">
                <Switch v-model="form.enabled" /> {{ form.enabled ? 'Enabled' : 'Disabled' }}
            </label>
        </section>

        <p v-if="summary" class="rounded-lg bg-muted/60 px-4 py-3 text-sm">
            {{ summary }}<template v-if="!form.enabled"> Off for now.</template>
        </p>

        <div class="flex justify-end gap-2 border-t pt-4">
            <Button variant="ghost" @click="emit('cancel')"><X class="size-4" /> Cancel</Button>
            <Button type="submit" :disabled="processing">{{ rule ? 'Save rule' : 'Create rule' }}</Button>
        </div>
    </form>
</template>
