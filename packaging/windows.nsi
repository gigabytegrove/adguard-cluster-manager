; Windows installer. Unattended use: setup.exe /S
; Uninstall options: uninstall.exe /S [/PURGE] [/REMOVEDNS]
Unicode true
!include MUI2.nsh
!include x64.nsh
!include LogicLib.nsh
!include FileFunc.nsh
!define NAME "AdGuard Cluster Manager"
!define EXE "adguard-cluster-manager.exe"
!define KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\AdGuardClusterManager"
Name "${NAME}"
OutFile "${OUT}"
RequestExecutionLevel admin
InstallDir "$PROGRAMFILES64\AdGuard Cluster Manager"
SetCompressor /SOLID lzma
ShowInstDetails show
VIProductVersion "${VERSION4}"
VIAddVersionKey ProductName "${NAME}"
VIAddVersionKey CompanyName "Gigabyte Grove"
VIAddVersionKey LegalCopyright "MIT License"
VIAddVersionKey FileDescription "${NAME} setup"
VIAddVersionKey FileVersion "${VERSION}"
!define MUI_ICON "icon.ico"
!define MUI_UNICON "icon.ico"
!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TEXT "This installs the cluster service on this computer.$\r$\n$\r$\nAfterwards a page opens in your browser. There you create or join a cluster, and choose whether to install AdGuard Home or keep the one you have.$\r$\n$\r$\nUpdating keeps all settings."
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Open the setup page"
!define MUI_FINISHPAGE_RUN_FUNCTION OpenPage
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "..\LICENSE"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_COMPONENTS
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE English
Var Data

Function OpenPage
  ExecShell "open" "$INSTDIR\setup-code.cmd"
FunctionEnd

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "64-bit Windows is required." /SD IDOK
    SetErrorLevel 2
    Quit
  ${EndIf}
  ${If} "${ARCH}" == "arm64"
  ${AndIfNot} ${IsNativeARM64}
    MessageBox MB_ICONSTOP "This installer is for ARM64 computers. Use the AMD64 installer instead." /SD IDOK
    SetErrorLevel 2
    Quit
  ${EndIf}
  SetRegView 64
FunctionEnd

