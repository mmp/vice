@echo off
setlocal enabledelayedexpansion

REM Build script for vice (Windows)
REM
REM Usage: build.bat [options]
REM
REM Options:
REM   --check         Run gofmt and staticcheck
REM   --test          Run tests
REM   --all           Run all steps (--check --test, then build)
REM   --release       Build release binary (with the release tag)
REM   --icons         Prepare Windows icon resources (requires go-winres)
REM   --help          Show this help message
REM
REM Prerequisites:
REM   - Go installed and in PATH
REM   - MinGW-w64 installed and in PATH (for gcc, cmake)
REM   - Visual Studio Build Tools with C++ workload (for sherpa-onnx MSVC build)
REM
REM whisper-cpp is built automatically if needed.

REM When "exit /b 1" runs inside a parenthesized block that has more commands
REM after it, it sets ERRORLEVEL, but cmd /c (which is how PowerShell and CI
REM run this script) returns 0. So the script runs as a subroutine, and this
REM top-level exit returns the ERRORLEVEL that it leaves.
call :main %*
exit /b %errorlevel%

:main
set DO_CHECK=0
set DO_TEST=0
set DO_RELEASE=0
set DO_ICONS=0

call :check_submodule whisper.cpp
if errorlevel 1 exit /b 1
call :check_submodule sherpa-onnx
if errorlevel 1 exit /b 1

REM Sync models from R2 if needed
call :sync_models
if errorlevel 1 exit /b 1

REM Parse arguments
:parse_args
if "%~1"=="" goto done_parsing
if "%~1"=="--check" set DO_CHECK=1
if "%~1"=="--test" set DO_TEST=1
if "%~1"=="--release" set DO_RELEASE=1
if "%~1"=="--icons" set DO_ICONS=1
if "%~1"=="--all" (
    set DO_CHECK=1
    set DO_TEST=1
)
if "%~1"=="--help" (
    echo Build script for vice ^(Windows^)
    echo.
    echo Usage: build.bat [options]
    echo.
    echo Options:
    echo   --check         Run gofmt and staticcheck
    echo   --test          Run tests
    echo   --all           Run all steps
    echo   --release       Build release binary
    echo   --icons         Prepare Windows icon resources
    echo   --help          Show this help message
    exit /b 0
)
shift
goto parse_args
:done_parsing

REM Download and extract SDL2 if not present
if not exist "ext\SDL2-2.24.0" (
    echo === Downloading SDL2 ===
    if not exist "ext" mkdir ext
    curl -L -o ext\SDL2-devel-2.24.0-mingw.zip https://github.com/libsdl-org/SDL/releases/download/release-2.24.0/SDL2-devel-2.24.0-mingw.zip
    if errorlevel 1 exit /b 1
    echo Extracting SDL2...
    powershell -Command "Expand-Archive -Path 'ext\SDL2-devel-2.24.0-mingw.zip' -DestinationPath 'ext'"
    if errorlevel 1 exit /b 1
    del ext\SDL2-devel-2.24.0-mingw.zip
)

REM Set SDL2 paths only if not already set (allows CI to override)
if not defined CGO_CFLAGS (
    set SDL2_DIR=%CD%\ext\SDL2-2.24.0\x86_64-w64-mingw32
    set CGO_CFLAGS=-I !SDL2_DIR!\include
    set CGO_CPPFLAGS=-I !SDL2_DIR!\include
    set CGO_LDFLAGS=-L !SDL2_DIR!\lib
)   

REM Copy runtime DLLs from ext/ to windows/ if available
set MINGW_BIN=%CD%\ext\mingw\mingw64\bin
if exist "!MINGW_BIN!\libgcc_s_seh-1.dll" (
    if not exist "windows\libgcc_s_seh-1.dll" (
        echo Copying MinGW runtime DLLs to windows/
        copy "!MINGW_BIN!\libgcc_s_seh-1.dll" "windows\" >nul
        copy "!MINGW_BIN!\libstdc++-6.dll" "windows\" >nul
        if exist "!MINGW_BIN!\libwinpthread-1.dll" copy "!MINGW_BIN!\libwinpthread-1.dll" "windows\" >nul
    )
)
if exist "!SDL2_DIR!\bin\SDL2.dll" (
    if not exist "windows\SDL2.dll" (
        echo Copying SDL2.dll to windows/
        copy "!SDL2_DIR!\bin\SDL2.dll" "windows\" >nul
    )
)

