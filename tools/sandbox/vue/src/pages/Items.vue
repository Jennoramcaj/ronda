<script setup>
import { onMounted, ref } from 'vue';

const items = ref([]);

// Requests with ids and query strings in the URL, for the http.client spans of the fetch scenarios.
onMounted(async () => {
    for (const path of ['/api/items/42.json?expand=author', '/api/items/9f1c2e8a-4b5d-4e6f-8a7b-0c1d2e3f4a5b.json?ref=mail']) {
        items.value.push(await (await fetch(path)).json());
    }
});
</script>

<template>
    <h1>Items</h1>
    <ul id="items">
        <li v-for="item in items" :key="item.id">{{ item.title }}</li>
    </ul>
</template>
