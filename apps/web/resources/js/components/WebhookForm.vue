<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { computed, ref } from 'vue';

import Button from '@/components/Button.vue';
import SelectField from '@/components/SelectField.vue';
import TextField from '@/components/TextField.vue';
import { type ProjectWebhook, webhookEventLabels } from '@/types/issues';

const props = defineProps<{ action: string; webhook?: ProjectWebhook; formats: string[]; eventChoices: string[] }>();
const emit = defineEmits<{ saved: [] }>();

const page = usePage();
const errors = computed(() => page.props.errors ?? {});
const processing = ref(false);
const format = ref<string>(props.webhook?.format ?? 'discord');
const url = ref('');
const chosen = ref<string[]>([...(props.webhook?.events ?? [])]);

function label(event: string): string {
    return webhookEventLabels[event] ?? event;
}

function toggle(event: string) {
    chosen.value = chosen.value.includes(event) ? chosen.value.filter((e) => e !== event) : [...chosen.value, event];
}

function submit() {
    router.visit(props.webhook ? `${props.action}/${props.webhook.id}` : props.action, {
        method: props.webhook ? 'put' : 'post',
        data: { format: format.value, url: url.value, events: chosen.value },
        preserveScroll: true,
        onStart: () => (processing.value = true),
        onFinish: () => (processing.value = false),
        onSuccess: () => emit('saved'),
    });
}

const formatOptions = computed(() =>
    props.formats.map((f) => ({
        value: f,
        label: f === 'generic' ? 'Generic JSON (signed)' : f[0].toUpperCase() + f.slice(1),
    })),
);
</script>

<template>
    <form class="flex flex-col gap-4" @submit.prevent="submit">
        <SelectField v-model="format" label="Format" name="format" :options="formatOptions" :error="errors.format" />
        <TextField
            v-model="url"
            label="URL"
            name="url"
            type="url"
            :placeholder="webhook ? `${webhook.url} (leave empty to keep)` : 'https://discord.com/api/webhooks/…'"
            hint="Public https addresses only."
            :error="errors.url"
            :required="!webhook"
        />
        <fieldset class="flex flex-col gap-2">
            <legend class="text-sm font-medium">Events</legend>
            <label class="flex items-center gap-2 text-sm text-muted-foreground">
                <input type="checkbox" checked disabled class="size-4 rounded border-input accent-[var(--primary)]" />
                New issue (always on)
            </label>
            <label v-for="choice in eventChoices" :key="choice" class="flex items-center gap-2 text-sm">
                <input
                    type="checkbox"
                    :checked="chosen.includes(choice)"
                    class="size-4 rounded border-input accent-[var(--primary)]"
                    @change="toggle(choice)"
                />
                {{ label(choice) }}
            </label>
            <p v-if="errors.events" class="text-sm text-destructive">{{ errors.events }}</p>
        </fieldset>
        <div>
            <Button type="submit" :disabled="processing">{{ webhook ? 'Save' : 'Add webhook' }}</Button>
        </div>
    </form>
</template>
