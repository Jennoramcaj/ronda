<template>
    <nav>
        <RouterLink id="link-home" to="/">Home</RouterLink> |
        <RouterLink id="link-about" to="/about">About</RouterLink> |
        <RouterLink id="link-broken" to="/broken">Broken</RouterLink>
    </nav>
    <RouterView />
</template>
