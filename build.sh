#!/bin/bash
#
# Build script for vice (macOS and Linux)
#
# Usage: ./build.sh [options]
#
# Options:
#   --check         Run gofmt and staticcheck
#   --test          Run tests
#   --all           Run all steps (--check --test, then build)
#   --vulkan        Build with vulkan support
#   --release       Build release binary (with the release tag)
#   --universal     Build universal binary on macOS (arm64 + amd64)
#   --help          Show this help message
#
# whisper-cpp and sherpa-onnx are built automatically if needed.

set -e

# Check that a submodule is checked out at the commit that vice records for it.
# A clean submodule that is only behind that commit, as after a pull that
# moved it, is updated to it. Any other difference is an error.
check_submodule() {
    local path="$1"
    if [ ! -d "$path/.git" ] && [ ! -f "$path/.git" ]; then
        echo "Error: $path submodule is not initialized."
        echo ""
        echo "Please run:"
        echo "  git submodule update --init --recursive"
        exit 1
    fi

    local expected actual
    expected=$(git rev-parse ":$path")
    actual=$(git -C "$path" rev-parse HEAD)
    if [ "$actual" = "$expected" ]; then
        return
    fi

    if ! git -C "$path" cat-file -e "$expected^{commit}" 2>/dev/null; then
        git -C "$path" fetch -q origin || true
    fi
    if [ -z "$(git -C "$path" status --porcelain)" ] &&
        git -C "$path" merge-base --is-ancestor "$actual" "$expected" 2>/dev/null; then
        echo "Updating $path submodule from ${actual:0:9} to ${expected:0:9}."
        git submodule update --init --recursive -- "$path"
        return
    fi

    echo "Error: $path submodule is at wrong commit."
    echo ""
    echo "  Expected: $expected"
    echo "  Actual:   $actual"
    echo ""
    echo "Please run:"
    echo "  git submodule update --init --recursive"
    echo "If you are moving $path to a new commit, run \"git add $path\" instead."
    exit 1
}

check_submodule whisper.cpp
check_submodule sherpa-onnx

