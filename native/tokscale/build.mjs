import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync } from 'node:fs';
import { resolve } from 'node:path';

// Keep the scanner, cache writer and CLI on the same upstream v4.25.0 revision.
const revision = '292f84c4881560a3a77c492b2409b45fa56ac4a1';
const target = resolve(import.meta.dirname, 'target');
const upstream = resolve(target, 'upstream');
const cargoTarget = resolve(target, 'cargo');
const patch = resolve(import.meta.dirname, 'antigravity.patch');
const startupPatch = resolve(import.meta.dirname, 'startup.patch');
const perfPatch = resolve(import.meta.dirname, 'perf.patch');
const moduleFile = resolve(import.meta.dirname, 'windows_hub.rs');

function prepareSource() {
  const key = createHash('sha256').update(revision).update(readFileSync(patch))
    .update(readFileSync(startupPatch)).update(readFileSync(perfPatch)).update(readFileSync(moduleFile)).digest('hex');
  const source = resolve(upstream, key.slice(0, 16));
  if (!existsSync(source)) {
    // Populate a new directory so that a failed checkout or patch is never reused.
    mkdirSync(upstream, { recursive: true });
    const temp = mkdtempSync(resolve(upstream, 'checkout-'));
    const git = (...args) => execFileSync('git', ['-c', 'core.autocrlf=false', ...args], { cwd: temp, stdio: 'inherit' });
    git('init', '--quiet');
    git('fetch', '--quiet', '--depth=1', '--no-tags', 'https://github.com/junhoyeo/tokscale.git', revision);
    git('checkout', '--quiet', '--detach', revision);
    for (const file of [patch, startupPatch, perfPatch]) {
      git('apply', '--whitespace=error', file);
    }
    copyFileSync(moduleFile, resolve(temp, 'crates/tokscale-cli/src/windows_hub.rs'));
    renameSync(temp, source);
  }
  return source;
}

export function buildTokscale(arch, test = false) {
  const triple = (arch === 'amd64' ? 'x86_64' : 'aarch64') + '-pc-windows-msvc';
  const binary = resolve(cargoTarget, triple, 'release/tokscale.exe');
  if (!test && process.env.TOKSCALE_CACHE_HIT === 'true' && existsSync(binary)) {
    console.log('Reusing cached tokscale.exe');
  } else {
    compile(triple, test);
  }
  if (!test) stage(binary);
}

function compile(triple, test) {
  const args = ['--locked', '-p', 'tokscale-cli', '--bin', 'tokscale'];
  execFileSync('cargo', test
    ? ['test', ...args, '--', 'antigravity::', 'commands::usage::tests::']
    : ['build', ...args, '--release', '--target', triple], {
    cwd: prepareSource(),
    // Upstream forces full LTO and one codegen unit. Use Cargo's standard
    // parallel release settings so a clean Windows build fits the CI job.
    env: {
      ...process.env,
      CARGO_TARGET_DIR: cargoTarget,
      CARGO_PROFILE_DEV_DEBUG: '0',
      CARGO_PROFILE_RELEASE_LTO: 'false',
      CARGO_PROFILE_RELEASE_CODEGEN_UNITS: '16',
    },
    stdio: 'inherit',
  });
}

function stage(binary) {
  const dest = resolve('bin/tokscale.exe');
  // A running desktop collector may start the CLI during this build.
  if (existsSync(dest) && readFileSync(binary).equals(readFileSync(dest))) return;
  const staged = dest + '.' + process.pid + '.tmp';
  copyFileSync(binary, staged);
  try {
    renameSync(staged, dest);
  } finally {
    rmSync(staged, { force: true });
  }
}
