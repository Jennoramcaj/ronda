<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { computed, reactive, ref, useId } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';
import { environmentLabel } from '@/types/issues';

export interface Rule {
    id: number;
    name: string;
    triggers: string[];
    environments: string[];
    enabled: boolean;
    channel_ids: number[];
}

const props = defineProps<{
    action: string;
    rule?: Rule;
    channels: { id: number; name: string; type: string }[];
    environments: string[];
}>();
const emit = defineEmits<{ saved: [] }>();

const page = usePage();
const errors = computed(() => page.props.errors ?? {});
const processing = ref(false);
const listId = useId();

const form = reactive({
    name: props.rule?.name ?? 'New issues and regressions',
    triggers: [...(props.rule?.triggers ?? ['new', 'regressed'])],
    environments: [...(props.rule?.environments ?? [])],
    channel_ids: [...(props.rule?.channel_ids ?? props.channels.slice(0, 1).map((c) => c.id))],
    enabled: props.rule?.enabled ?? true,
});
const environment = ref('');

function toggle<T>(list: T[], value: T): T[] {
    return list.includes(value) ? list.filter((v) => v !== value) : [...list, value];
}

function addEnvironment() {
    const value = environment.value.trim();
    if (value && !form.environments.includes(value)) {
        form.environments = [...form.environments, value];
    }
    environment.value = '';
}

function submit() {
    router.visit(props.action, {
        method: props.rule ? 'put' : 'post',
        data: { ...form, environments: form.environments.map((e) => (e === '' ? '(none)' : e)) },
        preserveScroll: true,
        onStart: () => (processing.value = true),
        onFinish: () => (processing.value = false),
        onSuccess: () => emit('saved'),
    });
}

// The triggers of a rule, as models.Triggers lists them: issues, then scheduled tasks.
const triggerLabels = [
    { value: 'new', label: 'A new issue appears' },
    { value: 'regressed', label: 'A resolved issue comes back' },
    { value: 'monitor_missed', label: 'A scheduled task misses a run' },
    { value: 'monitor_failed', label: 'A scheduled task fails or times out' },
    { value: 'monitor_recovered', label: 'A scheduled task recovers' },
];
</script>

<template>
    <form class="flex flex-col gap-4" @submit.prevent="submit">
        <TextField v-model="form.name" label="Name" name="name" :error="errors.name" required />

        <fieldset class="flex flex-col gap-2">
            <legend class="text-sm font-medium">When</legend>
            <label v-for="t in triggerLabels" :key="t.value" class="flex items-center gap-2 text-sm">
                <input
                    type="checkbox"
                    :checked="form.triggers.includes(t.value)"
                    @change="form.triggers = toggle(form.triggers, t.value)"
                    class="size-4 accent-[var(--primary)]"
                />
                {{ t.label }}
            </label>
            <p v-if="errors.triggers" class="text-sm text-destructive">{{ errors.triggers }}</p>
        </fieldset>

        <fieldset class="flex flex-col gap-2">
            <legend class="text-sm font-medium">In environments (none: all)</legend>
            <div v-if="form.environments.length" class="flex flex-wrap gap-1">
                <button
                    v-for="env in form.environments"
                    :key="env"
                    type="button"
                    :aria-label="`Remove ${environmentLabel(env)}`"
                    @click="form.environments = toggle(form.environments, env)"
                >
                    <Badge tone="indigo">{{ environmentLabel(env) }} ×</Badge>
                </button>
            </div>
            <div class="flex gap-2">
                <input
                    v-model="environment"
                    :list="listId"
                    aria-label="Environment"
                    placeholder="production"
                    class="h-9 rounded-md border border-input bg-card px-3 py-1 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
                    @keydown.enter.prevent="addEnvironment"
                />
                <datalist :id="listId">
                    <option v-for="env in environments" :key="env" :value="env === '' ? '(none)' : env" />
                </datalist>
                <Button variant="secondary" @click="addEnvironment">Add</Button>
            </div>
            <p v-if="errors.environments" class="text-sm text-destructive">{{ errors.environments }}</p>
        </fieldset>

        <fieldset class="flex flex-col gap-2">
            <legend class="text-sm font-medium">Send to</legend>
            <label v-for="channel in channels" :key="channel.id" class="flex items-center gap-2 text-sm">
                <input
                    type="checkbox"
                    :checked="form.channel_ids.includes(channel.id)"
                    @change="form.channel_ids = toggle(form.channel_ids, channel.id)"
                    class="size-4 accent-[var(--primary)]"
                />
                {{ channel.name }} <Badge>{{ channel.type }}</Badge>
            </label>
            <p v-if="!channels.length" class="text-sm text-muted-foreground">
                The organization has no channels: create one in its Alerts page.
            </p>
            <p v-if="errors.channel_ids" class="text-sm text-destructive">{{ errors.channel_ids }}</p>
        </fieldset>

        <label class="flex items-center gap-2 text-sm">
            <input v-model="form.enabled" type="checkbox" class="size-4 accent-[var(--primary)]" /> Enabled
        </label>
        <div><Button type="submit" :disabled="processing">{{ rule ? 'Save rule' : 'Create rule' }}</Button></div>
    </form>
</template>
