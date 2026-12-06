<script setup>
function explode() {
    throw new Error('Sandbox error in click handler');
}
</script>

<template>
    <h1>Home</h1>
    <button id="throw-handler" @click="explode">Throw in handler</button>
</template>
