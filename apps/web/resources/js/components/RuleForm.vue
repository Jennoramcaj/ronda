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
</script>

<template>
    <form class="flex flex-col gap-4" @submit.prevent="submit">
        <TextField v-model="form.name" label="Name" name="name" :error="errors.name" required />

        <fieldset class="flex flex-col gap-2">
            <legend class="text-sm font-medium">When</legend>
            <label class="flex items-center gap-2 text-sm">
                <input
                    type="checkbox"
                    :checked="form.triggers.includes('new')"
                    @change="form.triggers = toggle(form.triggers, 'new')"
                />
                A new issue appears
            </label>
            <label class="flex items-center gap-2 text-sm">
                <input
                    type="checkbox"
                    :checked="form.triggers.includes('regressed')"
                    @change="form.triggers = toggle(form.triggers, 'regressed')"
                />
                A resolved issue comes back
            </label>
            <p v-if="errors.triggers" class="text-sm text-red-600 dark:text-red-400">{{ errors.triggers }}</p>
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
                    class="rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm dark:border-gray-700 dark:bg-gray-900"
                    @keydown.enter.prevent="addEnvironment"
                />
                <datalist :id="listId">
                    <option v-for="env in environments" :key="env" :value="env === '' ? '(none)' : env" />
                </datalist>
                <Button variant="secondary" @click="addEnvironment">Add</Button>
            </div>
            <p v-if="errors.environments" class="text-sm text-red-600 dark:text-red-400">{{ errors.environments }}</p>
        </fieldset>

        <fieldset class="flex flex-col gap-2">
            <legend class="text-sm font-medium">Send to</legend>
            <label v-for="channel in channels" :key="channel.id" class="flex items-center gap-2 text-sm">
                <input
                    type="checkbox"
                    :checked="form.channel_ids.includes(channel.id)"
                    @change="form.channel_ids = toggle(form.channel_ids, channel.id)"
                />
                {{ channel.name }} <Badge>{{ channel.type }}</Badge>
            </label>
            <p v-if="!channels.length" class="text-sm text-gray-600 dark:text-gray-400">
                The organization has no channels: create one in its Alerts page.
            </p>
            <p v-if="errors.channel_ids" class="text-sm text-red-600 dark:text-red-400">{{ errors.channel_ids }}</p>
        </fieldset>

        <label class="flex items-center gap-2 text-sm">
            <input v-model="form.enabled" type="checkbox" /> Enabled
        </label>
        <div><Button type="submit" :disabled="processing">{{ rule ? 'Save rule' : 'Create rule' }}</Button></div>
    </form>
</template>
