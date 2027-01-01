import { readFileSync, statSync } from 'fs';
import { createRequire } from 'module';
import { dirname, join } from 'path';
import type { Plugin } from 'vite';

// Every module the Vuetify auto-import can emit, read from the same map it
// uses, for the dev servers' optimizeDeps.include. Vite's dependency scan
// never sees these imports (they are added while a template is compiled), so
// each component used for the first time on a page used to make the dev
// server re-bundle and reload the whole UI mid-session.
const require = createRequire(import.meta.url);
const importMap: {
    components: Record<string, { from: string }>;
} = require('vuetify/dist/json/importMap.json');

export const vuetifyComponentModules = [
    ...new Set(Object.values(importMap.components).map(({ from }) => `vuetify/${from}`)),
];

const LIB = join(dirname(require.resolve('vuetify/package.json')), 'lib');

/** The stylesheets a Vuetify module brings along, in the order they load. */
function stylesheetsOf(file: string, seen: Set<string>): string[] {
    if (seen.has(file)) return [];
    seen.add(file);
    if (file.endsWith('.css')) return [file];
    const imports = readFileSync(file, 'utf-8').matchAll(
        /^(?:import|export)\s(?:[^"';]*from\s*)?["'](\.[^"']+)["']/gm,
    );
    return [...imports].flatMap(([, path]) => stylesheetsOf(join(dirname(file), path!), seen));
}

/** The app's own files that load together with `file`: what it imports, but
 * not what a page or dialog loads later with `import()`. */
function loadedWith(file: string, root: string, seen = new Set<string>()): Set<string> {
    if (seen.has(file)) return seen;
    seen.add(file);
    if (!/\.(ts|vue)$/.test(file)) return seen;
    const imports = readFileSync(file, 'utf-8').matchAll(
        /^(?:import|export)\s(?!type\b)(?:[^"';]*from\s*)?'((?:@|\.\.?)\/[^'?]+)'/gm,
    );
    for (const [, path] of imports) {
        const target = path!.startsWith('@/')
            ? join(root, path!.slice(2))
            : join(dirname(file), path!);
        const found = [target, `${target}.ts`, join(target, 'index.ts')].find((candidate) =>
            statSync(candidate, { throwIfNoEntry: false })?.isFile(),
        );
        if (found) loadedWith(found, root, seen);
    }
    return seen;
}

/** The stylesheets of the components the app starts with, in the order
 * Vuetify itself loads them. Those only a later page needs stay with that
 * page: the calendar's and number field's rules alone doubled the time the
 * browser spends on styles while scrolling a list. */
export function startingVuetifyStyles(root: string): string[] {
    const tags = new Set<string>();
    for (const file of loadedWith(join(root, 'main.ts'), root)) {
        if (!file.endsWith('.vue')) continue;
        for (const [, tag] of readFileSync(file, 'utf-8').matchAll(/<(v-[\w-]+)/g)) {
            tags.add(tag!.replaceAll('-', ''));
        }
    }
    const seen = new Set<string>();
    const used = new Set(
        Object.entries(importMap.components)
            .filter(([name]) => tags.has(name.toLowerCase()))
            .flatMap(([, { from }]) => stylesheetsOf(join(LIB, from, 'index.js'), seen)),
    );
    return stylesheetsOf(join(LIB, 'components/index.js'), new Set()).filter((file) =>
        used.has(file),
    );
}

const STYLES = 'virtual:vuetify-styles';

/** `import 'virtual:vuetify-styles'`: some of Vuetify's rules are equally
 * strong and the later one wins. With each component bringing its stylesheet
 * along, the order would depend on which one the app happens to use first -
 * chips in a select grew by 2px that way. */
export function vuetifyStyles(root: string): Plugin {
    return {
        name: 'beacon:vuetify-styles',
        resolveId: (id) => (id === STYLES ? `\0${STYLES}` : null),
        load: (id) =>
            id === `\0${STYLES}`
                ? startingVuetifyStyles(root)
                      .map((file) => `import ${JSON.stringify(file)};`)
                      .join('\n')
                : null,
    };
}
