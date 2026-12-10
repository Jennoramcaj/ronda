import { ref } from 'vue';

export type ThemeChoice = 'light' | 'dark' | 'system';

const key = 'ronda.theme';
const media = typeof window === 'undefined' ? undefined : window.matchMedia('(prefers-color-scheme: dark)');

/** The user's choice, saved in the browser; "system" follows the operating system. */
export const themeChoice = ref<ThemeChoice>(readChoice());
/** Whether the page is dark now: charts read it to redraw with the theme's colours. */
export const isDark = ref(typeof document !== 'undefined' && document.documentElement.classList.contains('dark'));

function readChoice(): ThemeChoice {
    const saved = typeof localStorage === 'undefined' ? null : localStorage.getItem(key);
    return saved === 'light' || saved === 'dark' ? saved : 'system';
}

function apply() {
    const dark = themeChoice.value === 'dark' || (themeChoice.value === 'system' && !!media?.matches);
    document.documentElement.classList.toggle('dark', dark);
    isDark.value = dark;
}

media?.addEventListener('change', () => themeChoice.value === 'system' && apply());

export function setTheme(choice: ThemeChoice) {
    themeChoice.value = choice;
    if (choice === 'system') {
        localStorage.removeItem(key);
    } else {
        localStorage.setItem(key, choice);
    }
    apply();
}
