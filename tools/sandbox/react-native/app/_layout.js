import { Stack } from 'expo-router';

import { Sentry } from '../sentry';

function Layout() {
    return <Stack />;
}

export default Sentry.wrap(Layout);
