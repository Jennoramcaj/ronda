<script setup lang="ts">
import { Form, Head } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import TextField from '@/components/TextField.vue';
</script>

<template>
    <Head title="New organization" />
    <Card
        title="Create an organization"
        description="Organizations group projects and the people who work on them. You'll be its owner."
    >
        <Form
            action="/organizations"
            method="post"
            class="flex max-w-md flex-col gap-4"
            v-slot="{ errors, processing }"
        >
            <TextField label="Name" name="name" :error="errors.name" required autofocus />
            <div><Button type="submit" :disabled="processing">Create organization</Button></div>
        </Form>
    </Card>
</template>
