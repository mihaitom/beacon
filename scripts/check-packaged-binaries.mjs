import fs from 'node:fs';
import path from 'node:path';

// electron-builder's `afterPack` hook: refuses a package whose bundled
// backend or ffmpeg is not for the platform and architecture it is made for.
// Neither can be cross-compiled and extraResources copies whatever lies there,
// so a Windows or Mac build made on Linux used to succeed with Linux binaries
// inside, and the app it made started without a backend.

const FORMATS = { linux: 'ELF', darwin: 'Mach-O', mas: 'Mach-O', win32: 'PE' };

const ELF_MACHINES = { 0x03: 'ia32', 0x28: 'armv7l', 0x3e: 'x64', 0xb7: 'arm64' };
const PE_MACHINES = { 0x014c: 'ia32', 0x01c4: 'armv7l', 0x8664: 'x64', 0xaa64: 'arm64' };
const MACH_CPUS = { 0x01000007: 'x64', 0x0100000c: 'arm64' };

// electron-builder's Arch enum, which hooks get as a number. Not imported:
// vitest cannot load electron-builder.
const ARCHS = ['ia32', 'x64', 'armv7l', 'arm64', 'universal'];

const hex = (value) => `0x${value.toString(16)}`;

/** The format and architectures (several in a universal Mach-O) an executable
 *  is for, from its header; null when it is none of the three formats. */
export function identify(file) {
    // What a truncated file lacks reads as zeros, which fit nothing.
    const data = Buffer.alloc(4096);
    const fd = fs.openSync(file, 'r');
    try {
        fs.readSync(fd, data, 0, data.length, 0);
    } finally {
        fs.closeSync(fd);
    }
    const magic = data.readUInt32BE(0);
    if (magic === 0x7f454c46) {
        const machine = data.readUInt16LE(18);
        return { format: 'ELF', archs: [ELF_MACHINES[machine] ?? hex(machine)] };
    }
    if (magic >>> 16 === 0x4d5a) {
        const pe = data.readUInt32LE(0x3c);
        if (pe > data.length - 6 || data.readUInt32BE(pe) !== 0x50450000) return null;
        const machine = data.readUInt16LE(pe + 4);
        return { format: 'PE', archs: [PE_MACHINES[machine] ?? hex(machine)] };
    }
    if (magic === 0xcffaedfe) {
        const cpu = data.readUInt32LE(4);
        return { format: 'Mach-O', archs: [MACH_CPUS[cpu] ?? hex(cpu)] };
    }
    // A universal binary: a big-endian table with one entry per architecture,
    // longer entries in its 64-bit form.
    if (magic === 0xcafebabe || magic === 0xcafebabf) {
        const entrySize = magic === 0xcafebabe ? 20 : 32;
        const archs = Array.from({ length: data.readUInt32BE(4) }, (_, index) => {
            const cpu = data.readUInt32BE(8 + index * entrySize);
            return MACH_CPUS[cpu] ?? hex(cpu);
        });
        return { format: 'Mach-O', archs };
    }
    return null;
}

/** What is wrong with the binaries in a package's resources folder; empty
 *  when it can ship. `platform` is Electron's name, `arch` electron-builder's. */
export function findProblems(resourcesDir, platform, arch) {
    const format = FORMATS[platform];
    const needed = arch === 'universal' ? ['x64', 'arm64'] : [arch];
    const extension = platform === 'win32' ? '.exe' : '';
    const problems = [];

    for (const name of ['connect-server', 'ffmpeg']) {
        const dir = path.join(resourcesDir, name);
        const present = [name, `${name}.exe`].filter((file) => fs.existsSync(path.join(dir, file)));

        for (const file of present) {
            const found = identify(path.join(dir, file));
            const fits =
                found?.format === format && needed.every((want) => found.archs.includes(want));
            if (!fits) {
                const what = found ? `${found.format} ${found.archs.join('+')}` : 'no executable';
                problems.push(`${name}/${file} is ${what}, needed is ${format} ${needed.join('+')}`);
            }
        }

        // ffmpeg may be left out altogether (see electron-builder.yml), but
        // one the app does not find under its name is no ffmpeg either.
        const optional = name === 'ffmpeg' && present.length === 0;
        if (!optional && !present.includes(name + extension)) {
            problems.push(`${name}/${name}${extension} is missing`);
        }
    }
    return problems;
}

export default function afterPack({ appOutDir, electronPlatformName, arch, packager }) {
    const resourcesDir = packager.getResourcesDir(appOutDir);
    const problems = findProblems(resourcesDir, electronPlatformName, ARCHS[arch]);
    if (problems.length > 0) {
        throw new Error(
            `The package for ${electronPlatformName} ${ARCHS[arch]} cannot ship:\n` +
                problems.map((problem) => `  - ${problem}\n`).join('') +
                'The backend and ffmpeg cannot be cross-compiled: build them on the platform ' +
                'and architecture the package is for (package:connect, package:ffmpeg).',
        );
    }
    const ffmpeg = path.join(resourcesDir, 'ffmpeg');
    if (!['ffmpeg', 'ffmpeg.exe'].some((file) => fs.existsSync(path.join(ffmpeg, file)))) {
        console.warn('No ffmpeg in the package: the app will use one from PATH, if there is any.');
    }
}