REM Check if Vulkan SDK is available
set VULKAN_AVAILABLE=0
if defined VULKAN_SDK (
    echo Checking for Vulkan SDK at !VULKAN_SDK!
    if exist "!VULKAN_SDK!\Bin\glslc.exe" (
        set VULKAN_AVAILABLE=1
        echo Vulkan SDK detected at !VULKAN_SDK!
    ) else (
        echo glslc.exe not found at !VULKAN_SDK!\Bin\glslc.exe
        dir "!VULKAN_SDK!\Bin" 2>nul || echo Bin directory not found
    )
) else (
    echo VULKAN_SDK environment variable not set
)

REM Ship the Vulkan loader. It isn't part of Windows--GPU drivers and the
REM Vulkan SDK installer are what put it in System32--but ggml-vulkan imports
REM it at load time, so on a machine whose driver has no Vulkan support
REM vice.exe dies in the loader before main() runs. With the loader present
REM but no driver behind it, instance creation fails cleanly and whisper.cpp
REM falls back to the CPU.
if !VULKAN_AVAILABLE!==1 call :copy_vulkan_loader
if errorlevel 1 exit /b 1

REM Build sherpa-onnx if needed.
REM sherpa-onnx's fetched dependencies (kaldifst, simple-sentencepiece) add
REM MSVC-specific compiler flags (/wd*, /std:c++14) that break MinGW/GCC.
REM We build sherpa-onnx with MSVC (NMake) which produces DLLs and import
REM libraries (.lib) that MinGW-compiled Go code can link against.
REM BUILD_SHARED_LIBS=ON is required so the output is a DLL + import lib.
REM SHERPA_ONNX_USE_PRE_INSTALLED_ONNXRUNTIME_IF_AVAILABLE=OFF keeps sherpa-onnx
REM from picking up an onnxruntime installed elsewhere on the machine; tts/tts.go
REM links the one sherpa-onnx downloads into build_go\_deps.

REM Locate MSVC (vcvarsall.bat) via vswhere
set VCVARSALL=
for /f "usebackq tokens=*" %%i in (`"%ProgramFiles(x86)%\Microsoft Visual Studio\Installer\vswhere.exe" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath 2^>nul`) do (
    set "VCVARSALL=%%i\VC\Auxiliary\Build\vcvarsall.bat"
)
if not defined VCVARSALL (
    echo Error: Could not find MSVC vcvarsall.bat via vswhere.
    echo Please install Visual Studio Build Tools with the C++ workload.
    exit /b 1
)
if not exist "!VCVARSALL!" (
    echo Error: vcvarsall.bat not found at !VCVARSALL!
    exit /b 1
)

REM Rebuild sherpa-onnx from scratch, and copy its DLLs to windows/ again, when
REM its submodule moved to another commit.
call :clean_stale_build sherpa-onnx
if not exist "sherpa-onnx\build_go" (
    del /q windows\sherpa-onnx-c-api.dll windows\onnxruntime.dll 2>nul
)

if not exist "sherpa-onnx\build_go\lib\sherpa-onnx-c-api.lib" (
    echo === Building sherpa-onnx with MSVC ===
    setlocal
    call "!VCVARSALL!" x64
    if errorlevel 1 (
        echo Error: Failed to set up MSVC environment.
        endlocal
        exit /b 1
    )
    cmake -S sherpa-onnx -B sherpa-onnx\build_go ^
        -G "NMake Makefiles" ^
        -DCMAKE_VS_PLATFORM_NAME=x64 ^
        -DBUILD_SHARED_LIBS=ON ^
        -DSHERPA_ONNX_USE_PRE_INSTALLED_ONNXRUNTIME_IF_AVAILABLE=OFF ^
        -DSHERPA_ONNX_ENABLE_TTS=ON ^
        -DSHERPA_ONNX_ENABLE_CHECK=OFF ^
        -DSHERPA_ONNX_ENABLE_BINARY=OFF ^
        -DSHERPA_ONNX_ENABLE_WEBSOCKET=OFF ^
        -DSHERPA_ONNX_ENABLE_PORTAUDIO=OFF ^
        -DSHERPA_ONNX_ENABLE_TESTS=OFF ^
        -DSHERPA_ONNX_ENABLE_SPEAKER_DIARIZATION=OFF ^
        -DSHERPA_ONNX_BUILD_C_API_EXAMPLES=OFF ^
        -DCMAKE_BUILD_TYPE=Release
    if errorlevel 1 (
        endlocal
        exit /b 1
    )
    cmake --build sherpa-onnx\build_go
    if errorlevel 1 (
        endlocal
        exit /b 1
    )
    endlocal
    call :write_build_stamp sherpa-onnx
    echo sherpa-onnx built successfully.
)

