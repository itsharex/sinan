#!/usr/bin/env node
// Native, shell-free entry point shared by Make, PowerShell and CI.
import { spawnSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { buildWindowsInstaller, releaseVersion, windowsNumericVersion } from './release.mjs';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const platform = process.platform;
const suffix = platform === 'win32' ? '.exe' : '';
const env = { ...process.env };
if (platform === 'darwin') {
  for (const key of ['CGO_CFLAGS', 'CGO_LDFLAGS']) {
    env[key] = `${env[key] || ''} -mmacosx-version-min=12.0`.trim();
  }
  env.MACOSX_DEPLOYMENT_TARGET = '12.0';
}
// The pinned Wails version supports GTK3/WebKit 4.1 on Ubuntu 24.04.
const tags = platform === 'linux' ? ['-tags', 'gtk3'] : [];
function run(command, args = [], extraEnv = {}) {
  const result = spawnSync(command, args, { cwd: root, env: { ...env, ...extraEnv }, stdio: 'inherit' });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${command} 执行失败（${result.status ?? result.signal}）`);
}
// npm's JS entry avoids passing user paths through cmd.exe on Windows.
function npm(args) {
  if (platform !== 'win32') return run('npm', args);
  const result = spawnSync('where.exe', ['npm.cmd'], { encoding: 'utf8', env });
  if (result.status !== 0) throw new Error('找不到 npm，请安装 Node.js');
  const paths = result.stdout.trim().split(/\r?\n/);
  const cli = paths.map(path => join(dirname(path), 'node_modules/npm/bin/npm-cli.js')).find(existsSync);
  if (!cli) throw new Error('找不到 npm-cli.js，请检查 Node.js 安装');
  run(process.execPath, [cli, ...args]);
}
const binary = name => join(root, 'bin', name + suffix);
function bindings() {
  mkdirSync(join(root, 'apps/desktop/frontend/dist'), { recursive: true });
  writeFileSync(join(root, 'apps/desktop/frontend/dist/.placeholder'), '');
  run('wails3', ['generate', 'bindings', ...(tags.length ? ['-f', tags.join(' ')] : []), '-ts', '-i', '-noevents', '-d', 'apps/desktop/frontend/bindings', './apps/desktop']);
}
function frontend() {
  bindings();
  npm(['--prefix', 'apps/desktop/frontend', 'run', 'build']);
}
export const appDisplayName = '司南';
export const darwinLocalizations = ['zh-Hans', 'en'];
export function darwinInfoPlistStrings() {
  return `"CFBundleDisplayName" = "${appDisplayName}";\n"CFBundleName" = "${appDisplayName}";\n`;
}
export function writeDarwinLocalizations(resourcesDir) {
  const strings = darwinInfoPlistStrings();
  for (const locale of darwinLocalizations) {
    const dir = join(resourcesDir, `${locale}.lproj`);
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, 'InfoPlist.strings'), strings, 'utf8');
  }
}
export function windowsVersionInfo(version) {
  const numeric = windowsNumericVersion(version);
  const strings = {
    ProductName: appDisplayName,
    ProductVersion: version,
    FileDescription: appDisplayName,
    OriginalFilename: 'sinan.exe',
    CompanyName: appDisplayName,
  };
  return {
    fixed: { file_version: numeric, product_version: numeric },
    info: {
      '0804': strings,
      '0409': strings,
    },
  };
}
function withWindowsDesktopResources(version, action) {
  if (platform !== 'win32') return action();
  const goArch = process.arch === 'x64' ? 'amd64' : process.arch;
  const numeric = windowsNumericVersion(version);
  const sysoPath = join(root, 'apps/desktop', `rsrc_windows_${goArch}.syso`);
  const work = mkdtempSync(join(tmpdir(), 'sinan-winres-'));
  try {
    const manifestTemplate = readFileSync(join(root, 'build/windows/sinan.exe.manifest'), 'utf8');
    const manifestPath = join(work, 'sinan.exe.manifest');
    const infoPath = join(work, 'info.json');
    writeFileSync(manifestPath, manifestTemplate.replace('__SINAN_VERSION__', numeric));
    writeFileSync(infoPath, JSON.stringify(windowsVersionInfo(version)));
    run('wails3', [
      'generate', 'syso',
      '-arch', goArch,
      '-icon', join(root, 'apps/desktop/assets/AppIcon.ico'),
      '-manifest', manifestPath,
      '-info', infoPath,
      '-out', sysoPath,
    ]);
    return action();
  } finally {
    rmSync(sysoPath, { force: true });
    rmSync(work, { recursive: true, force: true });
  }
}
function build() {
  frontend();
  bundlePlugins();
  mkdirSync(join(root, 'bin'), { recursive: true });
  const version = process.env.RELEASE_TAG ? releaseVersion(process.env.RELEASE_TAG) : 'dev';
  for (const [name, source] of [['sinan', 'desktop'], ['sinanctl', 'cli'], ['sinan-ui-host', 'ui-host'], ['sinan-updater', 'updater']]) {
    const ldflags = [`-X=sinan/internal/buildinfo.Version=${version}`];
    if (platform === 'win32' && (name === 'sinan' || name === 'sinan-updater')) ldflags.push('-H=windowsgui');
    const compile = () => run('go', ['build', ...tags, '-ldflags', ldflags.join(' '), '-o', binary(name), `./apps/${source}`]);
    if (name === 'sinan') withWindowsDesktopResources(version, compile);
    else compile();
  }
}
function bundlePlugins() {
  const destination = join(root, 'apps/desktop/bundled');
  for (const name of ['system-app-search', 'system-settings', 'system-plugin-manager']) {
    const source = join(root, 'plugins', name);
    const manifest = JSON.parse(readFileSync(join(source, 'manifest.json'), 'utf8'));
    const target = join(destination, manifest.id);
    rmSync(target, { recursive: true, force: true });
    mkdirSync(target, { recursive: true });
    if (name === 'system-app-search') {
      manifest.runtime.entry = `backend/plugin${suffix}`;
      mkdirSync(join(target, 'backend'), { recursive: true });
      run('go', ['build', '-o', join(target, manifest.runtime.entry), './plugins/system-app-search/cmd']);
    }
    writeFileSync(join(target, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n');
    cpSync(join(source, 'icon.svg'), join(target, 'icon.svg'));
  }
}
function prepare() {
  const dir = join(root, '.sinan-dev/packages/app-search');
  mkdirSync(join(dir, 'backend'), { recursive: true });
  const manifest = JSON.parse(readFileSync(join(root, 'plugins/system-app-search/manifest.json'), 'utf8'));
  manifest.runtime.entry = `backend/plugin${suffix}`;
  writeFileSync(join(dir, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n');
  cpSync(join(root, 'plugins/system-app-search/icon.svg'), join(dir, 'icon.svg'));
  run('go', ['build', '-o', join(dir, 'backend', 'plugin' + suffix), './plugins/system-app-search/cmd']);
  for (const [id, source, native] of [
    ['system.app-search', dir, true],
    ['system.settings', 'plugins/system-settings', false],
    ['system.plugin-manager', 'plugins/system-plugin-manager', false],
  ]) {
    const operation = existsSync(join(root, '.sinan-dev/plugins', id)) ? 'upgrade' : 'install';
    run(binary('sinanctl'), ['-plugins', '.sinan-dev/plugins', ...(native ? ['-trust-native'] : []), operation, source]);
  }
}
function packageDesktop() {
  // Validate before spending time building or touching an existing package.
  const version = process.env.RELEASE_TAG ? releaseVersion(process.env.RELEASE_TAG) : undefined;
  build();
  if (platform === 'darwin') {
    const contents = join(root, 'bin/Sinan.app/Contents');
    rmSync(dirname(contents), { recursive: true, force: true });
    mkdirSync(join(contents, 'MacOS'), { recursive: true });
    mkdirSync(join(contents, 'Resources'), { recursive: true });
    for (const name of ['sinan', 'sinanctl', 'sinan-ui-host', 'sinan-updater']) {
      const destination = join(contents, 'MacOS', name);
      cpSync(binary(name), destination + '.next');
      renameSync(destination + '.next', destination);
    }
    let plist = readFileSync(join(root, 'apps/desktop/Info.plist'), 'utf8');
    if (version) {
      plist = plist.replace(/(<key>CFBundleShortVersionString<\/key><string>)[^<]+/, (_, prefix) => prefix + version.split('-')[0])
        .replace(/(<key>CFBundleVersion<\/key><string>)[^<]+/, (_, prefix) => prefix + version.split('-')[0]);
    }
    writeFileSync(join(contents, 'Info.plist'), plist);
    cpSync(join(root, 'apps/desktop/assets/AppIcon.icns'), join(contents, 'Resources/AppIcon.icns'));
    writeDarwinLocalizations(join(contents, 'Resources'));
  } else {
    // Portable build directory only; OS installers and dependency bundling are pending.
    const destination = join(root, 'bin', `Sinan-${platform}-${process.arch}`);
    rmSync(destination, { recursive: true, force: true });
    mkdirSync(destination, { recursive: true });
    for (const name of ['sinan', 'sinanctl', 'sinan-ui-host', 'sinan-updater']) cpSync(binary(name), join(destination, name + suffix));
  }
  const metadataDir = platform === 'darwin' ? join(root, 'bin/Sinan.app/Contents/Resources') : join(root, 'bin', `Sinan-${platform}-${process.arch}`);
  writeFileSync(join(metadataDir, 'release.json'), JSON.stringify({
    version: version ?? JSON.parse(readFileSync(join(root, 'apps/desktop/frontend/package.json'), 'utf8')).version,
    platform,
    arch: process.arch,
  }, null, 2) + '\n');
}

const tasks = {
  setup() { run('go', ['mod', 'download']); npm(['--prefix', 'apps/desktop/frontend', 'ci']); },
  bindings,
  frontend,
  build,
  prepare,
  package: packageDesktop,
  installer() {
    if (platform !== 'win32') throw new Error('installer 任务仅支持在 Windows 上执行');
    const version = process.env.RELEASE_TAG
      ? releaseVersion(process.env.RELEASE_TAG)
      : JSON.parse(readFileSync(join(root, 'apps/desktop/frontend/package.json'), 'utf8')).version;
    packageDesktop();
    const sourceDir = join(root, 'bin', `Sinan-${platform}-${process.arch}`);
    buildWindowsInstaller(version, process.arch, sourceDir, join(root, 'dist/release'));
  },
  run() { build(); run(binary('sinan')); },
  dev() {
    build();
    prepare();
    // Isolate the dev WebView2 profile from an installed Sinan and stale locks.
    const webviewData = join(root, '.sinan-dev/webview2');
    mkdirSync(webviewData, { recursive: true });
    run(binary('sinan'), ['-plugins', '.sinan-dev/plugins', '-webview-data-dir', webviewData]);
  },
  test() {
    frontend();
    run(process.execPath, ['--test', 'packages/plugin-sdk/theme/runtime.test.mjs']);
    run(process.execPath, ['--test', 'internal/plugin/uihost/gtk_bridge.test.mjs', 'internal/plugin/uihost/webview_bridge.test.mjs']);
    run(process.execPath, ['--experimental-strip-types', '--test', 'apps/desktop/frontend/tests/paste.test.mjs', 'apps/desktop/frontend/tests/searchKeyboard.test.mjs', 'apps/desktop/frontend/tests/searchState.test.mjs']);
    run('go', ['test', ...tags, '-race', '-p', '1', './...'], { SINAN_NATIVE_UI_TEST: '0' });
  },
};
if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    const task = tasks[process.argv[2]];
    if (!Object.hasOwn(tasks, process.argv[2])) throw new Error(`用法：node scripts/desktop.mjs ${Object.keys(tasks).join('|')}`);
    task();
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
