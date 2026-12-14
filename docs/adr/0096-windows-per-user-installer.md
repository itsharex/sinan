# ADR 0096：Windows 用户级安装包与自动更新分层衔接

- 日期：2026-12-14
- 状态：已实施；无界面检查与跨平台编译已执行，Windows 原生安装器编译与实机安装/更新/卸载验收待 CI 与实机确认

## 背景

此前 Windows 仅提供便携压缩包 `Sinan-<版本>-windows-<架构>.zip`，没有开始菜单快捷方式、系统「已安装的应用」卸载入口、Windows 可执行文件图标/版本资源或 WebView2 Runtime 安装前检测；且用户将压缩包解压到含杂文件的目录时，宿主自动更新因目录白名单校验会拒绝替换。

同时，`internal/hostupdate` 要求非 macOS 应用目录内严格仅包含四个可执行文件与 `release.json`，并通过整目录重命名实现原子替换与 30 秒就绪回退。若安装器把卸载程序（`unins000.exe` / `unins000.dat`）写入同一应用目录，会直接破坏现有自动更新；而系统级（Per-Machine）安装引入 UAC 提权，容易与用户目录（`%APPDATA%\Sinan`）产生权限和账号错位。

## 决策

为 Windows amd64 / arm64 引入基于 **Inno Setup 6.3+** 的用户级安装程序（Per-User），与现有宿主自动更新保持零冲突衔接：

1. **双层目录布局，完全复用既有自动更新**
   - 安装器使用 `PrivilegesRequired=lowest`，默认安装至 `%LOCALAPPDATA%\Programs\Sinan`，无需管理员权限、不弹 UAC。
   - 外层目录 `%LOCALAPPDATA%\Programs\Sinan\` 存放 Inno Setup 卸载器（`unins000.exe` / `unins000.dat`）；实际应用文件部署在子目录 `%LOCALAPPDATA%\Programs\Sinan\app\`，内容与便携包完全一致（四个 `.exe` 与 `release.json`）。
   - 应用内自动更新继续下载同版本的 `Sinan-<版本>-windows-<架构>.zip`，在同卷父目录创建 `.sinan-update-*` 并原子替换 `app\` 目录，保留 30 秒启动回执与失败自动回滚，不触碰外层卸载程序；快捷方式与自启路径始终指向 `...\Sinan\app\sinan.exe`，更新前后不变。
   - 新版宿主在 `hostupdate.ConfirmStartup` 写回健康回执后，以最佳努力方式核对 `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\{9A6F8C4E-5B21-4E9D-8D47-3E2A1F6C9B04}_is1` 的 `InstallLocation` 与当前 `app\` 父目录一致时，同步刷新 `DisplayVersion`，避免系统「已安装的应用」版本号滞后；便携实例不受影响。
2. **Release 资产与用户展示策略**
   - GitHub Release 资产扩展为 8 份（原 6 份三平台归档 + 新增 `Sinan-<版本>-windows-amd64-setup.exe`、`Sinan-<版本>-windows-arm64-setup.exe`）及统一 `SHA256SUMS.txt`。
   - 面向 Windows 用户仅展示并引导下载 `*-setup.exe` 安装器；Windows `.zip` 仅作为应用内自动更新资产保留，不在面向用户的下载说明中作为推荐入口。
3. **运行实例检测、WebView2 检测与卸载边界**
   - 默认发行实例（`useBundledPlugins == true`）在 Windows 启动时创建具名互斥量 `Local\SinanDesktopInstance`，供 Inno Setup `AppMutex` 在覆盖安装与卸载前检测托盘运行中的司南；开发实例（`-plugins`）不占用该互斥量，保持可并行运行。
   - 安装前检测注册表中的 WebView2 Runtime Evergreen 版本（要求主版本 `>= 119`）；缺失或过旧时弹窗提示并引导跳转微软官方下载页面，不捆绑离线 Runtime。
   - 卸载时清理 `app\`、自动更新遗留的 `.sinan-update-*` 目录、快捷方式及指向本安装路径的自启项；默认保留 `%APPDATA%\Sinan` 与 `%LOCALAPPDATA%\Sinan`，交互卸载时提供默认否定的可选删除确认，静默卸载不删用户数据。
4. **Windows PE 图标与版本资源**
   - 新增由 `apps/desktop/assets/icon.png` 生成的多分辨率 `apps/desktop/assets/AppIcon.ico` 与 `build/windows/sinan.exe.manifest`（含 `PerMonitorV2`、`longPathAware` 与 `asInvoker`）。
   - Windows 构建在编译 `sinan.exe` 前通过锁定版本的 `wails3 generate syso` 临时生成 `.syso` 并嵌入图标与版本元数据，编译结束后立即清理，不污染源码树。

## 影响与权衡

- **无签名边界**：当前仍无 Authenticode 代码签名证书，安装器与 `sinan.exe` 在首次运行时可能触发 Windows SmartScreen 提示，本方案不宣称已具备代码签名信任链。
- **架构与 CI**：`amd64` 使用 `x64compatible`、`arm64` 使用 `arm64`，分别在 `windows-2022` 与 `windows-11-arm` 原生构建；CI 自动检查并确保 Inno Setup 6.3+ 可用。
- **插件与协议边界**：不改变公共插件协议、SDK、权限模型或插件商店格式，不涉及 `sinan-official-plugins` 与 `sinan-plugin-registry` 联动；内置插件的跨版本对齐由 [ADR 0095](0095-bundled-plugin-auto-upgrade.md) 负责。

## 验证边界

- 本地可完成安装脚本结构断言、八资产发布核验测试、`wails3 generate syso` 双架构验证、卸载路径匹配单元测试与跨平台 Go 交叉编译检查。
- `ISCC.exe` 编译真实安装器以及 Windows x64/ARM64 实机安装、WebView2 缺失跳转、托盘运行覆盖安装、应用内自动更新与卸载留存均需在 Windows CI 与实机环境验收。
