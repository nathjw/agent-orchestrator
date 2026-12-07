@echo off
setlocal
if not defined AO_THIN_DATA_DIR set "AO_THIN_DATA_DIR=%USERPROFILE%\.ao\thin-client"
set "AO_DATA_DIR=%AO_THIN_DATA_DIR%"
set "ELECTRON_RUN_AS_NODE="
set "CHROME_DEVEL_SANDBOX="
"%~dp0frontend\out\ao-remote-win32-x64\ao-remote.exe" %*
exit /b %errorlevel%
