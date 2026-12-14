# ADR 0095：宿主内嵌内置插件受控自动升级

- 日期：2026-12-14
- 状态：已实施；无界面回归与交叉编译已执行，实机桌面与升级流程待验收

## 背景

此前桌面宿主启动时仅通过 `installMissingBundledPlugins` 安装用户插件目录中缺失的内置插件（`system.app-search`、`system.settings`、`system.plugin-manager`），对已存在的内置插件直接跳过。`pluginmanager.Migrate` 只处理 `system.plugin-manager` 升级与退役 `system.plugin-store` 清理，不覆盖 `system.app-search` 与 `system.settings`。

这在升级桌面本体（包括手动替换便携包、安装包升级与宿主自动更新）时会导致严重不一致：例如 Windows 上曾运行过旧版 `system.app-search` 0.5.0（尚未接入 `SHGetFileInfoW` 图标提取）的用户，即使升级到最新发行版，宿主依然跳过 `%APPDATA%\Sinan\plugins\system.app-search`，继续运行旧的 `backend\plugin.exe`，造成应用检索图标持续缺失；且 `system.app-search` 受内置保护禁止卸载，普通用户无法通过插件中心重装。由于程序安装目录与用户插件目录分离，且宿主自动更新直接替换应用目录而不调用外部安装器，单纯切换为系统安装包无法根治该问题。

## 决策

将普通发行启动的内置插件初始化演进为受控同步 `syncBundledPlugins`（仅在未指定 `-plugins`、非 `-ui-probe` 且非 `-ui-acceptance` 时执行），同时保持 All-in-Plugin 与本地修改保护边界：

1. **严格按版本升级，不降级、不重复重写**
   - 读取宿主内嵌快照中的 `manifest.json` 版本号，仅在 `bundledVersion > installed.Version`（SemVer 严格更高）时尝试升级；相同版本或宿主回退到旧版时直接跳过，避免冷启动额外 I/O 及意外降级。
2. **宿主托管基线（Host-owned Baseline）**
   - 宿主在私有状态目录 `.sinan-state/bundled-plugins/<id>` 中以原子写方式记录每次由宿主安装或升级成功的包内容指纹（64 位小写 SHA-256）。
   - 一旦存在托管基线，基线指纹即作为该插件是否被本地修改的权威依据：只有磁盘当前指纹与基线完全一致才允许自动升级；哪怕只改动包内一个字节，也视为本地修改并拒绝覆盖。
   - 托管基线不依赖固定文件清单，允许未来内置插件快照安全演进目录结构。
3. **历史无基线安装的发行快照形态识别**
   - 为兼容上线前已安装的老用户（尚未记录托管基线），在无基线记录时通过内核只读 `PackageContents`（本次新增 `Dirs` 目录列表，覆盖空子目录检查）与清单形态识别未修改的发行快照，不执行旧包代码：
     - `system.settings` / `system.plugin-manager`：沿用 ADR 0069 扁平声明组件形态（无子目录，仅 `manifest.json` 与可选 `icon.svg`，单一 `open` 可信视图命令）。
     - `system.app-search`：仅包含单个 `backend` 子目录，文件仅限 `manifest.json`、可选 `icon.svg` 与恰好一个 `backend/plugin` 或 `backend/plugin.exe`，清单仅声明 `applications` 搜索提供者与 `launch`/`refresh` 两条直连命令。
   - 历史无基线且非扁平的 `system.plugin-manager`（如 0.6.0 源码树安装）仍交由紧随其后的 `pluginmanager.Migrate` 按既有指纹白名单与诊断规则处理。
4. **复用内核事务升级与可写暂存目录回退**
   - 升级统一走 `PreviewPackage` + `ApplyPackage` 事务链路（校验候选与已安装包指纹、备份旧目录、写入 journal、对 `system.app-search` 激活并校验搜索/取消能力、失败自动回滚到旧版）。
   - 用户设置、私有文档、缓存与使用历史保留在 `.sinan-state`，不受升级影响。
   - 临时解包目录沿用 ADR 0092 策略：优先系统临时目录，不可写时回退到插件根目录下的 `.sinan-state/tmp`。
5. **保护开发链接、本地变体与损坏目录**
   - 开发链接（`Development`）、已检测改动（`Changed`）、托管基线不匹配或含额外文件/子目录的历史包均保持原文件不覆盖，并在启动诊断中报告原因，引导通过恢复入口或发行版删除该插件目录后重启处理。
   - 损坏目录仍由 `manager.Install` 拒绝覆盖，不静默替换。

## 影响与权衡

- **跨平台一致性**：macOS、Windows、Linux 的 arm64/amd64 共用同一 Go 同步与内核事务路径，不增加原生系统依赖、公共协议字段、SDK 变更或权限扩张，不涉及独立官方插件仓库或插件登记仓库格式联动。
- **兼容性与权衡**：对于尚无历史基线的旧版 `system.app-search`，若用户在保持完全相同目录结构、文件名和更低版本号的前提下仅替换了 `backend/plugin(.exe)` 二进制本身，首次升级会按历史发行快照形态覆盖（与 ADR 0069 对扁平声明包的权衡一致）；升级完成后即写入托管基线，后续任何字节修改均受严格保护。
- **版本约定**：内置插件每次发布变更都应提升对应 `manifest.json` 的 SemVer 版本号，否则已安装实例不会因同版本号触发覆盖。
- **与自动更新及安装包的关系**：便携包覆盖、宿主应用内自动更新与未来各平台安装包均可共用本机制自动对齐内置插件。

## 验证边界

- 核对无界面测试、静态检查及 macOS/Windows/Linux arm64/amd64 交叉编译；具体验证记录见 `docs/cross-platform.md`。
- 真实桌面更新重启、三端实际图标显示及文件占用场景尚未通过实机 UI 验收，不将无界面回归或交叉编译等同于实机验收。
