@echo off
REM ============================================================
REM  syha Desktop App - Windows Build Script (CMD)
REM  用法: scripts\build.cmd
REM  可选: scripts\build.cmd skipnpm   (跳过 npm install)
REM        scripts\build.cmd release   (Release 模式)
REM        scripts\build.cmd skipnpm release
REM ============================================================
setlocal enabledelayedexpansion

set APP_NAME=syha
set SKIP_NPM=0
set RELEASE=0

:parse_args
if "%~1"=="" goto start_build
if /i "%~1"=="skipnpm"   set SKIP_NPM=1
if /i "%~1"=="release"   set RELEASE=1
if /i "%~1"=="-h"        goto show_help
if /i "%~1"=="--help"    goto show_help
shift
goto parse_args

:show_help
echo 用法: scripts\build.cmd [skipnpm] [release]
echo   skipnpm  - 跳过 npm install
echo   release  - Release 模式 (strip + windowsgui)
echo   -h       - 显示帮助
exit /b 0

:start_build
REM 切换到项目根目录
cd /d "%~dp0.."

set START_TIME=%TIME%

echo ============================================
echo   syha Desktop App - Windows Build Script
echo ============================================
echo.

REM ========== Step 1: Clean ==========
echo [1/4] Cleaning build artifacts...
if exist "build\"                (echo   Removing: build\                && rmdir /s /q "build" 2>nul)
if exist "frontend\dist\"       (echo   Removing: frontend\dist\       && rmdir /s /q "frontend\dist" 2>nul)
if exist "frontend\node_modules\.cache\" (echo   Removing: frontend\node_modules\.cache\ && rmdir /s /q "frontend\node_modules\.cache" 2>nul)
if exist "cmd\syha\frontend\"   (echo   Removing: cmd\syha\frontend\   && rmdir /s /q "cmd\syha\frontend" 2>nul)
echo   Cleaning Go build cache...
go clean -cache -modcache 2>nul
echo   Clean complete.
echo.

REM ========== Step 2: npm install ==========
if %SKIP_NPM%==1 (
    echo [2/4] Skipping npm install.
) else (
    echo [2/4] Installing frontend dependencies...
    cd frontend
    call npm install
    if errorlevel 1 (
        echo   ERROR: npm install failed!
        cd ..
        exit /b 1
    )
    cd ..
    echo   npm install complete.
)
echo.

REM ========== Step 3: Build with Wails ==========
echo [3/4] Building with Wails...

set WAILS_ARGS=build
if %RELEASE%==1 set WAILS_ARGS=build -ldflags "-s -w -H windowsgui"

wails %WAILS_ARGS%
if errorlevel 1 (
    echo   ERROR: Wails build failed!
    exit /b 1
)
echo   Wails build complete.
echo.

REM ========== Step 4: Copy output ==========
echo [4/4] Copying binary to build\...
if not exist "build\" mkdir "build"
if exist "build\bin\%APP_NAME%.exe" (
    copy /y "build\bin\%APP_NAME%.exe" "build\%APP_NAME%.exe" >nul
    echo   Binary: build\%APP_NAME%.exe
) else (
    echo   WARNING: wails output not found, fallback to go build...
    if exist "frontend\dist\" (
        if not exist "cmd\syha\frontend\dist\" mkdir "cmd\syha\frontend\dist"
        xcopy /e /y /q "frontend\dist\*" "cmd\syha\frontend\dist\" >nul
    )
    go build -tags "desktop,production" -ldflags "-s -w -H windowsgui" -o "build\%APP_NAME%.exe" ./cmd/syha
    if errorlevel 1 (
        echo   ERROR: go build failed!
        exit /b 1
    )
    echo   Fallback build complete.
)
echo.

REM ========== Done ==========
set END_TIME=%TIME%
echo ============================================
echo   BUILD SUCCESSFUL!
echo   Output: build\%APP_NAME%.exe
echo   Started:  %START_TIME%
echo   Finished: %END_TIME%
echo ============================================

endlocal
