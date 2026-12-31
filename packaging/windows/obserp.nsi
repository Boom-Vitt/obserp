; Unsigned installer for the obserp window.
; The landing page explains SmartScreen (More info, then Run anyway)
; and Smart App Control. This script does not claim those prompts are absent.
; The installer copies the Wails window and, beside it, bundle\ (obserpd, Postgres, Ollama).

Unicode true
; App icon: prebuilt export of the obserp mark, see packaging/brand/render.py.
Icon "icon.ico"
UninstallIcon "icon.ico"
; The portable tree is large. Leave it uncompressed so the CI pack step
; does not spend the job on LZMA. The installer is therefore large.
SetCompress off
Name "obserp"
VIProductVersion "2.4.1.0"
VIFileVersion "2.4.1.0"
VIAddVersionKey /LANG=1033 "ProductName" "obserp"
VIAddVersionKey /LANG=1033 "FileDescription" "obserp"
VIAddVersionKey /LANG=1033 "ProductVersion" "2.4.1"
VIAddVersionKey /LANG=1033 "FileVersion" "2.4.1"
OutFile "obserp-windows-x64-setup.exe"
InstallDir "$LOCALAPPDATA\BoomBigNose"
RequestExecutionLevel user
Page directory
Page instfiles

Section "obserp"
  SetShellVarContext current
  SetOutPath $INSTDIR
  ; Installs made before the obserp rename share this folder: drop their window and shortcuts.
  Delete "$INSTDIR\BoomBigNose.exe"
  Delete "$SMPROGRAMS\BoomBigNose.lnk"
  Delete "$SMPROGRAMS\oserp.lnk"
  File /oname=obserp.exe "obserp.exe"
  File /oname=obserp-cli.exe "obserp-cli.exe"
  ; Deprecated alias for one release: same binary, detected by its argv[0] name.
  File /oname=boombignose-cli.exe "obserp-cli.exe"
  File /oname=icon.ico "icon.ico"
  SetOutPath "$INSTDIR\bundle"
  ; An in-place upgrade from the Node bundle would otherwise leave node.exe and
  ; erp\server.js beside obserpd, and the launcher would keep the legacy stack.
  Delete "$INSTDIR\bundle\node.exe"
  RMDir /r "$INSTDIR\bundle\erp"
  RMDir /r "$INSTDIR\bundle\auth"
  RMDir /r "$INSTDIR\bundle\postgrest"
  File /r "bundle\*.*"
  CreateShortcut "$SMPROGRAMS\obserp.lnk" "$INSTDIR\obserp.exe" "" "$INSTDIR\icon.ico"
  WriteUninstaller "$INSTDIR\uninstall.exe"
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  Delete "$INSTDIR\obserp.exe"
  Delete "$INSTDIR\obserp-cli.exe"
  Delete "$INSTDIR\boombignose-cli.exe"
  Delete "$INSTDIR\icon.ico"
  Delete "$INSTDIR\uninstall.exe"
  Delete "$SMPROGRAMS\obserp.lnk"
  RMDir /r "$INSTDIR\bundle"
  RMDir "$INSTDIR"
SectionEnd
