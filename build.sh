#!/bin/bash

# This script builds the Gitwatch application for Windows, macOS, and Linux.

# Create the bin directory if it doesn't exist
mkdir -p bin

# Build for Windows
GOOS=windows GOARCH=amd64 go build -o bin/gitwatch.exe main.go

# Build for macOS (Intel)
GOOS=darwin GOARCH=amd64 go build -o bin/gitwatch_amd64 main.go

# Build for macOS (Apple Silicon)
GOOS=darwin GOARCH=arm64 go build -o bin/gitwatch_arm64 main.go

# Build for Linux
GOOS=linux GOARCH=amd64 go build -o bin/gitwatch main.go


echo "Build complete. Binaries are in the bin directory."
