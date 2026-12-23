@echo off
setlocal
set "GOEXE=D:\Tools\go\bin\go.exe"
if exist "%GOEXE%" (
    set "GOROOT=D:\Tools\go"
    goto go_ok
)
where go.exe >nul 2>nul
if errorlevel 1 (
    echo [ERROR] Go compiler not found. Install Go 1.24+ or put it at D:\Tools\go.
    exit /b 1
)
set "GOEXE=go.exe"
:go_ok

cd /d "%~dp0"
set "GOOS=windows"
set "GOARCH=amd64"
set "CGO_ENABLED=0"
"%GOEXE%" build -trimpath -ldflags="-s -w -H=windowsgui" -o WxVideoTool.exe .
if errorlevel 1 (
    echo [FAILED] Go build error.
    exit /b 1
)
echo [OK] Built WxVideoTool.exe
