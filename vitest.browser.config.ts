import { availableParallelism } from 'os';
import { resolve } from 'path';
import { defineConfig } from 'vitest/config';
import vue from '@vitejs/plugin-vue';
import { milkdropPresets } from './vite.milkdrop-presets.ts';
import { playwright } from '@vitest/browser-playwright';

// Separate config from vitest.config.ts's jsdom project, for the tests that
// need a real browser (*.browser.test.ts) — real Chromium instead of jsdom.
// Two kinds qualify: layout regression tests, where container
// queries/clamp()/the flip-card's 3D transform actually compute the way a
// real window would, and the persistent artwork store, which jsdom has no
// IndexedDB for at all (a stand-in would only test the stand-in). These are
// slower (a real browser launches per run) and few in number, so they're
// kept out of the default `pnpm test:unit` loop — see package.json's
// `test:layout`.
const ALL = 'src/renderer/src/**/__tests__/**/*.browser.test.ts';
// Every test that draws with WebGL.
const WEBGL = [
    'captions',
    'fractalZoomSeams',
    'lyricLayer',
    'lyricPicture',
    'parking',
    'shaderCompile',
    'textures',
].map((name) => `src/renderer/src/services/milkdrop/__tests__/${name}.browser.test.ts`);

const browser = () => ({
    enabled: true,
    provider: playwright(),
    headless: true,
    instances: [{ browser: 'chromium' as const }],
});

export default defineConfig({
    resolve: {
        alias: {
            '@': resolve('src/renderer/src'),
        },
    },
    plugins: [vue(), milkdropPresets()],
    test: {
        // All pages of a browser share one graphics process, and WebGL is
        // drawn there on the CPU: beside those tests, any other page went up
        // to five seconds without a frame, and with it every animation. So
        // they run once the others are done, one after the other.
        projects: [
            {
                extends: true,
                test: {
                    name: 'pages',
                    include: [ALL],
                    exclude: WEBGL,
                    browser: browser(),
                    // A browser on every core of a 16-core machine slowed
                    // them all down.
                    maxWorkers: Math.min(6, Math.max(1, availableParallelism() - 1)),
                    sequence: { groupOrder: 0 },
                },
            },
            {
                extends: true,
                test: {
                    name: 'webgl',
                    include: WEBGL,
                    browser: browser(),
                    maxWorkers: 1,
                    sequence: { groupOrder: 1 },
                },
            },
        ],
    },
});
