import * as Sentry from '@sentry/react-native';
import { Platform } from 'react-native';

// The Android emulator reaches the host through 10.0.2.2; iOS simulators share its loopback.
// A physical device needs EXPO_PUBLIC_RONDA_HOST set to the host's LAN IP.
const host = process.env.EXPO_PUBLIC_RONDA_HOST ?? (Platform.OS === 'android' ? '10.0.2.2' : '127.0.0.1');
const recorder = `http://${host}:8099`;

let tracesSampleRate = 1.0;

Sentry.init({
    dsn: `http://public@${host}:8099/1`,
    environment: 'sandbox',
    sendDefaultPii: false,
    integrations: [Sentry.expoRouterIntegration()],
    // A sampler instead of a fixed rate so the sample-rate scenario can lower it at runtime.
    tracesSampler: () => tracesSampleRate,
});

export function setTracesSampleRate(rate) {
    tracesSampleRate = rate;
}

export async function setScenario(name) {
    await fetch(`${recorder}/_ronda/scenario`, {
        method: 'POST',
        body: JSON.stringify({ name }),
    });
}

export { Sentry };
