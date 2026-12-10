/** Resolves a CSS colour, such as var(--data-ok), for ECharts, which draws outside the CSS cascade. */
export function cssColor(value: string): string {
    const match = /^var\((--[\w-]+)\)$/.exec(value);
    if (!match || typeof document === 'undefined') {
        return value;
    }
    return getComputedStyle(document.documentElement).getPropertyValue(match[1]).trim() || value;
}
