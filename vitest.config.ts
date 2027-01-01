import { resolve } from 'path';
import { defineConfig } from 'vitest/config';
import vue from '@vitejs/plugin-vue';
import { milkdropPresets } from './vite.milkdrop-presets.ts';

const NO_STYLES = '\0no-styles.js';

const withoutStyles = {
    name: 'without-styles',
    resolveId: {
        order: 'pre' as const,
        handler: (id: string) => (id.endsWith('.css') ? NO_STYLES : undefined),
    },
    load: (id: string) => (id === NO_STYLES ? 'export default ""' : undefined),
};

// Renderer-only for now (src/main and src/preload are thin Electron glue,
// not worth a second test environment) — mirrors the `@` alias and Vue
// plugin from electron.vite.config.ts's `renderer` block so components and
// stores resolve the same way under test as they do under electron-vite.
export default defineConfig({
    resolve: {
        alias: {
            '@': resolve('src/renderer/src'),
        },
    },
    plugins: [vue(), milkdropPresets()],
    // Not the one of vitest.browser.config.ts: each would throw the other's
    // bundled dependencies away, and the browser tests then fail to load files
    // while theirs are made anew.
    cacheDir: 'node_modules/.vite-unit',
    test: {
        environment: 'jsdom',
        // Every file still gets a window and modules of its own, but the
        // process stays, so jsdom is loaded once in each instead of once per
        // file. What a file leaves behind in memory is only gone with its
        // process: past the limit a new one takes over. Without one 16 of
        // them grew to 19 GB, with it to 10.
        pool: 'vmForks',
        vmMemoryLimit: '600MB',
        // A file's first mount of a whole page takes 1.4 s alone and has gone
        // past the default 5 s in the pre-push hook, with pytest and go beside
        // it. This is only to stop a test that hangs.
        testTimeout: 20_000,
        include: ['src/renderer/src/**/__tests__/**/*.test.ts', 'scripts/__tests__/*.test.ts'],
        // *.browser.test.ts (see vitest.browser.config.ts) needs a real
        // browser — CSS layout jsdom doesn't compute (container queries,
        // clamp(), the flip-card's 3D transform), or an IndexedDB it
        // doesn't have at all. Excluded here so this project doesn't also
        // try to run them (they'd "pass" against jsdom's fake layout, or
        // fail outright on the missing API, without checking anything
        // real).
        exclude: ['**/node_modules/**', '**/*.browser.test.ts'],
        setupFiles: ['src/renderer/src/__tests__/setup.ts'],
        // From Node 25 on, Node has a localStorage of its own, and without a
        // storage file it reads as undefined. It then stands in for jsdom's,
        // and every test touching localStorage fails.
        execArgv: ['--no-experimental-webstorage'],
        coverage: {
            provider: 'v8',
            // Reported over every renderer source file, not just the ones a
            // test happened to import — a file nothing covers has to show up
            // as 0%, otherwise the total only describes the code that is
            // already tested and rises as coverage gets *narrower*.
            include: ['src/renderer/src/**/*.{ts,vue}'],
            exclude: [
                // Translation tables: thousands of lines of string literals
                // that no test asserts on directly and that would swamp
                // every other number in the report.
                'src/renderer/src/i18n/locales/**',
                // Type-only modules compile away to nothing executable, so
                // v8 reports them as 0% forever regardless of use.
                'src/renderer/src/**/types.ts',
                // App bootstrap — runs only against a real DOM at startup.
                'src/renderer/src/main.ts',
            ],
            // lcov as well as the human-readable pair: the CI job uploads
            // it to Codecov (see .github/workflows/test-frontend.yml), which
            // has no way to read a text summary or an HTML directory.
            reporter: ['text-summary', 'html', 'lcov'],
            reportsDirectory: 'coverage/renderer',
        },
        server: {
            // Vitest externalizes node_modules deps by default (Node requires
            // them directly, bypassing Vite's transform pipeline) — Vuetify's
            // components each carry a side-effect .css import that only Vite
            // knows how to handle, so a plain Node require of one blows up
            // with "Unknown file extension .css" the moment a component test
            // mounts real Vuetify components (v-btn, v-slider, ...) instead
            // of stubbing them.
            // @pinia/testing has to find the pinia the stores use, not one that
            // Node loads for it.
            deps: { inline: [/vuetify/, /@pinia\/testing/] },
        },
        // Nearly half the files import all of Vuetify, hundreds of modules each
        // time. Bundled once (into the cacheDir above) that is three. Their
        // stylesheets are left out, as vitest empties them anyway.
        deps: {
            optimizer: {
                client: {
                    enabled: true,
                    include: ['vuetify', 'vuetify/components', 'vuetify/directives'],
                    rolldownOptions: { plugins: [withoutStyles] },
                },
            },
        },
    },
});
