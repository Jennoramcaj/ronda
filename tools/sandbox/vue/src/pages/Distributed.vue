<script setup>
import { onMounted, ref } from 'vue';

const result = ref(null);

// A request to the Laravel sandbox: tracePropagationTargets sends it sentry-trace and baggage,
// so its transaction joins this page's trace (capture-vue.mjs, "distributed").
onMounted(async () => {
    result.value = await (await fetch('http://127.0.0.1:8001/scenarios/distributed')).json();
});
</script>

<template>
    <h1>Distributed</h1>
    <p id="distributed">{{ result ? result.authors : '' }}</p>
</template>