Section "Install"
  ; Check for competing synchronization software before modifying services.
  ReadEnvStr $0 "ProgramData"
  ${If} $0 == ""
    SetErrorLevel 4
    MessageBox MB_ICONSTOP "Unable to locate ProgramData. Installation cannot safely continue." /SD IDOK
    Abort
  ${EndIf}
  IfFileExists "$0\AdGuardClusterManager\config\ca.pem" sync_guard_complete

  DetailPrint "Checking for conflicting AdGuard synchronization software"
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "/oname=sync-preflight.ps1" "..\internal\syncguard\preflight.ps1"

  nsExec::ExecToLog '"$SYSDIR\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PLUGINSDIR\sync-preflight.ps1"'
  Pop $0
  Delete "$PLUGINSDIR\sync-preflight.ps1"

  ${If} $0 != 0
    SetErrorLevel 4
    MessageBox MB_ICONSTOP "Installation blocked. Disable and remove conflicting AdGuard synchronization software, or resolve the inspection failure shown in the installation details, then retry." /SD IDOK
    Abort
  ${EndIf}

  sync_guard_complete:
  SetOutPath "$INSTDIR"
  DetailPrint "Stopping the service, if it is running"
  nsExec::ExecToLog 'sc.exe stop adguard-cluster-manager'
  Pop $0
  ${If} $0 == 0
    Sleep 6000
  ${EndIf}
  Delete "$INSTDIR\${EXE}.old"
  Rename "$INSTDIR\${EXE}" "$INSTDIR\${EXE}.old"
  File "/oname=${EXE}" "${BIN}/${EXE}"
  File "/oname=LICENSE.txt" "..\LICENSE"
  File "/oname=THIRD_PARTY_NOTICES.txt" "..\THIRD_PARTY_NOTICES.md"
  File "setup-code.cmd"
  File "icon.ico"
  DetailPrint "Registering the service and firewall rules"
  nsExec::ExecToLog '"$INSTDIR\${EXE}" service install'
  Pop $0
  ${If} $0 != 0
    DetailPrint "The service could not be started. Restoring the previous version."
    nsExec::ExecToLog 'sc.exe stop adguard-cluster-manager'
    Pop $1
    IfFileExists "$INSTDIR\${EXE}.old" 0 fresh
      Delete "$INSTDIR\${EXE}"
      Rename "$INSTDIR\${EXE}.old" "$INSTDIR\${EXE}"
      nsExec::ExecToLog 'sc.exe start adguard-cluster-manager'
      Pop $1
      Goto failed
    fresh:
      nsExec::ExecToLog '"$INSTDIR\${EXE}" service uninstall'
      Pop $1
      Delete "$INSTDIR\${EXE}"
    failed:
      SetErrorLevel 3
      Abort "Installation failed. Details are in %ProgramData%\AdGuardClusterManager\logs."
  ${EndIf}
  Delete "$INSTDIR\${EXE}.old"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateDirectory "$SMPROGRAMS\${NAME}"
  CreateShortcut "$SMPROGRAMS\${NAME}\${NAME}.lnk" "$INSTDIR\setup-code.cmd" "" "$INSTDIR\icon.ico"
  WriteRegStr HKLM "${KEY}" DisplayName "${NAME}"
  WriteRegStr HKLM "${KEY}" DisplayVersion "${VERSION}"
  WriteRegStr HKLM "${KEY}" Publisher "Gigabyte Grove"
  WriteRegStr HKLM "${KEY}" DisplayIcon "$INSTDIR\icon.ico"
  WriteRegStr HKLM "${KEY}" InstallLocation "$INSTDIR"
  WriteRegStr HKLM "${KEY}" UninstallString '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKLM "${KEY}" QuietUninstallString '"$INSTDIR\uninstall.exe" /S'
  WriteRegStr HKLM "${KEY}" URLInfoAbout "https://github.com/gigabytegrove/adguard-cluster-manager"
  WriteRegDWORD HKLM "${KEY}" NoModify 1
  WriteRegDWORD HKLM "${KEY}" NoRepair 1
SectionEnd

Section "un.${NAME}" MainSection
  SectionIn RO
SectionEnd
Section /o "un.AdGuard Home and resolver installed by setup" DnsSection
SectionEnd
Section /o "un.Cluster data, backups and history" DataSection
SectionEnd
Section "-un.Finish"
  StrCpy $Data ""
  ${If} ${SectionIsSelected} ${DataSection}
    StrCpy $Data "$Data --purge"
  ${EndIf}
  ${If} ${SectionIsSelected} ${DnsSection}
    StrCpy $Data "$Data --remove-adguard --remove-resolver"
  ${EndIf}
  nsExec::ExecToLog '"$INSTDIR\${EXE}" uninstall$Data'
  Pop $0
  Sleep 1500
  Delete "$INSTDIR\${EXE}"
  Delete "$INSTDIR\${EXE}.old"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  Delete "$INSTDIR\setup-code.cmd"
  Delete "$INSTDIR\icon.ico"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\${NAME}\${NAME}.lnk"
  RMDir "$SMPROGRAMS\${NAME}"
  DeleteRegKey HKLM "${KEY}"
SectionEnd
!insertmacro MUI_UNFUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${MainSection} "The cluster service. AdGuard Home keeps answering DNS."
  !insertmacro MUI_DESCRIPTION_TEXT ${DnsSection} "This computer stops answering DNS. An AdGuard Home that you installed yourself is never removed."
  !insertmacro MUI_DESCRIPTION_TEXT ${DataSection} "This cannot be undone."
!insertmacro MUI_UNFUNCTION_DESCRIPTION_END
Function un.onInit
  SetRegView 64
  ${GetParameters} $0
  ClearErrors
  ${GetOptions} $0 "/PURGE" $1
  ${IfNot} ${Errors}
    !insertmacro SelectSection ${DataSection}
  ${EndIf}
  ClearErrors
  ${GetOptions} $0 "/REMOVEDNS" $1
  ${IfNot} ${Errors}
    !insertmacro SelectSection ${DnsSection}
  ${EndIf}
FunctionEnd
