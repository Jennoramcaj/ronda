import type { ClassValue } from 'clsx';
import { clsx } from 'clsx';
import { twMerge } from 'tailwind-merge';

/** Joins class names, the later Tailwind utilities winning over the earlier ones (shadcn-vue). */
export function cn(...inputs: ClassValue[]) {
    return twMerge(clsx(inputs));
}