REM Copy sherpa-onnx runtime DLLs to windows/ if not already there
if not exist "windows\sherpa-onnx-c-api.dll" (
    echo Copying sherpa-onnx runtime DLLs to windows/
    for /r sherpa-onnx\build_go %%f in (sherpa-onnx-c-api.dll) do (
        if exist "%%f" copy /y "%%f" "windows\sherpa-onnx-c-api.dll" >nul
    )
)
if not exist "windows\onnxruntime.dll" (
    for /r sherpa-onnx\build_go\_deps %%f in (onnxruntime.dll) do (
        if exist "%%f" (
            echo Copying onnxruntime.dll to windows/
            copy /y "%%f" "windows\" >nul
        )
    )
)

REM Build whisper-cpp if needed, from scratch when its submodule moved to
REM another commit
call :clean_stale_build whisper.cpp
if not exist "whisper.cpp\build_go\src\libwhisper.a" (
    echo === Building whisper-cpp ===
    REM Disable GGML_NATIVE to avoid using -march=native which would compile
    REM for the build machine's CPU. Instead, explicitly enable instruction sets
    REM that are available on computers from ~2013+ (Haswell era):
    REM - SSE4.2, AVX, F16C: Intel Ivy Bridge 2012+, AMD Piledriver 2012+
    REM - AVX2, FMA, BMI2: Intel Haswell 2013+, AMD Excavator 2015+
    if !VULKAN_AVAILABLE!==1 (
        echo Building with Vulkan GPU support...
        cmake -S whisper.cpp -B whisper.cpp\build_go ^
            -G "MinGW Makefiles" ^
            -DBUILD_SHARED_LIBS=OFF ^
            -DGGML_CPU=ON ^
            -DGGML_VULKAN=ON ^
            -DGGML_OPENMP=OFF ^
            -DGGML_NATIVE=OFF ^
            -DGGML_SSE42=ON ^
            -DGGML_AVX=ON ^
            -DGGML_AVX2=ON ^
            -DGGML_FMA=ON ^
            -DGGML_F16C=ON ^
            -DGGML_BMI2=ON ^
            -DCMAKE_BUILD_TYPE=Release ^
            -DCMAKE_C_FLAGS="-D_WIN32_WINNT=0x0601 -DWINVER=0x0601" ^
            -DCMAKE_CXX_FLAGS="-D_WIN32_WINNT=0x0601 -DWINVER=0x0601"
    ) else (
        echo Building without GPU support (Vulkan SDK not found^)...
        cmake -S whisper.cpp -B whisper.cpp\build_go ^
            -G "MinGW Makefiles" ^
            -DBUILD_SHARED_LIBS=OFF ^
            -DGGML_CPU=ON ^
            -DGGML_OPENMP=OFF ^
            -DGGML_NATIVE=OFF ^
            -DGGML_SSE42=ON ^
            -DGGML_AVX=ON ^
            -DGGML_AVX2=ON ^
            -DGGML_FMA=ON ^
            -DGGML_F16C=ON ^
            -DGGML_BMI2=ON ^
            -DCMAKE_BUILD_TYPE=Release ^
            -DCMAKE_C_FLAGS="-D_WIN32_WINNT=0x0601 -DWINVER=0x0601" ^
            -DCMAKE_CXX_FLAGS="-D_WIN32_WINNT=0x0601 -DWINVER=0x0601"
    )
    if errorlevel 1 exit /b 1

    cmake --build whisper.cpp\build_go --parallel 4
    if errorlevel 1 exit /b 1

    REM Ensure ggml libraries are in expected location
    if not exist whisper.cpp\build_go\ggml\src mkdir whisper.cpp\build_go\ggml\src
    for %%b in (ggml ggml-base ggml-cpu) do (
        if not exist "whisper.cpp\build_go\ggml\src\lib%%b.a" (
            for /r whisper.cpp\build_go %%f in (%%b.a lib%%b.a) do (
                if exist "%%f" copy /y "%%f" "whisper.cpp\build_go\ggml\src\lib%%b.a" >nul 2>&1
            )
        )
    )
    REM Copy Vulkan library if built with Vulkan support
    if !VULKAN_AVAILABLE!==1 (
        echo Looking for Vulkan library in build output...
        if not exist whisper.cpp\build_go\ggml\src\ggml-vulkan mkdir whisper.cpp\build_go\ggml\src\ggml-vulkan
        set VULKAN_LIB_FOUND=0
        for /r whisper.cpp\build_go %%f in (ggml-vulkan.a) do (
            if exist "%%f" (
                echo Found: %%f
                copy /y "%%f" "whisper.cpp\build_go\ggml\src\ggml-vulkan\ggml-vulkan.a"
                set VULKAN_LIB_FOUND=1
            )
        )
        if !VULKAN_LIB_FOUND!==0 (
            echo ERROR: ggml-vulkan.a not found in build output!
            echo Listing ggml build directories:
            dir /s /b whisper.cpp\build_go\ggml 2>nul | findstr /i "\.a$"
            exit /b 1
        )
    )
    call :write_build_stamp whisper.cpp
    echo whisper-cpp built successfully.
)

