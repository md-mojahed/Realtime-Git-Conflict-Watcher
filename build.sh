#!/bin/bash

BUILD_LINUX=false
BUILD_WINDOWS=false
BUILD_MACOS=false

if [ $# -eq 0 ]; then
    echo "Usage: ./build.sh [--all] [--linux] [--windows] [--macos]"
    exit 1
fi

for arg in "$@"; do
    case $arg in
        --all)
            BUILD_LINUX=true
            BUILD_WINDOWS=true
            BUILD_MACOS=true
            ;;
        --linux)   BUILD_LINUX=true ;;
        --windows) BUILD_WINDOWS=true ;;
        --macos)   BUILD_MACOS=true ;;
        *)
            echo "Unknown option: $arg"
            echo "Usage: ./build.sh [--all] [--linux] [--windows] [--macos]"
            exit 1
            ;;
    esac
done

mkdir -p bin

if $BUILD_LINUX; then
    echo "Building for Linux (amd64)..."
    GOOS=linux GOARCH=amd64 go build -o bin/gitwatch main.go
fi

if $BUILD_WINDOWS; then
    echo "Building for Windows (amd64)..."
    GOOS=windows GOARCH=amd64 go build -o bin/gitwatch.exe main.go
fi

if $BUILD_MACOS; then
    echo "Building for macOS (Intel)..."
    GOOS=darwin GOARCH=amd64 go build -o bin/gitwatch_amd64 main.go
    echo "Building for macOS (Apple Silicon)..."
    GOOS=darwin GOARCH=arm64 go build -o bin/gitwatch_arm64 main.go
fi

echo "Build complete. Binaries are in the bin directory."
