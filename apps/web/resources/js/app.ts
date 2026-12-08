import '../css/app.css';
import { createInertiaApp } from '@inertiajs/vue3';

import AppLayout from './layouts/AppLayout.vue';
import GuestLayout from './layouts/GuestLayout.vue';

void createInertiaApp({
    serverHead: true,
    progress: {
        color: '#4f46e5',
    },
    layout: (name) => {
        if (name === 'Error') return undefined;
        return name.startsWith('auth/') || name.startsWith('invitations/') ? GuestLayout : AppLayout;
    },
});