REM Verify Vulkan library exists if we're building with Vulkan support
if !VULKAN_AVAILABLE!==1 (
    if not exist "whisper.cpp\build_go\ggml\src\ggml-vulkan\ggml-vulkan.a" (
        echo ERROR: Vulkan support requested but ggml-vulkan.a not found!
        echo This may indicate a cached build without Vulkan. Cleaning and rebuilding...
        rmdir /s /q whisper.cpp\build_go 2>nul
        echo Please run build.bat again to rebuild with Vulkan support.
        exit /b 1
    )
    echo Vulkan library verified at whisper.cpp\build_go\ggml\src\ggml-vulkan\ggml-vulkan.a
)

REM Prepare icon resources
if %DO_ICONS%==1 (
    echo === Preparing icon resources ===
    go install github.com/tc-hib/go-winres@latest
    if errorlevel 1 exit /b 1
    go-winres make --in windows\winres.json --out cmd\vice\rsrc
    if errorlevel 1 exit /b 1
    go-winres make --in windows\winres-backshop.json --out cmd\backshop\rsrc
    if errorlevel 1 exit /b 1
    echo Icon resources prepared.
)

REM Run checks
if %DO_CHECK%==1 (
    echo === Running checks ===

    echo Checking gofmt...
    for /f %%i in ('gofmt -l . 2^>^&1') do (
        echo The following files require reformatting with gofmt:
        gofmt -l .
        echo Run 'gofmt -w .' to fix.
        exit /b 1
    )
    echo gofmt: OK

    echo Running staticcheck...
    where staticcheck >nul 2>&1
    if errorlevel 1 (
        echo Installing staticcheck...
        go install honnef.co/go/tools/cmd/staticcheck@latest
    )
    staticcheck ./...
    if errorlevel 1 exit /b 1
    echo staticcheck: OK
)

REM Build vice
echo === Building vice ===

REM Determine build tags
set BUILD_TAGS=static
if %DO_RELEASE%==1 set BUILD_TAGS=!BUILD_TAGS!,release
if !VULKAN_AVAILABLE!==1 set BUILD_TAGS=!BUILD_TAGS!,vulkan

go build -tags !BUILD_TAGS! -ldflags="-s -w -H=windowsgui" -o vice.exe .\cmd\vice
if errorlevel 1 exit /b 1

REM backshop is a GUI binary like vice and takes the same build tags; in
REM particular the release tag, without which it looks for resources\
REM relative to the working directory rather than downloading them.
go build -tags !BUILD_TAGS! -ldflags="-s -w -H=windowsgui" -o backshop.exe .\cmd\backshop
if errorlevel 1 exit /b 1

powershell -NoProfile -ExecutionPolicy Bypass -File windows\check-imports.ps1
if errorlevel 1 exit /b 1

powershell -NoProfile -ExecutionPolicy Bypass -File windows\check-imports.ps1 -Exe backshop.exe
if errorlevel 1 exit /b 1

REM Windows searches System32 for a DLL before it searches PATH, and System32
REM holds an older onnxruntime.dll for Windows ML. A vice.exe that found its
REM DLLs through PATH would load that one, and TTS would not load. Copy
REM the ONNX DLLs next to vice.exe, which Windows searches first.
for %%d in (sherpa-onnx-c-api.dll onnxruntime.dll) do (
    if exist "windows\%%d" copy /y "windows\%%d" . >nul
)

echo Build complete: vice.exe, backshop.exe

REM Build tools. -extldflags=-static bakes the MinGW C/C++ runtime (libgcc,
REM libstdc++, libwinpthread) into the .exe so users can run the tools from
REM any working directory without the install folder's DLLs alongside.
REM
REM The tools don't link the GUI, but in release builds viceserver and
REM importflights must use the same downloaded resources directory and log
REM directory that vice.exe does. (The tag is inert for crc2vice and
REM dat2vice, which never read the resources filesystem.)
set TOOL_TAGS=
if %DO_RELEASE%==1 set TOOL_TAGS=release