# Sync models from R2 if needed
sync_models() {
    local manifest="resources/models/manifest.json"
    local models_dir="resources/models"
    local stamp="$models_dir/.synced"

    if [ ! -f "$manifest" ]; then
        return 0  # No manifest = no models to sync
    fi

    # Determine the sha256sum command (shasum -a 256 on macOS, sha256sum on Linux)
    if command -v sha256sum &> /dev/null; then
        SHA256CMD="sha256sum"
    elif command -v shasum &> /dev/null; then
        SHA256CMD="shasum -a 256"
    else
        echo "Error: No SHA256 command found (sha256sum or shasum)"
        exit 1
    fi

    # Parse JSON - try jq first, fall back to python
    if command -v jq &> /dev/null; then
        JSON_PARSER="jq"
    elif command -v python3 &> /dev/null; then
        JSON_PARSER="python3"
    elif command -v python &> /dev/null; then
        JSON_PARSER="python"
    else
        echo "Error: No JSON parser found (jq, python3, or python)"
        exit 1
    fi

    # Get list of models from manifest (one per line to handle spaces in names)
    if [ "$JSON_PARSER" = "jq" ]; then
        model_list=$(jq -r 'keys[]' "$manifest")
    else
        model_list=$($JSON_PARSER -c "import json; [print(k) for k in json.load(open('$manifest')).keys()]" 2>/dev/null)
    fi

    # Separate kokoro zip/file entries from individual download entries
    local kokoro_zip_hash=""
    local kokoro_files=""
    local individual_files=""
    while IFS= read -r model; do
        if [ "$model" = "kokoro-multi-lang-v1_0.zip" ]; then
            if [ "$JSON_PARSER" = "jq" ]; then
                kokoro_zip_hash=$(jq -r '."kokoro-multi-lang-v1_0.zip".hash' "$manifest")
            else
                kokoro_zip_hash=$($JSON_PARSER -c "import json; print(json.load(open('$manifest'))['kokoro-multi-lang-v1_0.zip']['hash'])")
            fi
        elif [[ "$model" == kokoro-multi-lang-v1_0/* ]]; then
            if [ -z "$kokoro_files" ]; then
                kokoro_files="$model"
            else
                kokoro_files="$kokoro_files"$'\n'"$model"
            fi
        else
            if [ -z "$individual_files" ]; then
                individual_files="$model"
            else
                individual_files="$individual_files"$'\n'"$model"
            fi
        fi
    done <<< "$model_list"

    # Compute manifest hash for stamp file comparison
    local manifest_hash=$($SHA256CMD "$manifest" | cut -d' ' -f1)

    # Fast path: check if already synced
    if [ -f "$stamp" ] && [ "$(cat "$stamp")" = "$manifest_hash" ]; then
        local all_exist=true
        while IFS= read -r model; do
            [ -z "$model" ] && continue
            if [ ! -f "$models_dir/$model" ]; then
                all_exist=false
                break
            fi
        done <<< "$individual_files"
        if [ "$all_exist" = true ] && [ -n "$kokoro_files" ]; then
            while IFS= read -r model; do
                [ -z "$model" ] && continue
                if [ ! -f "$models_dir/$model" ]; then
                    all_exist=false
                    break
                fi
            done <<< "$kokoro_files"
        fi
        if [ "$all_exist" = true ]; then
            return 0  # Already synced
        fi
    fi

    # Check if any kokoro files are missing; download and extract zip if so
    if [ -n "$kokoro_files" ]; then
        local kokoro_missing=false
        while IFS= read -r model; do
            [ -z "$model" ] && continue
            if [ ! -f "$models_dir/$model" ]; then
                kokoro_missing=true
                break
            fi
        done <<< "$kokoro_files"

        if [ "$kokoro_missing" = true ]; then
            local zip_path="$models_dir/kokoro-multi-lang-v1_0.zip"
            echo "Downloading kokoro-multi-lang-v1_0.zip..."
            curl -L --progress-bar -o "$zip_path" \
                "https://vice-resources.pharr.org/$kokoro_zip_hash"

            local actual_hash=$($SHA256CMD "$zip_path" | cut -d' ' -f1)
            if [ "$actual_hash" != "$kokoro_zip_hash" ]; then
                echo "Error: Downloaded file hash mismatch for kokoro-multi-lang-v1_0.zip"
                echo "  Expected: $kokoro_zip_hash"
                echo "  Actual:   $actual_hash"
                rm -f "$zip_path"
                exit 1
            fi

            echo "Extracting kokoro-multi-lang-v1_0.zip..."
            unzip -o -q "$zip_path" -d "$models_dir/"
            rm -f "$zip_path"
        fi
    fi

    # Download individual files (the speech recognition model)
    if [ -n "$individual_files" ]; then
        while IFS= read -r model; do
            [ -z "$model" ] && continue

            if [ "$JSON_PARSER" = "jq" ]; then
                expected_hash=$(jq -r ".\"$model\".hash" "$manifest")
            else
                expected_hash=$($JSON_PARSER -c "import json; print(json.load(open('$manifest'))['$model']['hash'])")
            fi

            local model_path="$models_dir/$model"

            # Check if file exists with correct hash
            if [ -f "$model_path" ]; then
                actual_hash=$($SHA256CMD "$model_path" | cut -d' ' -f1)
                if [ "$actual_hash" = "$expected_hash" ]; then
                    continue  # File is up to date
                fi
                echo "Model $model has wrong hash, re-downloading..."
            fi

            echo "Downloading $model..."
            mkdir -p "$(dirname "$model_path")"
            curl -L --progress-bar -o "$model_path" \
                "https://vice-resources.pharr.org/$expected_hash"

            # Verify the download
            actual_hash=$($SHA256CMD "$model_path" | cut -d' ' -f1)
            if [ "$actual_hash" != "$expected_hash" ]; then
                echo "Error: Downloaded file hash mismatch for $model"
                echo "  Expected: $expected_hash"
                echo "  Actual:   $actual_hash"
                rm -f "$model_path"
                exit 1
            fi
        done <<< "$individual_files"
    fi

    # Write stamp file to skip verification on next build
    echo "$manifest_hash" > "$stamp"
}

sync_models

# Detect OS
OS="$(uname -s)"
case "$OS" in
    Darwin) OS_TYPE="macos" ;;
    Linux)  OS_TYPE="linux" ;;
    *)      echo "Unsupported OS: $OS"; exit 1 ;;
esac

# Default options
DO_CHECK=false
DO_TEST=false
DO_RELEASE=false
DO_UNIVERSAL=false
DO_VULKAN=false

# Parse arguments
for arg in "$@"; do
    case "$arg" in
        --check)     DO_CHECK=true ;;
        --test)      DO_TEST=true ;;
        --release)   DO_RELEASE=true ;;
        --universal) DO_UNIVERSAL=true ;;
        --vulkan)    DO_VULKAN=true ;;
        --all)
            DO_CHECK=true
            DO_TEST=true
            ;;
        --help)
            head -16 "$0" | tail -14
            exit 0
            ;;
        *)
            echo "Unknown option: $arg"
            echo "Use --help for usage information"
            exit 1
            ;;
    esac
done

# Cmake arguments for the C++ dependencies, assembled here rather than inside
# the build functions so that the build gates below can compare them against
# what each build directory was last configured with.
if [ "$OS_TYPE" = "macos" ]; then
    # Disable GGML_NATIVE since we're building a universal binary.
    # x86 flags (AVX, etc.) only affect x86_64 compilation; ARM uses NEON.
    WHISPER_CMAKE_ARGS=(
        -DBUILD_SHARED_LIBS=OFF
        -DGGML_CPU=ON
        -DGGML_METAL=ON
        -DGGML_BLAS=ON
        -DGGML_METAL_EMBED_LIBRARY=ON
        -DCMAKE_BUILD_TYPE=Release
        -DCMAKE_OSX_ARCHITECTURES="x86_64;arm64"
        -DCMAKE_OSX_DEPLOYMENT_TARGET=13.4
    )
else
    # Disable GGML_NATIVE to avoid -march=native. Enable instruction sets
    # safe for computers from ~2013+ (Haswell era, see build.bat for details).
    WHISPER_CMAKE_ARGS=(
        -DBUILD_SHARED_LIBS=OFF
        -DGGML_CPU=ON
        -DGGML_OPENMP=ON
        -DGGML_NATIVE=OFF
        -DGGML_SSE42=ON
        -DGGML_AVX=ON
        -DGGML_AVX2=ON
        -DGGML_FMA=ON
        -DGGML_F16C=ON
        -DGGML_BMI2=ON
        -DCMAKE_BUILD_TYPE=Release
    )
    if [ "$DO_VULKAN" = true ]; then
        WHISPER_CMAKE_ARGS+=(-DGGML_VULKAN=ON)
    fi
fi

SHERPA_CMAKE_ARGS=(
    -DBUILD_SHARED_LIBS=OFF
    # speech/tts/tts.go links sherpa-onnx's downloaded onnxruntime archive by path.
    # Left at its default, sherpa-onnx prefers a system-installed onnxruntime
    # whenever it finds one -- Arch and friends ship it -- nothing is
    # downloaded, and the vice link fails on the missing archive.
    -DSHERPA_ONNX_USE_PRE_INSTALLED_ONNXRUNTIME_IF_AVAILABLE=OFF
    -DSHERPA_ONNX_ENABLE_TTS=ON
    -DSHERPA_ONNX_ENABLE_CHECK=OFF
    -DSHERPA_ONNX_ENABLE_BINARY=OFF
    -DSHERPA_ONNX_ENABLE_WEBSOCKET=OFF
    -DSHERPA_ONNX_ENABLE_PORTAUDIO=OFF
    -DSHERPA_ONNX_ENABLE_TESTS=OFF
    -DSHERPA_ONNX_ENABLE_SPEAKER_DIARIZATION=OFF
    -DSHERPA_ONNX_BUILD_C_API_EXAMPLES=OFF
    -DCMAKE_BUILD_TYPE=Release
)
if [ "$OS_TYPE" = "macos" ]; then
    SHERPA_CMAKE_ARGS+=(
        -DCMAKE_OSX_ARCHITECTURES="x86_64;arm64"
        -DCMAKE_OSX_DEPLOYMENT_TARGET=13.4
    )
fi

SHERPA_ONNXRUNTIME_LIB="sherpa-onnx/build_go/_deps/onnxruntime-src/lib/libonnxruntime.a"

# Name of the file recording the source commit and cmake arguments that a
# build directory was built from. Cmake caches find_* results,
# CMAKE_OSX_ARCHITECTURES and the rest of its configuration, so reconfiguring
# an existing directory with different arguments does not reliably take
# effect. The commit is recorded because a submodule update leaves the cmake
# arguments unchanged.
BUILD_STAMP="vice-build-stamp"

# Print the build stamp for a dependency's source directory and cmake arguments.
build_stamp() {
    local src="$1"
    shift
    echo "$(git -C "$src" rev-parse HEAD) $*"
}

# Check whether a build directory was built from another commit or with other
# cmake arguments than the ones given.
dep_changed() {
    local src="$1" build="$2"
    shift 2
    [ ! -f "$build/$BUILD_STAMP" ] || [ "$(cat "$build/$BUILD_STAMP")" != "$(build_stamp "$src" "$@")" ]
}

# Configure and build a cmake dependency from scratch. This runs only when the
# build directory is missing artifacts or is out of date, so discarding
# whatever is there is free in the common case.
build_dep() {
    local name="$1" src="$2" build="$3"
    shift 3

    echo "=== Building $name ==="

    rm -rf "$build"
    cmake -S "$src" -B "$build" "$@"
    cmake --build "$build" --parallel "$(nproc 2>/dev/null || sysctl -n hw.ncpu)"

    build_stamp "$src" "$@" > "$build/$BUILD_STAMP"

    echo "$name built successfully."
}

# Run checks (gofmt, staticcheck)
run_checks() {
    echo "=== Running checks ==="

    echo "Checking gofmt..."
    GOFMT_OUTPUT=$(gofmt -l . 2>&1 || true)
    if [ -n "$GOFMT_OUTPUT" ]; then
        echo "The following files require reformatting with gofmt:"
        echo "$GOFMT_OUTPUT"
        echo "Run 'gofmt -w .' to fix."
        exit 1
    fi
    echo "gofmt: OK"

    echo "Running staticcheck..."
    if ! command -v staticcheck &> /dev/null; then
        echo "Installing staticcheck..."
        go install honnef.co/go/tools/cmd/staticcheck@latest
    fi
    staticcheck ./...
    echo "staticcheck: OK"
}

# Build vice
build_vice() {
    echo "=== Building vice ==="

    # Determine build tags
    BUILD_TAGS=""
    if [ "$OS_TYPE" = "macos" ]; then
        BUILD_TAGS="static"
    elif [ "$OS_TYPE" = "linux" ]; then
        BUILD_TAGS="imguifreetype"
    fi

    if [ "$DO_RELEASE" = true ]; then
        BUILD_TAGS="$BUILD_TAGS,release"
    fi

    # Build
    if [ "$OS_TYPE" = "macos" ]; then
        export MACOSX_DEPLOYMENT_TARGET='13.4'
        export CGO_CFLAGS='-mmacosx-version-min=13.4'
        export CGO_LDFLAGS='-mmacosx-version-min=13.4'

        # backshop is a GUI binary like vice, so it takes the same build
        # tags; in particular the release tag, without which it looks for
        # resources/ relative to the CWD rather than downloading them.
        if [ "$DO_UNIVERSAL" = true ]; then
            echo "Building universal binaries..."
            for gui in vice backshop; do
                CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -ldflags="-s -w" -tags "$BUILD_TAGS" -o ${gui}_amd64 ./cmd/${gui}
                CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -ldflags="-s -w" -tags "$BUILD_TAGS" -o ${gui}_arm64 ./cmd/${gui}
                lipo -create -output ${gui} ${gui}_amd64 ${gui}_arm64
                rm ${gui}_amd64 ${gui}_arm64
            done
        else
            for gui in vice backshop; do
                CGO_ENABLED=1 GOOS=darwin go build -ldflags="-s -w" -tags "$BUILD_TAGS" -o ${gui} ./cmd/${gui}
            done
        fi

        # The tools don't link the GUI, but in release builds viceserver and
        # importflights must use the same downloaded resources directory and
        # log directory that vice does. (The tag is inert for crc2vice and
        # dat2vice, which never read the resources filesystem.)
        TOOL_TAGS=""
        if [ "$DO_RELEASE" = true ]; then
            TOOL_TAGS="release"
        fi

        echo "Building tools..."
        if [ "$DO_UNIVERSAL" = true ]; then
            for tool in crc2vice dat2vice importflights viceserver; do
                CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -ldflags="-s -w" -tags "$TOOL_TAGS" -o ${tool}_amd64 ./cmd/${tool}
                CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -ldflags="-s -w" -tags "$TOOL_TAGS" -o ${tool}_arm64 ./cmd/${tool}
                lipo -create -output ${tool} ${tool}_amd64 ${tool}_arm64
                rm ${tool}_amd64 ${tool}_arm64
            done
        else
            for tool in crc2vice dat2vice importflights viceserver; do
                go build -ldflags="-s -w" -tags "$TOOL_TAGS" -o ${tool} ./cmd/${tool}
            done
        fi
    elif [ "$OS_TYPE" = "linux" ]; then
        if [ "$DO_VULKAN" = true ]; then
            BUILD_TAGS="$BUILD_TAGS,vulkan"
        fi

        go build -tags "$BUILD_TAGS" -o vice ./cmd/vice
        go build -tags "$BUILD_TAGS" -o backshop ./cmd/backshop
    fi

    echo "Build complete: ./vice ./backshop"
}

# Run tests
run_tests() {
    echo "=== Running tests ==="
    go test -v ./...
    echo "Tests passed."
}

# Check if whisper-cpp needs to be built
needs_whisper_build() {
    if [ ! -f "whisper.cpp/build_go/src/libwhisper.a" ]; then
        return 0
    fi
    if [ "$OS_TYPE" = "macos" ]; then
        if [ ! -f "whisper.cpp/build_go/ggml/src/ggml-metal/libggml-metal.a" ]; then
            return 0
        fi
    fi
    return 1
}

# Check if sherpa-onnx needs to be built
needs_sherpa_build() {
    if [ ! -f "sherpa-onnx/build_go/lib/libsherpa-onnx-c-api.a" ]; then
        return 0
    fi
    if [ ! -f "$SHERPA_ONNXRUNTIME_LIB" ]; then
        return 0
    fi
    return 1
}

# Main execution
if needs_whisper_build || dep_changed whisper.cpp whisper.cpp/build_go "${WHISPER_CMAKE_ARGS[@]}"; then
    build_dep whisper-cpp whisper.cpp whisper.cpp/build_go "${WHISPER_CMAKE_ARGS[@]}"
fi

if needs_sherpa_build || dep_changed sherpa-onnx sherpa-onnx/build_go "${SHERPA_CMAKE_ARGS[@]}"; then
    build_dep sherpa-onnx sherpa-onnx sherpa-onnx/build_go "${SHERPA_CMAKE_ARGS[@]}"

    if [ ! -f "$SHERPA_ONNXRUNTIME_LIB" ]; then
        echo "Error: sherpa-onnx did not produce $SHERPA_ONNXRUNTIME_LIB"
        echo "It linked a system-installed onnxruntime instead; speech/tts/tts.go needs its own."
        exit 1
    fi
fi

if [ "$DO_CHECK" = true ]; then
    run_checks
fi

build_vice

if [ "$DO_TEST" = true ]; then
    run_tests
fi

echo "=== Done ==="
