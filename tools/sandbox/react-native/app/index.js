import { useRouter } from 'expo-router';
import { useState } from 'react';
import { Button, StyleSheet, Text, View } from 'react-native';

import { Sentry, setScenario, setTracesSampleRate } from '../sentry';

export default function Home() {
    const router = useRouter();
    const [status, setStatus] = useState('Pick a scenario');

    async function run(name, action) {
        setStatus(`${name}: running`);
        await setScenario(name);
        await action();
        await Sentry.flush();
        setStatus(`${name}: sent`);
    }

    return (
        <View style={styles.container}>
            <Text style={styles.status}>{status}</Text>
            <Button
                title="throw"
                onPress={() =>
                    run('throw', () => {
                        throw new Error('Sandbox unhandled error from a button');
                    })
                }
            />
            <Button
                title="captureException"
                onPress={() =>
                    run('capture-exception', () => {
                        Sentry.captureException(new Error('Sandbox captured error'));
                    })
                }
            />
            <Button
                title="navigation"
                onPress={() =>
                    run('navigation', async () => {
                        router.push('/second');
                    })
                }
            />
            <Button
                title="sample rate 0.25 (20 navigations)"
                onPress={() =>
                    run('sample-rate', async () => {
                        setTracesSampleRate(0.25);
                        for (let i = 0; i < 20; i++) {
                            router.push('/second');
                            await new Promise((resolve) => setTimeout(resolve, 1500));
                            router.back();
                            await new Promise((resolve) => setTimeout(resolve, 1500));
                        }
                        setTracesSampleRate(1.0);
                    })
                }
            />
            <Button title="session (then background and reopen the app)" onPress={() => run('session', () => {})} />
        </View>
    );
}

const styles = StyleSheet.create({
    container: { flex: 1, gap: 12, justifyContent: 'center', padding: 24 },
    status: { textAlign: 'center' },
});
