<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
</script>

<template>
    <Head title="Invitation not valid" />
    <h1 class="text-lg font-semibold">This invitation isn't valid</h1>
    <p class="mt-2 text-sm text-muted-foreground">
        It may have expired, been revoked or already been used. Ask the person who invited you for a new one.
    </p>
    <Link href="/" class="mt-4 block text-sm text-muted-foreground underline">Go to Ronda</Link>
</template>
