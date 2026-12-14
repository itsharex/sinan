; Sinan Windows Per-User Installer (Inno Setup 6.3+)
; Installs the portable app directory under {app}\app so host auto-update can
; replace {app}\app atomically without touching the outer uninstaller.

#ifndef MyAppVersion
  #error "MyAppVersion must be passed via /DMyAppVersion=..."
#endif
#ifndef MyWindowsVersion
  #define MyWindowsVersion "0.0.0.0"
#endif
#ifndef MyArch
  #error "MyArch must be passed via /DMyArch=amd64|arm64"
#endif
#ifndef MySourceDir
  #error "MySourceDir must be passed via /DMySourceDir=..."
#endif
#ifndef MyOutputDir
  #error "MyOutputDir must be passed via /DMyOutputDir=..."
#endif
#ifndef MyOutputBaseFilename
  #error "MyOutputBaseFilename must be passed via /DMyOutputBaseFilename=..."
#endif
#ifndef MyIconFile
  #error "MyIconFile must be passed via /DMyIconFile=..."
#endif

#define MyAppName "司南"
#define MyAppId "{{9A6F8C4E-5B21-4E9D-8D47-3E2A1F6C9B04}"
#define MyAppURL "https://github.com/zhyipeng/sinan"
#define MyWebView2URL "https://developer.microsoft.com/microsoft-edge/webview2/"

[Setup]
AppId={#MyAppId}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
VersionInfoVersion={#MyWindowsVersion}
AppVerName={#MyAppName} {#MyAppVersion}
AppPublisher=Sinan
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}
AppUpdatesURL={#MyAppURL}
DefaultDirName={autopf}\Sinan
UsePreviousAppDir=yes
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
AppMutex=Local\SinanDesktopInstance
CloseApplications=yes
CloseApplicationsFilter=*.exe
RestartApplications=no
OutputDir={#MyOutputDir}
OutputBaseFilename={#MyOutputBaseFilename}
SetupIconFile={#MyIconFile}
UninstallDisplayIcon={app}\app\sinan.exe
UninstallDisplayName={#MyAppName}
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
#if MyArch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#elif MyArch == "amd64"
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#else
  #error "Unsupported MyArch (expected amd64 or arm64)"
#endif

[Languages]
Name: "default"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; Flags: unchecked

[Files]
Source: "{#MySourceDir}\*"; DestDir: "{app}\app"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\app\sinan.exe"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\app\sinan.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\app\sinan.exe"; Description: "立即启动{#MyAppName}"; Flags: nowait postinstall skipifsilent

[Code]
const
  WebView2ClientKey = 'SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';
  WebView2Wow64Key = 'SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';
  MinWebView2Major = 119;

function ParseMajorVersion(const VersionText: string): Integer;
var
  DotPos: Integer;
  MajorPart: string;
begin
  Result := 0;
  DotPos := Pos('.', VersionText);
  if DotPos > 1 then
    MajorPart := Copy(VersionText, 1, DotPos - 1)
  else
    MajorPart := VersionText;
  Result := StrToIntDef(MajorPart, 0);
end;

function HasSupportedWebView2(): Boolean;
var
  VersionValue: string;
begin
  Result := False;
  if RegQueryStringValue(HKEY_LOCAL_MACHINE, WebView2Wow64Key, 'pv', VersionValue) and
     (ParseMajorVersion(VersionValue) >= MinWebView2Major) then
  begin
    Result := True;
    Exit;
  end;
  if RegQueryStringValue(HKEY_LOCAL_MACHINE, WebView2ClientKey, 'pv', VersionValue) and
     (ParseMajorVersion(VersionValue) >= MinWebView2Major) then
  begin
    Result := True;
    Exit;
  end;
  if RegQueryStringValue(HKEY_CURRENT_USER, WebView2ClientKey, 'pv', VersionValue) and
     (ParseMajorVersion(VersionValue) >= MinWebView2Major) then
  begin
    Result := True;
    Exit;
  end;
end;

function InitializeSetup(): Boolean;
var
  ErrorCode: Integer;
begin
  Result := True;
  if not HasSupportedWebView2() then
  begin
    if not WizardSilent() then
    begin
      if MsgBox(
        '司南需要 Microsoft Edge WebView2 Runtime 119 或更高版本才能运行。' + #13#10 + #13#10 +
        '是否现在打开微软官方下载页面安装 WebView2 Runtime，完成后再重新运行本安装程序？',
        mbConfirmation, MB_YESNO) = IDYES then
      begin
        ShellExec('open', '{#MyWebView2URL}', '', '', SW_SHOWNORMAL, ewNoWait, ErrorCode);
      end;
    end;
    Result := False;
  end;
end;

procedure RemoveUpdateStagingDirs(const RootDir: string);
var
  FindRec: TFindRec;
begin
  if FindFirst(AddBackslash(RootDir) + '.sinan-update-*', FindRec) then
  begin
    try
      repeat
        if (FindRec.Attributes and FILE_ATTRIBUTE_DIRECTORY) <> 0 then
          DelTree(AddBackslash(RootDir) + FindRec.Name, True, True, True);
      until not FindNext(FindRec);
    finally
      FindClose(FindRec);
    end;
  end;
end;

procedure RemoveMatchingAutostart(const AppExe: string);
var
  RunValue: string;
begin
  if RegQueryStringValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'Sinan', RunValue) then
  begin
    if Pos(Lowercase(AppExe), Lowercase(RunValue)) > 0 then
      RegDeleteValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'Sinan');
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  AppDir: string;
  AppExe: string;
  ConfigDir: string;
  CacheDir: string;
begin
  if CurUninstallStep = usPostUninstall then
  begin
    AppDir := ExpandConstant('{app}');
    AppExe := AddBackslash(AppDir) + 'app\sinan.exe';
    RemoveMatchingAutostart(AppExe);
    // Remove binaries replaced by in-app auto-update and any leftover backup directories.
    DelTree(AddBackslash(AppDir) + 'app', True, True, True);
    RemoveUpdateStagingDirs(AppDir);
    RemoveDir(AppDir);

    if not UninstallSilent() then
    begin
      ConfigDir := ExpandConstant('{userappdata}\Sinan');
      CacheDir := ExpandConstant('{localappdata}\Sinan');
      if (DirExists(ConfigDir) or DirExists(CacheDir)) and
         (MsgBox(
           '是否同时删除司南的用户配置、已安装插件及本地缓存？' + #13#10 +
           '选择“否”将保留所有插件与配置，便于下次重新安装时直接恢复。',
           mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES) then
      begin
        DelTree(ConfigDir, True, True, True);
        DelTree(CacheDir, True, True, True);
      end;
    end;
  end;
end;
