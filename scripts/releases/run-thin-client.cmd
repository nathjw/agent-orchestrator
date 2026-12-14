@echo off
setlocal DisableDelayedExpansion
if not defined AO_THIN_DATA_DIR set "AO_THIN_DATA_DIR=%USERPROFILE%\.ao\thin-client"
set AO_THIN_DATA_DIR | "%SystemRoot%\System32\findstr.exe" /r /b "AO_THIN_DATA_DIR=[A-Za-z]:[\\/] AO_THIN_DATA_DIR=\\\\" >nul || (
    echo AO_THIN_DATA_DIR must be an absolute path. 1>&2
    exit /b 2
)
set "AO_DATA_DIR=%AO_THIN_DATA_DIR%"
set "ELECTRON_RUN_AS_NODE="
set "CHROME_DEVEL_SANDBOX="
"%~dp0frontend\out\ao-remote-win32-x64\ao-remote.exe" %*
exit /b %errorlevel%
