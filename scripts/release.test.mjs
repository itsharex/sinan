import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { assetName, expectedAssets, installerAssetName, releaseVersion, verifyAssets, windowsNumericVersion } from './release.mjs';
import { appDisplayName, darwinInfoPlistStrings, darwinLocalizations, windowsVersionInfo, writeDarwinLocalizations } from './desktop.mjs';

test('发行标签拒绝路径、shell 字符、无效版本和前导零', () => {
  for (const tag of [undefined, 'main', 'v1', 'v01.0.0', 'v1.0.0/../x', 'v1.0.0;id', 'v1.0.0-rc.01']) assert.throws(() => releaseVersion(tag));
  assert.equal(releaseVersion('v1.2.3'), '1.2.3');
  assert.equal(releaseVersion('v1.2.3-rc.1'), '1.2.3-rc.1');
  assert.equal(windowsNumericVersion('1.2.3'), '1.2.3.0');
  assert.equal(windowsNumericVersion('1.2.3-rc.1'), '1.2.3.0');
  assert.equal(windowsNumericVersion('dev'), '0.0.0.0');
});
test('八目标发行资产核验拒绝漏包、错包和额外文件', () => {
  const directory = mkdtempSync(join(tmpdir(), 'sinan-release-'));
  try {
    const names = expectedAssets('1.2.3');
    assert.equal(names.length, 8);
    assert.equal(installerAssetName('1.2.3', 'x64'), 'Sinan-1.2.3-windows-amd64-setup.exe');
    assert.equal(installerAssetName('1.2.3', 'arm64'), 'Sinan-1.2.3-windows-arm64-setup.exe');
    for (const name of names) {
      const data = Buffer.from(name);
      writeFileSync(join(directory, name), data);
      writeFileSync(join(directory, `${name}.sha256`), `${createHash('sha256').update(data).digest('hex')}  ${name}\n`);
    }
    assert.equal(verifyAssets(directory, '1.2.3').trim().split('\n').length, 8);
    const installer = installerAssetName('1.2.3', 'arm64');
    writeFileSync(join(directory, installer), 'corrupt');
    assert.throws(() => verifyAssets(directory, '1.2.3'), /校验失败/);
    rmSync(join(directory, installer));
    assert.throws(() => verifyAssets(directory, '1.2.3'), /不完整/);
    assert.throws(() => assetName('1.2.3', 'linux', 'ia32'));
    assert.throws(() => installerAssetName('1.2.3', 'ia32'));
  } finally { rmSync(directory, { recursive: true, force: true }); }
});
test('Windows 用户级安装脚本符合分层目录、UTF-8 BOM 与架构约束', () => {
  const raw = readFileSync(new URL('../build/windows/installer.iss', import.meta.url));
  assert.deepEqual([...raw.subarray(0, 3)], [0xef, 0xbb, 0xbf], 'installer.iss 必须包含 UTF-8 BOM 以确保 Inno Setup 正确解析中文');
  const script = raw.subarray(3).toString('utf8');
  assert.match(script, /#define MyAppName "司南"/);
  assert.match(script, /AppPublisher=司南/);
  assert.match(script, /PrivilegesRequired=lowest/);
  assert.match(script, /DefaultDirName=\{autopf\}\\Sinan/);
  assert.match(script, /DestDir:\s*"\{app\}\\app"/);
  assert.match(script, /AppMutex=Local\\SinanDesktopInstance/);
  assert.match(script, /ArchitecturesAllowed=arm64/);
  assert.match(script, /ArchitecturesAllowed=x64compatible/);
  assert.match(script, /compiler:Default\.isl/);
  assert.doesNotMatch(script, /ChineseSimplified\.isl/);
});
test('macOS 与 Windows 打包元数据统一显示为司南并保留技术标识', () => {
  const plist = readFileSync(new URL('../apps/desktop/Info.plist', import.meta.url), 'utf8');
  assert.match(plist, /<key>CFBundleExecutable<\/key><string>sinan<\/string>/);
  assert.match(plist, /<key>CFBundleIdentifier<\/key><string>com\.sinan\.desktop<\/string>/);
  // macOS LaunchServices 要求 Info.plist 基础名称与 Sinan.app 目录名一致，否则会忽略 *.lproj 本地化显示名。
  assert.match(plist, /<key>CFBundleName<\/key><string>Sinan<\/string>/);
  assert.match(plist, /<key>CFBundleDisplayName<\/key><string>Sinan<\/string>/);
  assert.match(plist, /<key>CFBundleDevelopmentRegion<\/key><string>zh-Hans<\/string>/);
  assert.match(plist, /<key>LSHasLocalizedDisplayName<\/key><true\/>/);
  for (const locale of darwinLocalizations) assert.match(plist, new RegExp(`<string>${locale}</string>`));

  const resourcesDir = mkdtempSync(join(tmpdir(), 'sinan-lproj-'));
  try {
    writeDarwinLocalizations(resourcesDir);
    for (const locale of darwinLocalizations) {
      assert.equal(readFileSync(join(resourcesDir, `${locale}.lproj`, 'InfoPlist.strings'), 'utf8'), darwinInfoPlistStrings());
    }
  } finally { rmSync(resourcesDir, { recursive: true, force: true }); }

  const winInfo = windowsVersionInfo('1.2.3');
  assert.deepEqual(winInfo.fixed, { file_version: '1.2.3.0', product_version: '1.2.3.0' });
  for (const lang of ['0804', '0409']) {
    assert.equal(winInfo.info[lang].ProductName, appDisplayName);
    assert.equal(winInfo.info[lang].FileDescription, appDisplayName);
    assert.equal(winInfo.info[lang].CompanyName, appDisplayName);
    assert.equal(winInfo.info[lang].OriginalFilename, 'sinan.exe');
    assert.equal(winInfo.info[lang].ProductVersion, '1.2.3');
  }
});