echo === Building tools ===
go build -tags "!TOOL_TAGS!" -ldflags="-s -w -extldflags=-static" -o crc2vice.exe .\cmd\crc2vice
if errorlevel 1 exit /b 1
go build -tags "!TOOL_TAGS!" -ldflags="-s -w -extldflags=-static" -o dat2vice.exe .\cmd\dat2vice
if errorlevel 1 exit /b 1
go build -tags "!TOOL_TAGS!" -ldflags="-s -w -extldflags=-static" -o importflights.exe .\cmd\importflights
if errorlevel 1 exit /b 1
go build -tags "!TOOL_TAGS!" -ldflags="-s -w -extldflags=-static" -o viceserver.exe .\cmd\viceserver
if errorlevel 1 exit /b 1
echo Tools built: crc2vice.exe, dat2vice.exe, importflights.exe, viceserver.exe

REM Run tests
if %DO_TEST%==1 (
    echo === Running tests ===
    go test -v ./...
    if errorlevel 1 exit /b 1
    echo Tests passed.
)

echo === Done ===
exit /b 0

:sync_models
set MANIFEST=resources\models\manifest.json
set MODELS_DIR=resources\models
set STAMP=%MODELS_DIR%\.synced

if not exist "%MANIFEST%" goto :eof

REM Use PowerShell script to parse JSON and sync models
powershell -NoProfile -ExecutionPolicy Bypass -File windows\sync-models.ps1 -ManifestPath "%MANIFEST%" -ModelsDir "%MODELS_DIR%" -StampPath "%STAMP%"
if errorlevel 1 exit /b 1
goto :eof

:copy_vulkan_loader
if exist "windows\vulkan-1.dll" goto :eof
if not exist "%SystemRoot%\System32\vulkan-1.dll" (
    echo Error: vulkan-1.dll not found in %SystemRoot%\System32
    echo The Vulkan SDK installer puts it there; reinstall the SDK.
    exit /b 1
)
echo Copying vulkan-1.dll to windows/
copy "%SystemRoot%\System32\vulkan-1.dll" "windows\" >nul
goto :eof

REM Check that submodule %1 is checked out at the commit that vice records for it.
:check_submodule
if not exist "%~1\.git" (
    echo Error: %~1 submodule is not initialized.
    echo.
    echo Please run:
    echo   git submodule update --init --recursive
    exit /b 1
)
set EXPECTED_SHA=
set ACTUAL_SHA=
for /f "delims=" %%i in ('git rev-parse :%~1 2^>nul') do set EXPECTED_SHA=%%i
for /f "delims=" %%i in ('git -C %~1 rev-parse HEAD 2^>nul') do set ACTUAL_SHA=%%i
if not defined ACTUAL_SHA (
    echo Error: Could not determine %~1 submodule version.
    echo.
    echo Please run:
    echo   git submodule update --init --recursive
    exit /b 1
)
if not "!ACTUAL_SHA!"=="!EXPECTED_SHA!" (
    echo Error: %~1 submodule is at wrong commit.
    echo.
    echo   Expected: !EXPECTED_SHA!
    echo   Actual:   !ACTUAL_SHA!
    echo.
    echo Please run:
    echo   git submodule update --init --recursive
    echo If you are moving %~1 to a new commit, run "git add %~1" instead.
    exit /b 1
)
goto :eof

REM Delete %1\build_go if it was built from another commit of submodule %1.
:clean_stale_build
if not exist "%~1\build_go" goto :eof
set BUILT_SHA=
set ACTUAL_SHA=
if exist "%~1\build_go\vice-build-stamp" set /p BUILT_SHA=<"%~1\build_go\vice-build-stamp"
for /f "delims=" %%i in ('git -C %~1 rev-parse HEAD') do set ACTUAL_SHA=%%i
if not "!BUILT_SHA!"=="!ACTUAL_SHA!" (
    echo %~1 changed since its last build. Rebuilding it.
    rmdir /s /q "%~1\build_go"
)
goto :eof

REM Record the commit of submodule %1 that %1\build_go was built from.
:write_build_stamp
for /f "delims=" %%i in ('git -C %~1 rev-parse HEAD') do >"%~1\build_go\vice-build-stamp" echo %%i
goto :eof
