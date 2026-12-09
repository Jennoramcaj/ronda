import { usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

import { type PerformanceFilters, withFilters } from '@/types/performance';

/** Links between the performance views of a project, keeping environment and period. */
export function usePerformance(props: { project: { slug: string }; filters: PerformanceFilters }) {
    const page = usePage();
    const base = computed(() => `/orgs/${page.props.organization!.slug}/projects/${props.project.slug}`);
    return {
        base,
        link: (path: string, extra: Record<string, string> = {}) =>
            withFilters(base.value + path, props.filters, extra),
        trace: (id: string, ts: string) =>
            `/orgs/${page.props.organization!.slug}/traces/${id.replaceAll('-', '')}?ts=${Math.floor(new Date(ts).getTime() / 1000)}`,
    };
}
